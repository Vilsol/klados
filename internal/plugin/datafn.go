package plugin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

const (
	// maxDataTimeout is the longest a data function may run.
	maxDataTimeout = 2 * time.Second
	// dataCallsPerSecond is how often klados calls the data functions of a plugin.
	dataCallsPerSecond = 10
	// invalidateDelay is how long ui.invalidate waits for more of its kind.
	invalidateDelay = 250 * time.Millisecond
	// dataKept is how long a result is kept that no panel reads.
	dataKept = time.Minute
	// A function that failed is called again after dataRetry, then after twice as
	// long each time.
	dataRetry    = 10 * time.Second
	maxDataRetry = 5 * time.Minute
	// Of one plugin: results, their memory, and the kinds of result that
	// ui.invalidate tells apart until they are called again.
	maxDataResults = 512
	maxDataBytes   = 32 << 20
	maxInvalidated = 64
	// behindAfter: a call that is due for longer means that the plugin wants more
	// calls than it gets.
	behindAfter = 15 * time.Second
	// helmReleases have the values of Secrets.
	helmReleases = "helm.v1.releases"
)

// DataCall is what a panel asks a data function.
type DataCall struct {
	Plugin, Context string
	Fn              types.DataFunction
	// Args are its arguments, a JSON object with sorted keys.
	Args json.RawMessage
	// Target is the panel's object, of a function that depends on it: only what
	// the result is kept by is told to the guest.
	Target *Target
	// Shown is the kind that the panel is about, also when the function is not
	// told. The result does not depend on it.
	Shown string
}

func (c DataCall) key() string {
	t := c.Target
	if t != nil {
		t = &Target{GVR: t.GVR, Namespace: t.Namespace, Name: t.Name, UID: t.UID}
	}
	b, _ := json.Marshal([]any{c.Context, c.Fn, c.Args, t})
	sum := sha256.Sum256(b)
	return string(sum[:])
}

func (c DataCall) timeout(def time.Duration) time.Duration {
	d, err := time.ParseDuration(c.Fn.Timeout)
	if err != nil || d <= 0 {
		return def
	}
	return min(d, maxDataTimeout)
}

func (c DataCall) refresh() time.Duration {
	if c.Fn.Refresh == nil {
		return 0
	}
	d, _ := time.ParseDuration(*c.Fn.Refresh)
	return d
}

// DataError is what a data function says of why it has no result.
type DataError struct{ Message string }

func (e *DataError) Error() string { return e.Message }

// ErrNoData: the module was built without data functions.
var ErrNoData = errors.New("the plugin's Wasm module has no data functions (plugin_data); rebuild it with the current klados plugin SDK")

// Data calls a data function and returns its result, as JSON. It changes
// nothing on any cluster. NotRun(err) says that it was not called.
func (r *WasmRuntime) Data(ctx context.Context, c DataCall, settings string) (json.RawMessage, error) {
	if r.data == nil {
		return nil, notRun{ErrNoData}
	}
	payload, err := json.Marshal(map[string]any{
		"fn": c.Fn.Name, "context": c.Context, "contextName": r.hapi.contextName(c.Context), "target": c.Target, "args": c.Args, "settings": settingsJSON(settings),
	})
	if err != nil {
		return nil, notRun{err}
	}
	timeout := c.timeout(r.limits.CallTimeout)
	var data json.RawMessage
	err = r.await(ctx, func() error {
		defer r.hapi.enterWaited(c.Context, dataReads, &waited{ctx: ctx, margin: timeout / 4, data: true})()
		out, err := r.invoke(timeout, "plugin_data", r.data, payload, true)
		if err != nil {
			return err
		}
		if data, err = parseData(out); err != nil {
			if _, says := errors.AsType[*DataError](err); says {
				return err
			}
			return r.soft(err)
		}
		return nil
	}, true)
	return data, err
}

func parseData(out []byte) (json.RawMessage, error) {
	var a struct {
		Data  json.RawMessage `json:"data"`
		Error string          `json:"error"`
	}
	switch err := json.Unmarshal(out, &a); {
	case err != nil:
		return nil, errors.New("plugin_data answered with no valid JSON")
	case a.Error != "":
		return nil, &DataError{plainMessage(a.Error)}
	case len(a.Data) == 0:
		return json.RawMessage("null"), nil
	}
	return a.Data, nil
}

// plainMessage is a guest's text in one line, without what a user cannot see.
func plainMessage(s string) string {
	s = visible(s)
	if len(s) > 500 {
		s = strings.ToValidUTF8(s[:500], "") + "…"
	}
	return s
}

// DataRunner is WasmRuntime as DataFunctions uses it.
type DataRunner interface {
	Data(ctx context.Context, c DataCall, settings string) (json.RawMessage, error)
	OnDegrade(fn func(reason string))
}

// DataFunctions has the results of the data functions of all plugins, for the
// panels that read them (docs/PLUGIN_UI.md, 6.1). Equal calls share one result,
// which is computed while a panel wants it: at first, when its object or the
// settings changed, when the plugin says that it is out of date
// (Invalidate), and every so often if it declares that. A plugin has one call at
// a time, at most dataCallsPerSecond, and rests after each for as long as it took,
// so that its enrichers and commands get their share. Nothing here waits for a
// guest.
type DataFunctions struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// Warn shows a text on a plugin's page. Set before use.
	Warn func(plugin, text string)

	mu      sync.Mutex
	plugins map[string]*dataPlugin
}

func NewDataFunctions(ctx context.Context) *DataFunctions {
	f := &DataFunctions{Warn: func(string, string) {}, plugins: map[string]*dataPlugin{}}
	f.ctx, f.cancel = context.WithCancel(ctx)
	return f
}

// Close ends every call and returns once nothing of them runs.
func (f *DataFunctions) Close() {
	f.mu.Lock()
	f.cancel()
	plugins := slices.Collect(maps.Values(f.plugins))
	f.mu.Unlock()
	for _, p := range plugins {
		p.locked(func() { p.ended = true })
	}
	f.wg.Wait()
}

func (f *DataFunctions) plugin(name string) *dataPlugin {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.plugins[name]
	if p == nil {
		p = &dataPlugin{f: f, name: name, ended: f.ctx.Err() != nil, results: map[string]*dataResult{}, invalid: map[string]invalidation{}, warned: map[string]bool{}}
		f.plugins[name] = p
	}
	return p
}

// SetPlugin has rt compute the plugin's results from now on. settings gives the
// plugin's settings.
func (f *DataFunctions) SetPlugin(name string, rt DataRunner, settings func() string) {
	p := f.plugin(name)
	p.locked(func() {
		p.unload()
		p.rt, p.settings, p.used = rt, settings, settings()
		for _, r := range p.results {
			r.asked = time.Now()
		}
		p.ctx, p.stop = context.WithCancel(f.ctx)
	})
	rt.OnDegrade(func(reason string) {
		p.locked(func() {
			if p.rt == rt {
				p.broken = reason
				for _, r := range p.results {
					r.changed = true
				}
			}
		})
	})
}

// RemovePlugin forgets the plugin's results. What panels read waits for
// SetPlugin.
func (f *DataFunctions) RemovePlugin(name string) {
	p := f.plugin(name)
	p.locked(p.unload)
}

// Invalidate marks the results of fn, or of all functions when "", with args, or
// any when nil, as out of date.
func (f *DataFunctions) Invalidate(name, fn string, args json.RawMessage) error {
	inv := invalidation{fn: fn}
	if len(args) > 0 {
		if len(args) > ui.MaxFnArgs {
			return fmt.Errorf("ui.invalidate: the arguments are larger than %d KiB", ui.MaxFnArgs>>10)
		}
		v, err := decodeOutput(args)
		if err != nil {
			return fmt.Errorf("ui.invalidate: %w", err)
		}
		if v != nil {
			b, _ := json.Marshal(v)
			inv.args = string(b)
		}
	}
	f.plugin(name).invalidate(inv)
	return nil
}

// SettingsChanged says that the plugin's settings may be others now.
func (f *DataFunctions) SettingsChanged(name string) {
	p := f.plugin(name)
	p.locked(func() {
		if p.settings == nil || p.settings() == p.used {
			return
		}
		p.used = p.settings()
		for _, r := range p.results {
			r.outdate(time.Now())
		}
	})
}

// ContextChanged says that the cluster was away, so whatever was computed from
// it may be out of date; with gone, that it is not connected any more, and that
// nothing of it is kept.
func (f *DataFunctions) ContextChanged(id string, gone bool) {
	f.mu.Lock()
	plugins := slices.Collect(maps.Values(f.plugins))
	f.mu.Unlock()
	for _, p := range plugins {
		p.locked(func() {
			for _, r := range p.results {
				if r.call.Context == id {
					if gone {
						p.empty(r)
					}
					r.outdate(time.Now())
				}
			}
		})
	}
}

type invalidation struct{ fn, args string }

// dataPlugin is what is known of one plugin's data functions.
type dataPlugin struct {
	f    *DataFunctions
	name string

	mu    sync.Mutex
	ended bool
	// Of the module that runs: nil without one. broken is why it does not any
	// more.
	rt       DataRunner
	ctx      context.Context
	stop     context.CancelFunc
	broken   string
	settings func() string
	used     string // the settings of the results

	results map[string]*dataResult
	bytes   int64
	// What was invalidated since invalidAt; everything with all.
	invalid   map[string]invalidation
	all       bool
	invalidAt time.Time

	calling bool
	rest    time.Time
	starts  [dataCallsPerSecond]time.Time // the newest ones, the oldest at next
	next    int
	timer   *time.Timer
	warned  map[string]bool
}

// dataResult is the result of one call, as long as somebody reads it and
// dataKept longer.
type dataResult struct {
	key     string
	call    DataCall
	watches map[*DataWatch]struct{}
	left    time.Time // the last watch did

	// due is when to compute it, zero for not at all; asked, since when a panel
	// that is shown reads it.
	due, asked time.Time
	// changed: the watches are to be told.
	changed bool
	calls   int
	fails   int
	sum     [sha256.Size]byte
	cost    int64
	now     DataResult
	// secret: a panel of a Secret or a Helm release read it, which may have some.
	secret bool
}

// DataResult is what a panel reads of a data function.
type DataResult struct {
	// Known: Value is the last result it had.
	Known bool
	Value any
	// Error is why the last call has no result, "" when it has.
	Error string
	// Unavailable is why the function cannot be called, "" when it can.
	Unavailable string
	// Since is when Value became out of date, zero while it is not.
	Since time.Time
	// Bytes is about how much memory Value takes.
	Bytes int
	// Version is another for every other Value, Error and Unavailable.
	Version uint64
}

// locked runs fn, plans what comes next, and tells the watches whose result
// changed.
func (p *dataPlugin) locked(fn func()) {
	var tell []func()
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		fn()
		p.plan(time.Now())
		for _, r := range p.results {
			if r.changed {
				r.changed = false
				for w := range r.watches {
					tell = append(tell, w.changed)
				}
			}
		}
	}()
	for _, fn := range tell {
		fn()
	}
}

// unload lets go of the module and of everything that it computed.
func (p *dataPlugin) unload() {
	if p.stop != nil {
		p.stop()
	}
	p.rt, p.stop, p.broken, p.calling = nil, nil, "", false
	p.invalid, p.all, p.invalidAt, p.warned = map[string]invalidation{}, false, time.Time{}, map[string]bool{}
	now := time.Now()
	for _, r := range p.results {
		p.empty(r)
		r.due, r.now.Since, r.fails = now, time.Time{}, 0
	}
}

func (p *dataPlugin) empty(r *dataResult) {
	p.bytes -= r.cost
	r.cost, r.sum, r.changed = 0, [sha256.Size]byte{}, true
	r.now = DataResult{Version: r.now.Version + 1}
}

// outdate has r computed anew from at on.
func (r *dataResult) outdate(at time.Time) {
	if r.due.IsZero() || at.Before(r.due) {
		r.due = at
	}
	if r.now.Known && r.now.Since.IsZero() {
		r.now.Since, r.changed = time.Now(), true
	}
}

func (r *dataResult) wanted() bool {
	for w := range r.watches {
		if w.wants {
			return true
		}
	}
	return false
}

func (p *dataPlugin) invalidate(inv invalidation) {
	key := inv.fn + "\x00" + inv.args
	p.mu.Lock()
	_, known := p.invalid[key]
	known = known || p.all
	p.mu.Unlock()
	if known {
		return // whoever floods costs no more than this
	}
	p.locked(func() {
		if p.invalidAt.IsZero() {
			p.invalidAt = time.Now()
		}
		if p.invalid[key] = inv; len(p.invalid) > maxInvalidated {
			p.all = true
		}
	})
}

// plan starts the call that is due the longest, if it may begin now, and comes
// back when there is something to do. p.mu held.
func (p *dataPlugin) plan(now time.Time) {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	if p.ended {
		return
	}
	var next time.Time
	at := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	if !p.invalidAt.IsZero() {
		if t := p.invalidAt.Add(invalidateDelay); now.Before(t) {
			at(t)
		} else {
			p.applyInvalid(now)
		}
	}
	var first *dataResult
	for key, r := range p.results {
		if len(r.watches) == 0 {
			if t := r.left.Add(dataKept); now.Before(t) {
				at(t)
			} else {
				p.drop(key)
			}
		} else if !r.due.IsZero() && r.wanted() && (first == nil || r.due.Before(first.due)) {
			first = r
		}
	}
	if first != nil && p.rt != nil && p.broken == "" && !p.calling {
		t := first.due
		for _, other := range []time.Time{p.rest, p.starts[p.next].Add(time.Second)} {
			if other.After(t) {
				t = other
			}
		}
		if now.Before(t) {
			at(t)
		} else {
			p.call(first, now)
		}
	}
	if !next.IsZero() {
		p.timer = time.AfterFunc(next.Sub(now), func() { p.locked(func() {}) })
	}
}

func (p *dataPlugin) applyInvalid(now time.Time) {
	for _, r := range p.results {
		for _, inv := range p.invalid {
			if p.all || (inv.fn == "" || inv.fn == r.call.Fn.Name) && (inv.args == "" || inv.args == string(r.call.Args)) {
				r.outdate(now)
				break
			}
		}
	}
	p.invalid, p.all, p.invalidAt = map[string]invalidation{}, false, time.Time{}
}

func (p *dataPlugin) drop(key string) {
	p.bytes -= p.results[key].cost
	delete(p.results, key)
}

// call computes r. p.mu held.
func (p *dataPlugin) call(r *dataResult, now time.Time) {
	if now.Sub(r.due) > behindAfter && now.Sub(r.asked) > behindAfter {
		p.warn("rate", fmt.Sprintf("its data functions are wanted more often than klados calls them: %d times a second, and at most half of the time", dataCallsPerSecond))
	}
	p.calling = true
	p.starts[p.next] = now
	p.next = (p.next + 1) % len(p.starts)
	r.due = time.Time{}
	r.calls++
	if r.now.Known && r.now.Since.IsZero() {
		r.now.Since, r.changed = now, true
	}
	ctx, rt, call, settings := p.ctx, p.rt, r.call, p.used
	p.f.wg.Go(func() {
		defer caught.Panic(ctx, "taking in what a plugin's function says", nil)
		out, err := rt.Data(ctx, call, settings)
		took := time.Since(now)
		p.locked(func() {
			if p.ctx != ctx || p.rt == nil {
				return // loaded anew meanwhile
			}
			p.calling = false
			p.rest = time.Now().Add(took)
			if p.results[r.key] == r {
				p.answered(r, out, err, took)
			}
		})
	})
}

// answered takes in what the function said. p.mu held.
func (p *dataPlugin) answered(r *dataResult, out json.RawMessage, err error, took time.Duration) {
	now, fn := time.Now(), r.call.Fn.Name
	slox.Debug(p.f.ctx, "plugin data function called", "plugin", p.name, "function", fn, "context", r.call.Context, "took", took, "bytes", len(out), "failed", err != nil)
	if err == nil {
		err = p.store(r, out)
	}
	was := r.now
	switch {
	case errors.Is(err, ErrNoData):
		r.now.Unavailable = err.Error()
	case errors.Is(err, ErrDegraded), errors.Is(err, ErrClosed):
		// OnDegrade says why, SetPlugin goes on.
	case err != nil:
		r.now.Error = plainMessage(err.Error())
		if r.fails == 0 {
			why := r.now.Error
			if _, says := errors.AsType[*DataError](err); says {
				// Its words may quote an object. Its panel has them.
				why = "it answered with an error"
			}
			slox.Warn(p.f.ctx, "plugin data function failed", "plugin", p.name, "function", fn, "error", why)
			p.warn("failed\x00"+fn, fmt.Sprintf("data function %s failed: %s", fn, why))
		}
		r.outdate(now.Add(min(dataRetry<<min(r.fails, 10), maxDataRetry)))
		r.fails++
	default:
		r.now.Error, r.now.Unavailable, r.fails = "", "", 0
		r.now.Since = time.Time{}
		if !r.due.IsZero() {
			r.now.Since = now
		}
		if d := r.call.refresh(); d > 0 && (r.due.IsZero() || now.Add(d).Before(r.due)) {
			r.due = now.Add(d)
		}
	}
	if r.now.Error != was.Error || r.now.Unavailable != was.Unavailable {
		r.now.Version++
	}
	r.changed = true
}

// store keeps out as r's value.
func (p *dataPlugin) store(r *dataResult, out json.RawMessage) error {
	sum := sha256.Sum256(out)
	if r.now.Known && sum == r.sum {
		return nil
	}
	v, err := decodeOutput(out)
	if err != nil {
		return errors.New("its result is no valid JSON")
	}
	cost := valueCost(v)
	for p.bytes-r.cost+cost > maxDataBytes {
		if !p.evict(r) {
			return fmt.Errorf("its result has no room: the results of a plugin's data functions take at most %d MiB", maxDataBytes>>20)
		}
	}
	p.bytes += cost - r.cost
	r.cost, r.sum = cost, sum
	r.now.Known, r.now.Value, r.now.Bytes = true, v, int(cost)
	r.now.Version++
	return nil
}

// evict drops the result that nobody has read for the longest, but not keep.
func (p *dataPlugin) evict(keep *dataResult) bool {
	oldest := ""
	for key, r := range p.results {
		if r != keep && len(r.watches) == 0 && (oldest == "" || r.left.Before(p.results[oldest].left)) {
			oldest = key
		}
	}
	if oldest == "" {
		return false
	}
	p.drop(oldest)
	return true
}

// warn shows text on the plugin's page, once for a load and key. p.mu held.
func (p *dataPlugin) warn(key, text string) {
	if !p.warned[key] {
		p.warned[key] = true
		p.f.wg.Go(func() { p.f.Warn(p.name, text) })
	}
}

// DataWatch is a panel's hold on a result. Its methods may be called from any
// goroutine and do not wait for the plugin.
type DataWatch struct {
	p       *dataPlugin
	r       *dataResult // nil when refused
	changed func()
	wants   bool
}

// Watch holds the result of c; changed runs after it may have changed, also
// before Watch returns. It must not block.
func (f *DataFunctions) Watch(c DataCall, changed func()) *DataWatch {
	p := f.plugin(c.Plugin)
	w := &DataWatch{p: p, changed: changed, wants: true}
	c.Args = json.RawMessage(cmp.Or(string(c.Args), "{}"))
	key := c.key()
	p.locked(func() {
		r := p.results[key]
		if r == nil {
			if len(p.results) >= maxDataResults && !p.evict(nil) {
				return
			}
			r = &dataResult{key: key, call: c, watches: map[*DataWatch]struct{}{}, due: time.Now()}
			p.results[key] = r
		}
		w.r = r
		r.secret = r.secret || len(ui.Blanked(c.Shown)) > 0 || c.Shown == helmReleases
		if !r.wanted() {
			r.asked = time.Now()
		}
		r.watches[w] = struct{}{}
		r.retarget(c.Target)
	})
	return w
}

// Result is what there is now.
func (w *DataWatch) Result() DataResult {
	if w.r == nil {
		return DataResult{Error: fmt.Sprintf("a plugin has at most %d results of data functions at a time", maxDataResults)}
	}
	w.p.mu.Lock()
	defer w.p.mu.Unlock()
	out := w.r.now
	if w.p.broken != "" {
		out.Unavailable = "the plugin was stopped: " + w.p.broken
	}
	return out
}

func (w *DataWatch) with(fn func(r *dataResult)) {
	if w.r != nil {
		w.p.locked(func() { fn(w.r) })
	}
}

// Want tells whether the panel is shown: a result that no such panel reads is not
// computed.
func (w *DataWatch) Want(wants bool) {
	w.with(func(r *dataResult) {
		if wants && !r.wanted() {
			r.asked = time.Now()
		}
		w.wants = wants
	})
}

// Refresh has the function called again now.
func (w *DataWatch) Refresh() {
	w.with(func(r *dataResult) { r.outdate(time.Now()) })
}

// Retarget says which version the panel's object has now.
func (w *DataWatch) Retarget(t *Target) {
	if t == nil || w.r == nil {
		return
	}
	w.p.mu.Lock()
	same := w.r.call.Target != nil && w.r.call.Target.ResourceVersion == t.ResourceVersion
	w.p.mu.Unlock()
	if same {
		return
	}
	w.with(func(r *dataResult) { r.retarget(t) })
}

func (r *dataResult) retarget(t *Target) {
	if t == nil || r.call.Target == nil || t.ResourceVersion == r.call.Target.ResourceVersion {
		return
	}
	r.call.Target = new(*t)
	r.outdate(time.Now())
}

// Close lets go of the result.
func (w *DataWatch) Close() {
	w.with(func(r *dataResult) {
		delete(r.watches, w)
		if len(r.watches) > 0 {
			return
		}
		r.left = time.Now()
		if r.secret {
			// It is not kept longer than it is shown (output_cache.go).
			w.p.drop(r.key)
		}
	})
}
