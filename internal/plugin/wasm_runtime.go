package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental/sysfs"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"github.com/Vilsol/klados/internal/caught"
)

// Limits bound what one plugin instance may cost the host (docs/
// REALTIME_REDESIGN.md, section 6.5). Zero fields take DefaultLimits.
type Limits struct {
	// Per enrich or event call, including the host calls it makes.
	CallTimeout time.Duration
	// Per command call.
	CommandTimeout time.Duration
	// For _initialize, plugin_init and plugin_destroy.
	InitTimeout time.Duration
	// Guest linear memory, in 64 KiB pages.
	MemoryPages uint32
	// Largest enrich result accepted, in bytes.
	MaxResultBytes int
	// Largest host call response handed to the guest, in bytes.
	MaxResponseBytes int
	// Background jobs (enrichment keys, watch deliveries) queued at once.
	MaxQueue int
	// Soft failures (oversized or malformed results) tolerated within
	// FailureWindow before the breaker opens. Timeouts, traps and guest
	// exits open it at once: the guest's state can no longer be trusted.
	MaxFailures   int
	FailureWindow time.Duration
}

func DefaultLimits() Limits {
	return Limits{
		CallTimeout:      250 * time.Millisecond,
		CommandTimeout:   10 * time.Second,
		InitTimeout:      5 * time.Second,
		MemoryPages:      2048,
		MaxResultBytes:   256 << 10,
		MaxResponseBytes: 16 << 20,
		MaxQueue:         1 << 18,
		MaxFailures:      5,
		FailureWindow:    time.Minute,
	}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.CallTimeout <= 0 {
		l.CallTimeout = d.CallTimeout
	}
	if l.CommandTimeout <= 0 {
		l.CommandTimeout = d.CommandTimeout
	}
	if l.InitTimeout <= 0 {
		l.InitTimeout = d.InitTimeout
	}
	if l.MemoryPages == 0 {
		l.MemoryPages = d.MemoryPages
	}
	if l.MaxResultBytes <= 0 {
		l.MaxResultBytes = d.MaxResultBytes
	}
	if l.MaxResponseBytes <= 0 {
		l.MaxResponseBytes = d.MaxResponseBytes
	}
	if l.MaxQueue <= 0 {
		l.MaxQueue = d.MaxQueue
	}
	if l.MaxFailures <= 0 {
		l.MaxFailures = d.MaxFailures
	}
	if l.FailureWindow <= 0 {
		l.FailureWindow = d.FailureWindow
	}
	return l
}

var (
	// ErrDegraded is returned for calls to a plugin whose breaker opened. It
	// stays degraded until it is reloaded.
	ErrDegraded = errors.New("plugin is degraded")
	ErrClosed   = errors.New("plugin is closed")
	ErrTooLarge = errors.New("result exceeds the size limit")
)

type runtimeState uint8

const (
	stateActive runtimeState = iota
	stateDegraded
	stateClosed
)

// WasmRuntime is one plugin instance: a wazero module and the single executor
// goroutine that makes every call into it (section 6.5). Nothing else ever
// calls the guest, so guest calls never overlap, and host functions run on
// the executor while a call is in progress: they must never wait for the
// executor (no re-entry), which is why host reads never enrich.
//
// Work reaches the executor two ways: synchronous calls (Enrich, Command)
// through a channel, served first, and background jobs (enrichment keys,
// watch deliveries) through a bounded latest-wins queue keyed by the caller.
type WasmRuntime struct {
	name string
	ctx  context.Context
	// Parent of every guest call's deadline; Abort cancels it to stop the
	// call in progress at once.
	guestCtx  context.Context
	stopGuest context.CancelFunc
	limits    Limits
	rt        wazero.Runtime
	cache     moduleCache
	mod       api.Module
	hapi      *hostAPI

	alloc, free, enrich, onEvent, command, data, action, destroy api.Function

	calls  chan *syncCall
	wake   chan struct{}
	stop   chan struct{}
	exited chan struct{}

	// mu guards everything below. Never held across a guest call.
	mu     sync.Mutex
	state  runtimeState
	reason string
	queue  latestQueue
	// Keys someone is looking at (EnqueueFirst), served before queue.
	urgent    latestQueue
	events    []eventPayload
	resync    []func()
	failures  []time.Time
	onDegrade []func(reason string)
	closeOnce sync.Once
}

type eventPayload struct {
	Name string
	Data []byte
	// Context, when set, is the cluster the event is about (a watch's),
	// so Data need not be read for it.
	Context string
	// Command is the cluster of the command that started the watch, if one
	// did; ReadOnly is why the handler may change nothing.
	Command, ReadOnly string
}

type syncCall struct {
	fn   func() error
	done chan error
	// taken by the executor, which makes it, or by its caller, who gave up.
	taken atomic.Bool
}

// notRun is the failure of a call that was not made, and will not be.
type notRun struct{ error }

func (e notRun) Unwrap() error { return e.error }

// NotRun tells whether err means that the guest was never called.
func NotRun(err error) bool {
	_, ok := errors.AsType[notRun](err)
	return ok
}

// NewWasmRuntime compiles and initialises a plugin module and starts its
// executor. storage may be nil when the plugin has no storage permission.
func NewWasmRuntime(ctx context.Context, wasmBytes []byte, pluginName string, perms PermissionSet, storage *PluginStorage, deps HostAPIDeps) (*WasmRuntime, error) {
	return NewWasmRuntimeWithLimits(ctx, wasmBytes, pluginName, perms, storage, deps, Limits{})
}

// NewWasmRuntimeWithLimits: ctx ends the guest's initialisation, and nothing
// after it.
func NewWasmRuntimeWithLimits(ctx context.Context, wasmBytes []byte, pluginName string, perms PermissionSet, storage *PluginStorage, deps HostAPIDeps, limits Limits) (*WasmRuntime, error) {
	if err := checkCompileCost(wasmBytes); err != nil {
		return nil, err
	}
	base := context.WithoutCancel(ctx)
	mc := cacheFor(base, pluginName, wasmBytes)
	r, err := newWasmRuntime(ctx, wasmBytes, pluginName, perms, storage, deps, limits, mc.cache)
	if errors.Is(err, errCompile) && mc.dir != "" {
		// wazero fails the compile when its cache entry is corrupt or cannot be written.
		slox.Warn(base, "plugin compilation cache entry unusable, compiling in memory", "plugin", pluginName, "error", err)
		mc.drop(base)
		mc = moduleCache{cache: wazero.NewCompilationCache()}
		r, err = newWasmRuntime(ctx, wasmBytes, pluginName, perms, storage, deps, limits, mc.cache)
	}
	if err != nil {
		mc.close(base)
		return nil, err
	}
	r.cache = mc
	return r, nil
}

func newWasmRuntime(ctx context.Context, wasmBytes []byte, pluginName string, perms PermissionSet, storage *PluginStorage, deps HostAPIDeps, limits Limits, cache wazero.CompilationCache) (*WasmRuntime, error) {
	base := context.WithoutCancel(ctx)
	limits = limits.withDefaults()
	cfg := wazero.NewRuntimeConfig().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(limits.MemoryPages).
		WithCompilationCache(cache)
	rt := wazero.NewRuntimeWithConfig(base, cfg)

	r := &WasmRuntime{
		name:   pluginName,
		ctx:    base,
		limits: limits,
		rt:     rt,
		calls:  make(chan *syncCall, 64),
		wake:   make(chan struct{}, 1),
		stop:   make(chan struct{}),
		exited: make(chan struct{}),
	}
	r.queue.init()
	r.urgent.init()
	r.guestCtx, r.stopGuest = context.WithCancel(base)
	r.hapi = newHostAPI(base, r, perms, storage, deps)

	fail := func(err error) (*WasmRuntime, error) {
		r.stopGuest()
		r.hapi.Close()
		_ = rt.Close(base)
		return nil, err
	}
	if err := r.hapi.Register(rt); err != nil {
		return fail(fmt.Errorf("registering host API: %w", err))
	}

	// exit(0) is a no-op so TinyGo command modules, which call proc_exit
	// after main, stay usable; any other exit closes the module.
	wasiBuilder := rt.NewHostModuleBuilder(wasi_snapshot_preview1.ModuleName)
	wasi_snapshot_preview1.NewFunctionExporter().ExportFunctions(wasiBuilder)
	wasiBuilder.NewFunctionBuilder().
		WithFunc(func(ctx context.Context, mod api.Module, exitCode uint32) {
			if exitCode != 0 {
				_ = mod.CloseWithExitCode(ctx, exitCode)
				panic(sys.NewExitError(exitCode))
			}
		}).Export("proc_exit")
	if _, err := wasiBuilder.Instantiate(base); err != nil {
		return fail(fmt.Errorf("instantiating WASI: %w", err))
	}

	compiled, err := rt.CompileModule(base, wasmBytes)
	if err != nil {
		return fail(fmt.Errorf("%w: %w", errCompile, err))
	}
	if err := checkABIExport(compiled); err != nil {
		return fail(err)
	}

	logWriter := &pluginLogWriter{log: r.hapi.log}
	modCfg := wazero.NewModuleConfig().
		WithName(pluginName).
		WithStdout(logWriter).
		WithStderr(logWriter).
		WithStartFunctions()
	if perms.AllowsWasi("env") {
		modCfg = modCfg.WithEnv("KLADOS_PLUGIN", pluginName)
	}
	if perms.AllowsWasi("filesystem") {
		dataDir := DataDir(pluginName)
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return fail(fmt.Errorf("creating data directory: %w", err))
		}
		modCfg = modCfg.WithFSConfig(wazero.NewFSConfig().(sysfs.FSConfig).WithSysFSMount(dataMount(dataDir, perms.second, deps.Mine), "/data"))
	}

	initCtx, cancel := withBudget(base, limits.InitTimeout)
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	mod, err := rt.InstantiateModule(initCtx, compiled, modCfg)
	if err != nil {
		return fail(fmt.Errorf("instantiating wasm module: %w", err))
	}
	r.mod = mod
	r.alloc = mod.ExportedFunction("plugin_alloc")
	r.free = mod.ExportedFunction("plugin_free")
	r.enrich = mod.ExportedFunction("plugin_enrich")
	r.onEvent = mod.ExportedFunction("plugin_on_event")
	r.command = mod.ExportedFunction("plugin_command")
	r.data = mod.ExportedFunction("plugin_data")
	r.action = mod.ExportedFunction("plugin_action")
	r.destroy = mod.ExportedFunction("plugin_destroy")
	if r.alloc == nil || r.free == nil {
		return fail(fmt.Errorf("plugin %s does not export plugin_alloc and plugin_free", pluginName))
	}

	if fn := mod.ExportedFunction("_initialize"); fn != nil {
		if _, err := fn.Call(initCtx); err != nil {
			return fail(fmt.Errorf("_initialize: %w", describe(initCtx, err, limits.InitTimeout)))
		}
	} else if fn := mod.ExportedFunction("_start"); fn != nil {
		if _, err := fn.Call(initCtx); err != nil {
			return fail(fmt.Errorf("_start: %w", describe(initCtx, err, limits.InitTimeout)))
		}
	}
	if err := checkABIVersion(initCtx, mod, limits.InitTimeout); err != nil {
		return fail(err)
	}
	if fn := mod.ExportedFunction("plugin_init"); fn != nil {
		results, err := fn.Call(initCtx)
		if err != nil {
			return fail(fmt.Errorf("plugin_init: %w", describe(initCtx, err, limits.InitTimeout)))
		}
		if len(results) > 0 && int32(results[0]) != 0 {
			return fail(fmt.Errorf("plugin_init returned error code %d", int32(results[0])))
		}
	}

	go r.run()
	return r, nil
}

func (r *WasmRuntime) Name() string { return r.name }

// HasEnrich reports whether the guest exports plugin_enrich.
func (r *WasmRuntime) HasEnrich() bool { return r.enrich != nil }

// State reports whether the instance still runs and, if not, why.
func (r *WasmRuntime) State() (active bool, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state == stateActive, r.reason
}

// OnDegrade calls fn once, on its own goroutine, when the breaker opens.
func (r *WasmRuntime) OnDegrade(fn func(reason string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == stateDegraded {
		go fn(r.reason)
		return
	}
	r.onDegrade = append(r.onDegrade, fn)
}

// Enrich calls plugin_enrich for one object and returns the plugin's output
// (nil for none). It waits for the executor at most until ctx ends.
func (r *WasmRuntime) Enrich(ctx context.Context, contextName, gvr string, object []byte) ([]byte, error) {
	result := make(chan []byte, 1)
	err := r.do(ctx, func() error {
		out, err := r.callEnrich(contextName, gvr, object)
		result <- out
		return err
	})
	if err != nil {
		return nil, err
	}
	return <-result, nil
}

// CallEnrich is Enrich with the default wait.
func (r *WasmRuntime) CallEnrich(gvr string, objJSON []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(r.ctx, 2*r.limits.CallTimeout+50*time.Millisecond)
	defer cancel()
	return r.Enrich(ctx, "", gvr, objJSON)
}

// Command runs plugin_command on the executor and returns without waiting
// for it; failures are logged and may open the breaker. contextRef is the
// id of the cluster it acts on; the plugin gets the id and its name.
func (r *WasmRuntime) Command(contextRef, id string) error {
	return r.RunCommand(contextRef, id, true, func() {})
}

// RunCommand is Command. Unless it mutates, every write of the command, and of
// the watches it starts, is refused on any cluster. busy is called when the plugin
// had no time for it, and it did not run.
func (r *WasmRuntime) RunCommand(contextRef, id string, mutates bool, busy func()) error {
	if r.command == nil {
		return fmt.Errorf("plugin %s does not export plugin_command", r.name)
	}
	if err := r.check(); err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(r.ctx, r.limits.CommandTimeout+r.limits.CallTimeout)
		defer cancel()
		err := r.do(ctx, func() error {
			payload, _ := json.Marshal(map[string]string{"id": id, "context": contextRef, "contextName": r.hapi.contextName(contextRef)})
			r.hapi.setCommand(contextRef, !mutates)
			defer r.hapi.setCommand("", false)
			_, err := r.invoke(r.limits.CommandTimeout, "plugin_command", r.command, payload, false)
			return err
		})
		if err != nil {
			slox.Warn(r.ctx, "plugin command failed", "plugin", r.name, "command", id, "error", err)
		}
		if NotRun(err) && errors.Is(err, context.DeadlineExceeded) {
			busy()
		}
	}()
	return nil
}

// CallCommand is Command without a cluster context.
func (r *WasmRuntime) CallCommand(commandID string) error {
	return r.Command("", commandID)
}

// Event queues a lifecycle event for plugin_on_event. The queue is bounded;
// the oldest event is dropped when it is full.
func (r *WasmRuntime) Event(name string, payload []byte) {
	if r.onEvent == nil {
		return
	}
	r.mu.Lock()
	if r.state != stateActive {
		r.mu.Unlock()
		return
	}
	if len(r.events) >= maxQueuedEvents {
		slox.Warn(r.ctx, "plugin event queue full; dropping the oldest event", "plugin", r.name)
		r.events = r.events[1:]
	}
	r.events = append(r.events, eventPayload{Name: name, Data: payload})
	r.mu.Unlock()
	r.signal()
}

// CallOnEvent is Event.
func (r *WasmRuntime) CallOnEvent(eventName string, payload []byte) error {
	if err := r.check(); err != nil {
		return err
	}
	r.Event(eventName, payload)
	return nil
}

const maxQueuedEvents = 256

// Enqueue schedules job as background work; a queued job under the same key
// is replaced and keeps its place (latest wins). It returns false when the
// queue is full or the instance no longer runs. Jobs run on the executor
// and may call the guest through the executor-only methods.
func (r *WasmRuntime) Enqueue(key string, job func()) bool {
	r.mu.Lock()
	if r.state != stateActive || !r.queue.put(key, job, r.limits.MaxQueue) {
		r.mu.Unlock()
		return false
	}
	r.mu.Unlock()
	r.signal()
	return true
}

// EnqueueFirst is Enqueue ahead of every job Enqueue queued: the job runs
// after the call in progress and queued lifecycle events. A job under key in
// the ordinary queue is taken out.
func (r *WasmRuntime) EnqueueFirst(key string, job func()) bool {
	r.mu.Lock()
	if r.state != stateActive || !r.urgent.put(key, job, r.limits.MaxQueue) {
		r.mu.Unlock()
		return false
	}
	delete(r.queue.jobs, key)
	r.mu.Unlock()
	r.signal()
	return true
}

// Resync queues fn to run on the executor once the background queue has
// drained below half: the overflow path of latest-wins consumers.
func (r *WasmRuntime) Resync(fn func()) {
	r.mu.Lock()
	if r.state == stateActive {
		r.resync = append(r.resync, fn)
	}
	r.mu.Unlock()
	r.signal()
}

// QueueLen is the number of queued background jobs.
func (r *WasmRuntime) QueueLen() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queue.len() + r.urgent.len()
}

func (r *WasmRuntime) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *WasmRuntime) check() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.state {
	case stateDegraded:
		return fmt.Errorf("%w: %s", ErrDegraded, r.reason)
	case stateClosed:
		return ErrClosed
	}
	return nil
}

// do runs fn on the executor ahead of background work and waits for it, until
// ctx ends. A call that had not begun by then is not made.
func (r *WasmRuntime) do(ctx context.Context, fn func() error) error {
	return r.await(ctx, fn, false)
}

// await is do; with whole, a call that has begun is waited for to its end, which
// its deadline bounds, whatever becomes of ctx.
func (r *WasmRuntime) await(ctx context.Context, fn func() error, whole bool) error {
	if err := r.check(); err != nil {
		return notRun{err}
	}
	c := &syncCall{fn: fn, done: make(chan error, 1)}
	select {
	case r.calls <- c:
	case <-r.exited:
		return notRun{ErrClosed}
	case <-ctx.Done():
		return notRun{ctx.Err()}
	}
	select {
	case err := <-c.done:
		return err
	case <-r.exited:
		if !c.taken.Swap(true) {
			return notRun{ErrClosed}
		}
	case <-ctx.Done():
		if !c.taken.Swap(true) {
			return notRun{ctx.Err()}
		}
		if !whole {
			return ctx.Err()
		}
	}
	return <-c.done
}

func (r *WasmRuntime) run() {
	defer close(r.exited)
	for {
		select {
		case c := <-r.calls:
			r.serve(c)
			continue
		case <-r.stop:
			return
		default:
		}
		if job := r.next(); job != nil {
			func() {
				defer caught.Panic(r.ctx, "calling a plugin", nil)
				job()
			}()
			continue
		}
		select {
		case c := <-r.calls:
			r.serve(c)
		case <-r.wake:
		case <-r.stop:
			return
		}
	}
}

func (r *WasmRuntime) serve(c *syncCall) {
	if c.taken.Swap(true) {
		return
	}
	if err := r.check(); err != nil {
		c.done <- notRun{err}
		return
	}
	_, err := caught.Do(r.ctx, "calling a plugin", func() (struct{}, error) { return struct{}{}, c.fn() })
	c.done <- err
}

// next pops the next background job: events first, then queued keys, then
// a resync once the queue has room.
func (r *WasmRuntime) next() func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != stateActive {
		return nil
	}
	if len(r.events) > 0 {
		ev := r.events[0]
		r.events = r.events[1:]
		return func() { r.deliverEvent(ev) }
	}
	if job := r.urgent.pop(); job != nil {
		return job
	}
	if job := r.queue.pop(); job != nil {
		return job
	}
	if len(r.resync) > 0 && r.queue.len() < r.limits.MaxQueue/2 {
		fn := r.resync[0]
		r.resync = r.resync[1:]
		return fn
	}
	return nil
}

func (r *WasmRuntime) deliverEvent(ev eventPayload) {
	data := ev.Data
	if !json.Valid(data) {
		data = []byte("null")
	}
	payload, _ := json.Marshal(map[string]any{"event": ev.Name, "payload": json.RawMessage(data)})
	// A call the handler makes without naming a cluster acts on the event's
	// (enterEvent); a watch's handler writes only there.
	ev.Data = data
	r.hapi.enterEvent(ev)
	defer r.hapi.leaveEvent()
	if _, err := r.invoke(r.limits.CallTimeout, "plugin_on_event", r.onEvent, payload, false); err != nil {
		slox.Warn(r.ctx, "plugin event delivery failed", "plugin", r.name, "event", ev.Name, "error", err)
	}
}

// callEnrich runs plugin_enrich. Executor only.
func (r *WasmRuntime) callEnrich(contextName, gvr string, object []byte) ([]byte, error) {
	if r.enrich == nil {
		return nil, fmt.Errorf("plugin %s does not export plugin_enrich", r.name)
	}
	if len(object) == 0 {
		return nil, nil
	}
	req := enrichRequest(contextName, gvr, object)
	r.hapi.enterEnrich(contextName)
	defer r.hapi.leaveEvent()
	out, err := r.invoke(r.limits.CallTimeout, "plugin_enrich", r.enrich, req, true)
	if err != nil {
		return nil, err
	}
	if len(out) > 0 && !json.Valid(out) {
		return nil, r.soft(errors.New("plugin_enrich returned invalid JSON"))
	}
	return out, nil
}

// enrichRequest builds {"context":..,"gvr":..,"object":<object>} around the
// stored object bytes without decoding them.
func enrichRequest(contextID, gvr string, object []byte) []byte {
	c, _ := json.Marshal(contextID)
	g, _ := json.Marshal(gvr)
	buf := make([]byte, 0, len(object)+len(c)+len(g)+32)
	buf = append(buf, `{"context":`...)
	buf = append(buf, c...)
	buf = append(buf, `,"gvr":`...)
	buf = append(buf, g...)
	buf = append(buf, `,"object":`...)
	buf = append(buf, object...)
	return append(buf, '}')
}

// invoke calls fn(ptr, len) with input copied into guest memory, under a
// deadline that stops the guest (WithCloseOnContextDone). With packed, the
// result is a (ptr << 32 | len) buffer the guest allocated; it is copied out
// and freed. Executor only.
func (r *WasmRuntime) invoke(timeout time.Duration, name string, fn api.Function, input []byte, packed bool) ([]byte, error) {
	ctx, cancel := withBudget(r.guestCtx, timeout)
	defer cancel()

	res, err := r.alloc.Call(ctx, uint64(len(input)))
	if err != nil || len(res) == 0 {
		return nil, r.fatal(ctx, "plugin_alloc", err, timeout)
	}
	ptr := uint32(res[0])
	if !r.mod.Memory().Write(ptr, input) {
		return nil, r.fatalf("plugin_alloc returned memory out of bounds")
	}
	res, err = fn.Call(ctx, uint64(ptr), uint64(len(input)))
	if err != nil {
		return nil, r.fatal(ctx, name, err, timeout)
	}
	if _, err := r.free.Call(ctx, uint64(ptr), uint64(len(input))); err != nil {
		return nil, r.fatal(ctx, "plugin_free", err, timeout)
	}
	if !packed || len(res) == 0 || res[0] == 0 {
		return nil, nil
	}
	outPtr, outLen := uint32(res[0]>>32), uint32(res[0])
	if outLen == 0 {
		return nil, nil
	}
	if int(outLen) > r.limits.MaxResultBytes {
		if _, err := r.free.Call(ctx, uint64(outPtr), uint64(outLen)); err != nil {
			return nil, r.fatal(ctx, "plugin_free", err, timeout)
		}
		return nil, r.soft(fmt.Errorf("%s: %w (%d > %d bytes)", name, ErrTooLarge, outLen, r.limits.MaxResultBytes))
	}
	data, ok := r.mod.Memory().Read(outPtr, outLen)
	if !ok {
		return nil, r.fatalf("%s returned a result out of bounds", name)
	}
	out := bytes.Clone(data)
	if _, err := r.free.Call(ctx, uint64(outPtr), uint64(outLen)); err != nil {
		return nil, r.fatal(ctx, "plugin_free", err, timeout)
	}
	return out, nil
}

// describe names why a guest call failed.
func describe(ctx context.Context, err error, timeout time.Duration) error {
	var exit *sys.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == sys.ExitCodeDeadlineExceeded || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("timed out after %s", timeout)
		}
		return fmt.Errorf("exited with code %d", exit.ExitCode())
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("timed out after %s", timeout)
	}
	if err == nil {
		return errors.New("returned no result")
	}
	// wazero appends the guest stack trace after the first line.
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return fmt.Errorf("trapped: %s", msg)
}

// fatal opens the breaker: after a timeout, trap or exit the guest's memory
// can no longer be trusted (and after a timeout the module is closed).
func (r *WasmRuntime) fatal(ctx context.Context, name string, err error, timeout time.Duration) error {
	reason := fmt.Sprintf("%s %v", name, describe(ctx, err, timeout))
	r.degrade(reason)
	return fmt.Errorf("%w: %s", ErrDegraded, reason)
}

func (r *WasmRuntime) fatalf(format string, args ...any) error {
	reason := fmt.Sprintf(format, args...)
	r.degrade(reason)
	return fmt.Errorf("%w: %s", ErrDegraded, reason)
}

// soft counts a failure that leaves the guest usable; too many within the
// window open the breaker.
func (r *WasmRuntime) soft(err error) error {
	now := time.Now()
	r.mu.Lock()
	kept := r.failures[:0]
	for _, t := range r.failures {
		if now.Sub(t) < r.limits.FailureWindow {
			kept = append(kept, t)
		}
	}
	r.failures = append(kept, now)
	tripped := len(r.failures) >= r.limits.MaxFailures
	r.mu.Unlock()
	if tripped {
		r.degrade(fmt.Sprintf("%d failures within %s, last: %v", r.limits.MaxFailures, r.limits.FailureWindow, err))
		return fmt.Errorf("%w: %s", ErrDegraded, err.Error())
	}
	return err
}

// degrade marks the instance degraded, drops its queued work, releases the
// module and tells OnDegrade subscribers. Executor only (or before it runs).
func (r *WasmRuntime) degrade(reason string) {
	r.mu.Lock()
	if r.state != stateActive {
		r.mu.Unlock()
		return
	}
	r.state = stateDegraded
	r.reason = reason
	r.queue.init()
	r.urgent.init()
	r.events = nil
	r.resync = nil
	subs := r.onDegrade
	r.onDegrade = nil
	r.mu.Unlock()

	slox.Error(r.ctx, "plugin degraded; reload it to retry", "plugin", r.name, "reason", reason)
	r.hapi.Close()
	_ = r.mod.Close(r.ctx)
	for _, fn := range subs {
		go fn(reason)
	}
}

// Close stops the executor (waiting at most for the call in progress, which
// has a deadline), calls plugin_destroy and releases the runtime.
func (r *WasmRuntime) Close() error {
	return r.close(context.Background(), false)
}

// Abort is Close for quitting: the call in progress is stopped at once
// instead of waited for, and plugin_destroy, if the guest is still usable,
// gets until ctx ends at most.
func (r *WasmRuntime) Abort(ctx context.Context) error {
	return r.close(ctx, true)
}

func (r *WasmRuntime) close(ctx context.Context, abort bool) error {
	var err error
	r.closeOnce.Do(func() {
		r.mu.Lock()
		wasActive := r.state == stateActive
		r.state = stateClosed
		r.queue.init()
		r.urgent.init()
		r.events = nil
		r.resync = nil
		r.onDegrade = nil
		r.mu.Unlock()

		close(r.stop)
		if abort {
			r.stopGuest()
		}
		<-r.exited
		for {
			select {
			case c := <-r.calls:
				if !c.taken.Swap(true) {
					c.done <- notRun{ErrClosed}
				}
				continue
			default:
			}
			break
		}
		r.hapi.Close()
		if wasActive && r.destroy != nil {
			parent := r.ctx
			if abort {
				parent = ctx
			}
			destroyCtx, cancel := context.WithTimeout(parent, r.limits.InitTimeout)
			_, _ = r.destroy.Call(destroyCtx)
			cancel()
		}
		r.stopGuest()
		err = r.rt.Close(r.ctx)
		r.cache.close(r.ctx)
	})
	return err
}

// latestQueue is a FIFO of keys where a key's job can be replaced in place.
type latestQueue struct {
	jobs  map[string]func()
	order []string
	head  int
}

func (q *latestQueue) init() {
	q.jobs = map[string]func(){}
	q.order = nil
	q.head = 0
}

func (q *latestQueue) len() int { return len(q.jobs) }

func (q *latestQueue) put(key string, job func(), limit int) bool {
	if _, ok := q.jobs[key]; ok {
		q.jobs[key] = job
		return true
	}
	if len(q.jobs) >= limit {
		return false
	}
	q.jobs[key] = job
	q.order = append(q.order, key)
	return true
}

func (q *latestQueue) pop() func() {
	for q.head < len(q.order) {
		key := q.order[q.head]
		q.order[q.head] = ""
		q.head++
		if job, ok := q.jobs[key]; ok {
			delete(q.jobs, key)
			q.compact()
			return job
		}
	}
	q.compact()
	return nil
}

func (q *latestQueue) compact() {
	if q.head == len(q.order) {
		q.order = q.order[:0]
		q.head = 0
		return
	}
	if q.head > 1024 && q.head*2 > len(q.order) {
		q.order = append(q.order[:0], q.order[q.head:]...)
		q.head = 0
	}
}

// pluginLogWriter routes Wasm stdout/stderr to slox line by line, cutting
// lines at maxLogLine so a guest cannot make the host buffer without bound.
type pluginLogWriter struct {
	log *guestLog
	mu  sync.Mutex
	buf bytes.Buffer
}

const maxLogLine = 4 << 10

func (w *pluginLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		chunk := p
		if idx >= 0 {
			chunk = p[:idx]
		}
		if room := maxLogLine - w.buf.Len(); room > 0 {
			w.buf.Write(chunk[:min(len(chunk), room)])
		}
		if idx < 0 {
			break
		}
		if w.buf.Len() > 0 {
			w.log.line(slox.Info, w.buf.String())
		}
		w.buf.Reset()
		p = p[idx+1:]
	}
	return n, nil
}
