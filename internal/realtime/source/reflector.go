package source

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Options tune a Reflector.
type Options struct {
	// Wait between list-and-watch cycles that failed or ended; it grows to
	// Cap with jitter and resets after a cycle that ran for ResetAfter.
	Backoff    wait.Backoff
	ResetAfter time.Duration
	// How often a list-only API (no watch verb) is listed again.
	PollInterval time.Duration
	// Stream initial lists through a watch with sendInitialEvents
	// (WatchList) when the API server supports it. Off by default: the
	// initial snapshot is then a LIST with resourceVersion "0", which the
	// API server answers from its watch cache without waiting for etcd and
	// gzip-compresses, and the watch starts from its resourceVersion. A
	// WatchList snapshot is consistent (as fresh as etcd) but waits for the
	// watch cache to catch up first, and watch responses are never
	// compressed (docs/REALTIME_REDESIGN.md, section 5.5).
	WatchList bool
	// How often a syncing Source reports its progress.
	ProgressInterval time.Duration
	// Page size of a polling Source's lists. (The reflector's own lists ask
	// for client-go's default of 500; a resourceVersion "0" list served from
	// the watch cache ignores it.)
	PageSize int64
}

// DefaultOptions are the reflector's own defaults (800 ms doubling to 30 s,
// reset after 2 minutes), with WatchList off.
func DefaultOptions() Options {
	return Options{
		Backoff:          wait.Backoff{Duration: 800 * time.Millisecond, Factor: 2, Jitter: 1, Steps: math.MaxInt32, Cap: 30 * time.Second},
		ResetAfter:       2 * time.Minute,
		PollInterval:     30 * time.Second,
		ProgressInterval: time.Second,
		PageSize:         500,
	}
}

// Reflector is the realtime.Source for one key of a real cluster: a
// client-go Reflector whose ListerWatcher is wrapped twice. The list and
// watch functions stream every object into the Sink as it is decoded, so no
// whole list is ever held (the reflector's own list and its WatchList
// temporary store see nothing but empty pages and a placeholder), and they
// observe every API error, which is where the Source's health comes from.
type Reflector struct {
	conn Connector
	key  realtime.SourceKey
	step realtime.LoadStep
	opts Options
}

var _ realtime.Source = (*Reflector)(nil)

// New builds the Reflector of key's default step.
func New(conn Connector, key realtime.SourceKey, opts Options) *Reflector {
	return NewStep(conn, key, realtime.DefaultPlan().Steps[0], opts)
}

// NewStep builds the Reflector of one step of key's load plan: it lists and
// watches the key's selector ANDed with the step's, and a metadata step
// yields metadata objects (realtime.SourceFactory).
func NewStep(conn Connector, key realtime.SourceKey, step realtime.LoadStep, opts Options) *Reflector {
	return &Reflector{conn: conn, key: key, step: step, opts: opts}
}

// api resolves the step's API on the current connection.
func (r *Reflector) api() (API, error) {
	api, err := r.conn.API(r.key)
	if err != nil {
		return nil, err
	}
	return forStep(api, r.step), nil
}

// NewFactory builds Reflectors for cluster keys and defers to virtual for the
// GVRs it names (Helm releases, port-forwards).
func NewFactory(conn Connector, opts Options, virtual map[string]realtime.SourceFactory) realtime.SourceFactory {
	return func(key realtime.SourceKey, step realtime.LoadStep) (realtime.Source, error) {
		if f, ok := virtual[key.GVR]; ok {
			return f(key, step)
		}
		return NewStep(conn, key, step, opts), nil
	}
}

func (r *Reflector) Run(ctx context.Context, sink realtime.Sink) {
	g := &guard{inner: sink}
	defer g.close()
	d := newDiag(ctx, r.key)
	h := &health{sink: g, interval: r.opts.ProgressInterval}
	lw := &listerWatcher{r: r, h: h, sink: g, d: d}
	watchBackoff := r.opts.Backoff
	refl := cache.NewReflectorWithOptions(lw, nil, lw.store(), cache.ReflectorOptions{
		Name:            fmt.Sprintf("klados %s/%s/%s", r.key.Context, r.key.GVR, r.key.Namespace),
		TypeDescription: r.key.GVR,
		Backoff:         &watchBackoff,
	})
	backoff := r.opts.Backoff
	if d != nil {
		slox.Debug(ctx, "rt.source.run", "store", d.store, "watchlist", r.opts.WatchList, "page_size", r.opts.PageSize)
		defer func() { slox.Debug(ctx, "rt.source.stop", "store", d.store, "since_start_ms", d.sinceStart()) }()
	}
	reason := "start"
	for {
		changed := r.conn.Changed(r.key.Context)
		// A cycle runs on the connection it started with: a disconnect, a
		// removed context or new credentials end it at once, so no list or
		// watch keeps using a client built from the old rest.Config, and
		// the next cycle asks the Connector again.
		cycle, endCycle := context.WithCancel(ctx)
		go func() {
			select {
			case <-changed:
				endCycle()
			case <-cycle.Done():
			}
		}()
		start := time.Now()
		if d != nil {
			d.cycles++
			slox.Debug(ctx, "rt.source.cycle", "store", d.store, "cycle", d.cycles, "reason", reason, "since_start_ms", d.sinceStart())
		}
		h.cycle()
		lw.reset()
		// What one panics at, the next cycle may get over; until then the
		// status says it, as for any other error.
		_, err := caught.Do(ctx, "following a kind of a cluster", func() (struct{}, error) {
			return struct{}{}, refl.ListAndWatchWithContext(cycle)
		})
		failure, pollOnly := lw.failure(err)
		if pollOnly && ctx.Err() == nil && !closed(changed) {
			r.poll(cycle, lw, h)
		}
		endCycle()
		if d != nil {
			slox.Debug(ctx, "rt.source.cycle.end", "store", d.store, "cycle", d.cycles, "duration_ms", realtime.Ms(time.Since(start)),
				"error", failure, "poll_only", pollOnly, "connection_changed", closed(changed), "cancelled", ctx.Err() != nil)
		}
		if ctx.Err() != nil {
			return
		}
		if closed(changed) {
			backoff = r.opts.Backoff
			reason = "connection_changed"
			continue
		}
		if pollOnly {
			reason = "poll"
			continue
		}
		reason = "retry"
		if failure != nil {
			reason = "retry_after_error"
		}
		if time.Since(start) >= r.opts.ResetAfter {
			backoff = r.opts.Backoff
		}
		wake := changed
		switch {
		case failure == nil:
		case errors.Is(failure, ErrDisconnected):
			h.set(realtime.StateDisconnected, "Cluster disconnected")
		case apierrors.IsForbidden(failure):
			// Not retried on a timer (section 5.5): only a reconnect, or the
			// Store restarting the Source after a permissions refresh.
			h.set(realtime.StateForbidden, message(failure))
			d.waitForChange(realtime.StateForbidden)
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
			reason = "connection_changed_after_forbidden"
			continue
		case unsupported(failure):
			h.set(realtime.StateUnsupported, message(failure))
			d.waitForChange(realtime.StateUnsupported)
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
			reason = "connection_changed_after_unsupported"
			continue
		case apierrors.IsBadRequest(failure):
			// A request that can never succeed (a field the kind cannot
			// select on): not retried on a timer, like a 403. A Store with a
			// load plan falls back to its default plan on it.
			h.set(realtime.StateInvalidQuery, message(failure))
			d.waitForChange(realtime.StateInvalidQuery)
			select {
			case <-ctx.Done():
				return
			case <-changed:
			}
			reason = "connection_changed_after_invalid_query"
			continue
		case apierrors.IsResourceExpired(failure) || apierrors.IsGone(failure):
			// The history moved past the watch: an ordinary relist, not an error.
			h.set(realtime.StateRelisting, "")
			reason = "expired"
		default:
			h.set(realtime.StateError, message(failure))
			slox.Warn(ctx, "realtime source: list and watch failed", "key", r.key, "error", failure)
		}
		delay := backoff.Step()
		waited := time.Now()
		woke := "timer"
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-wake:
			backoff = r.opts.Backoff
			woke = "connection_changed"
		case <-t.C:
		}
		t.Stop()
		if d != nil {
			slox.Debug(ctx, "rt.source.backoff", "store", d.store, "delay_ms", realtime.Ms(delay), "waited_ms", realtime.Ms(time.Since(waited)),
				"woke", woke, "reason", reason, "error", failure)
		}
	}
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// poll serves a list-only API: list, Replace, wait, repeat (StatePolling),
// until ctx (the cycle) ends.
func (r *Reflector) poll(ctx context.Context, lw *listerWatcher, h *health) {
	for {
		lw.reset()
		if err := lw.listAll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, ErrDisconnected) {
				h.set(realtime.StateDisconnected, "Cluster disconnected")
			} else {
				h.set(realtime.StateError, message(err))
			}
		} else {
			h.polled()
		}
		t := time.NewTimer(r.opts.PollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func unsupported(err error) bool {
	return apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err)
}

func message(err error) string {
	if m, ok := errors.AsType[UserMessager](err); ok {
		return m.UserMessage()
	}
	if status, ok := err.(apierrors.APIStatus); ok && status.Status().Message != "" {
		return status.Status().Message
	}
	return err.Error()
}

// guard serialises Sink calls and drops those that arrive after Run
// returned: the reflector lists on a goroutine of its own, which can
// outlive a cancelled Run by one call.
type guard struct {
	mu     sync.Mutex
	inner  realtime.Sink
	closed bool
}

func (g *guard) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}

func (g *guard) BeginReplace() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.inner.BeginReplace()
	}
}

func (g *guard) Upsert(obj *unstructured.Unstructured) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.inner.Upsert(obj)
	}
}

func (g *guard) Delete(uid, resourceVersion string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.inner.Delete(uid, resourceVersion)
	}
}

func (g *guard) EndReplace(rv string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.inner.EndReplace(rv)
	}
}

func (g *guard) ReportLoad(s realtime.LoadStats) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if lr, ok := g.inner.(realtime.LoadReporter); ok && !g.closed {
		lr.ReportLoad(s)
	}
}

func (g *guard) SetStatus(s realtime.Status) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.closed {
		g.inner.SetStatus(s)
	}
}

// health turns what the ListerWatcher sees into Source states (section 7.6).
type health struct {
	sink     *guard
	interval time.Duration

	mu           sync.Mutex
	everLive     bool
	cur          realtime.Status
	snapshot     bool
	synced       int
	expected     int64
	lastProgress time.Time
}

func (h *health) set(state realtime.SourceState, msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.setLocked(state, msg)
}

func (h *health) setLocked(state realtime.SourceState, msg string) {
	if h.cur.State == state && h.cur.Message == msg {
		return
	}
	h.cur = realtime.Status{State: state, Message: msg, Synced: h.synced, Expected: h.expected, Since: time.Now()}
	h.sink.SetStatus(h.cur)
}

// cycle marks the start of a list-and-watch cycle, which always lists.
func (h *health) cycle() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.everLive {
		h.setLocked(realtime.StateRelisting, "")
	} else if h.cur.State == realtime.StateUnspecified {
		h.setLocked(realtime.StateSyncing, "")
	}
}

func (h *health) begin() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snapshot, h.synced, h.expected, h.lastProgress = true, 0, 0, time.Now()
}

func (h *health) upserted() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.snapshot {
		return
	}
	h.synced++
	if h.synced%256 != 0 || time.Since(h.lastProgress) < h.interval {
		return
	}
	h.progressLocked()
}

// paged takes a list page's remainingItemCount: the snapshot then expects
// what it has plus what remains, reported with each page. Servers send it on
// paginated lists only (not from the watch cache, not with selectors).
func (h *health) paged(remaining *int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.snapshot || remaining == nil || *remaining < 0 {
		return
	}
	h.expected = int64(h.synced) + *remaining
	h.progressLocked()
}

func (h *health) progressLocked() {
	h.lastProgress = time.Now()
	state := realtime.StateSyncing
	if h.everLive {
		state = realtime.StateRelisting
	}
	h.cur = realtime.Status{State: state, Synced: h.synced, Expected: h.expected, Since: h.cur.Since}
	h.sink.SetStatus(h.cur)
}

func (h *health) live() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snapshot, h.everLive = false, true
	h.setLocked(realtime.StateLive, "")
}

// recovered returns a live Source to LIVE after the reflector's own watch
// retries got through.
func (h *health) recovered() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.everLive && !h.snapshot && h.cur.State == realtime.StateError {
		h.setLocked(realtime.StateLive, "")
	}
}

func (h *health) polled() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snapshot, h.everLive = false, true
	h.setLocked(realtime.StatePolling, "")
}

// listerWatcher is the reflector's ListerWatcher. It resolves the API on
// every call, so a reconnect takes effect without a new reflector, and it
// remembers the last error of the current cycle.
type listerWatcher struct {
	r    *Reflector
	h    *health
	sink *guard
	// Debug logging only; nil otherwise.
	d *diag

	mu       sync.Mutex
	lastErr  error
	pollOnly bool
}

var (
	_ cache.ListerWatcherWithContext = (*listerWatcher)(nil)
	_ cache.ListerWatcher            = (*listerWatcher)(nil)
)

// IsWatchListSemanticsUnSupported is how client-go asks whether the initial
// list may stream.
func (lw *listerWatcher) IsWatchListSemanticsUnSupported() bool { return !lw.r.opts.WatchList }

func (lw *listerWatcher) reset() {
	lw.mu.Lock()
	lw.lastErr = nil
	lw.mu.Unlock()
}

func (lw *listerWatcher) fail(err error) {
	lw.mu.Lock()
	lw.lastErr = err
	if apierrors.IsMethodNotSupported(err) {
		lw.pollOnly = true
	}
	lw.mu.Unlock()
}

func (lw *listerWatcher) succeed() {
	lw.mu.Lock()
	lw.lastErr = nil
	lw.mu.Unlock()
}

// failure is what ended a cycle: the error ListAndWatch returned, else the
// last one the API produced. pollOnly is set when the list worked but the API
// cannot watch.
func (lw *listerWatcher) failure(err error) (error, bool) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	if err == nil {
		err = lw.lastErr
	}
	return err, lw.pollOnly && lw.h.isLive()
}

func (h *health) isLive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.everLive
}

// uidOf is what the Store knows u by. An extension API server may give its
// objects no UID (metrics.k8s.io does not): they go by their names.
func uidOf(u *unstructured.Unstructured) string {
	if uid := u.GetUID(); uid != "" {
		return string(uid)
	}
	return u.GetNamespace() + "/" + u.GetName()
}

func (lw *listerWatcher) upsert(u *unstructured.Unstructured) {
	if u.GetUID() == "" {
		u.SetUID(types.UID(uidOf(u)))
	}
	if lw.d == nil {
		lw.sink.Upsert(u)
		lw.h.upserted()
		return
	}
	ns, name := u.GetNamespace(), u.GetName()
	t := time.Now()
	lw.sink.Upsert(u)
	lw.d.upserted(ns, name, time.Since(t))
	lw.h.upserted()
}

// listPage is api.List, measured into a page line while debug logging is on.
func (lw *listerWatcher) listPage(ctx context.Context, api API, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	if lw.d == nil {
		meta, err := api.List(ctx, opts, each)
		if err == nil && meta.Continue != "" {
			lw.h.paged(meta.RemainingItemCount)
		}
		return meta, err
	}
	st := &reqStats{}
	t := time.Now()
	meta, err := api.List(withReqStats(ctx, st), opts, each)
	lw.d.pageDone(st, st.ttfb, time.Since(t), meta.Continue != "", meta.RemainingItemCount, meta.ResourceVersion, err)
	if err == nil && meta.Continue != "" {
		lw.h.paged(meta.RemainingItemCount)
	}
	return meta, err
}

func (lw *listerWatcher) List(opts metav1.ListOptions) (runtime.Object, error) {
	return lw.ListWithContext(context.Background(), opts)
}

func (lw *listerWatcher) Watch(opts metav1.ListOptions) (watch.Interface, error) {
	return lw.WatchWithContext(context.Background(), opts)
}

func (lw *listerWatcher) ListWithContext(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
	api, err := lw.r.api()
	if err != nil {
		lw.fail(err)
		return nil, err
	}
	// The reflector does not wait for a list it stopped, so one cut short by
	// the end of a cycle must not write into the next cycle's snapshot.
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if opts.Continue == "" {
		lw.sink.BeginReplace()
		lw.h.begin()
		if lw.d != nil {
			lw.d.begin("list", opts.ResourceVersion, string(opts.ResourceVersionMatch), opts.Limit)
		}
	}
	meta, err := lw.listPage(ctx, api, opts, func(u *unstructured.Unstructured) {
		if ctx.Err() == nil {
			lw.upsert(u)
		}
	})
	if err != nil {
		lw.fail(err)
		return nil, err
	}
	lw.succeed()
	list := &unstructured.UnstructuredList{Object: map[string]any{"apiVersion": "v1", "kind": "List"}}
	list.SetResourceVersion(meta.ResourceVersion)
	list.SetContinue(meta.Continue)
	return list, nil
}

func (lw *listerWatcher) WatchWithContext(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	api, err := lw.r.api()
	if err != nil {
		lw.fail(err)
		return nil, err
	}
	initial := opts.SendInitialEvents != nil && *opts.SendInitialEvents
	if initial {
		lw.sink.BeginReplace()
		lw.h.begin()
		if lw.d != nil {
			lw.d.begin("watchlist", opts.ResourceVersion, string(opts.ResourceVersionMatch), 0)
		}
	}
	var st *reqStats
	if lw.d != nil {
		st = &reqStats{}
		ctx = withReqStats(ctx, st)
	}
	w, err := api.Watch(ctx, opts)
	if err != nil {
		if lw.d != nil {
			lw.d.watchFailed(st, st.ttfb, opts.ResourceVersion, initial, err)
		}
		lw.fail(err)
		// The reflector retries these itself without ending the cycle, so
		// they surface here or not at all.
		if utilnet.IsConnectionRefused(err) || apierrors.IsTooManyRequests(err) {
			lw.h.set(realtime.StateError, message(err))
		}
		return nil, err
	}
	lw.succeed()
	lw.h.recovered()
	var wd *watchDiag
	if lw.d != nil {
		wd = lw.d.watchStarted(st, st.ttfb, opts.ResourceVersion, initial, opts.TimeoutSeconds, opts.AllowWatchBookmarks)
	}
	return observe(w, lw, wd), nil
}

// listAll lists every page into one snapshot (polling).
func (lw *listerWatcher) listAll(ctx context.Context) error {
	api, err := lw.r.api()
	if err != nil {
		return err
	}
	lw.sink.BeginReplace()
	lw.h.begin()
	opts := metav1.ListOptions{Limit: lw.r.opts.PageSize}
	if lw.d != nil {
		lw.d.begin("poll", "", "", opts.Limit)
	}
	rv := ""
	for {
		meta, err := lw.listPage(ctx, api, opts, lw.upsert)
		if err != nil {
			return err
		}
		if rv == "" {
			rv = meta.ResourceVersion
		}
		if meta.Continue == "" {
			lw.reportLoad(rv)
			lw.sink.EndReplace(rv)
			return nil
		}
		opts.Continue = meta.Continue
	}
}

func (lw *listerWatcher) store() *reflectorStore { return &reflectorStore{lw: lw} }

// reflectorStore is the reflector's store. It holds nothing: objects go to
// the Sink as they arrive, and Replace only closes the snapshot the list or
// streaming watch opened.
type reflectorStore struct{ lw *listerWatcher }

var _ cache.TransformingStore = (*reflectorStore)(nil)

// placeholder is what the WatchList temporary store keeps per object; the
// object itself already went to the Sink.
var placeholder = &metav1.ObjectMeta{}

func asUnstructured(obj any) *unstructured.Unstructured {
	switch o := obj.(type) {
	case *unstructured.Unstructured:
		return o
	case runtime.Object:
		m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(o)
		if err != nil {
			return nil
		}
		return &unstructured.Unstructured{Object: m}
	}
	return nil
}

func (s *reflectorStore) Add(obj any) error {
	if u := asUnstructured(obj); u != nil {
		s.lw.upsert(u)
	}
	return nil
}

func (s *reflectorStore) Update(obj any) error { return s.Add(obj) }

// Delete passes the deletion's resourceVersion: a watch DELETED event's
// object is the object as deleted. A DeletedFinalStateUnknown has none.
func (s *reflectorStore) Delete(obj any) error {
	final := true
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj, final = d.Obj, false
	}
	if u := asUnstructured(obj); u != nil {
		rv := ""
		if final {
			rv = u.GetResourceVersion()
		}
		s.lw.sink.Delete(uidOf(u), rv)
	}
	return nil
}

// reportLoad ends the snapshot's debug totals and hands them to the Sink.
func (lw *listerWatcher) reportLoad(rv string) {
	if lw.d == nil {
		return
	}
	if load, ok := lw.d.end(rv); ok {
		lw.sink.ReportLoad(load)
	}
}

func (s *reflectorStore) Replace(_ []any, resourceVersion string) error {
	s.lw.reportLoad(resourceVersion)
	s.lw.sink.EndReplace(resourceVersion)
	s.lw.h.live()
	return nil
}

func (s *reflectorStore) Resync() error { return nil }

func (s *reflectorStore) Transformer() cache.TransformFunc {
	return func(obj any) (any, error) {
		if u := asUnstructured(obj); u != nil {
			s.lw.upsert(u)
			return placeholder, nil
		}
		return obj, nil
	}
}

// observedWatch forwards a watch and records its error events as the
// cycle's last error.
type observedWatch struct {
	inner watch.Interface
	out   chan watch.Event
	done  chan struct{}
	once  sync.Once
}

func observe(w watch.Interface, lw *listerWatcher, wd *watchDiag) watch.Interface {
	o := &observedWatch{inner: w, out: make(chan watch.Event), done: make(chan struct{})}
	go func() {
		defer close(o.out)
		reason := "closed"
		if wd != nil {
			defer func() { wd.end(reason) }()
		}
		for {
			select {
			case <-o.done:
				reason = "stopped"
				return
			case e, ok := <-w.ResultChan():
				if !ok {
					return
				}
				if e.Type == watch.Error {
					lw.fail(apierrors.FromObject(e.Object))
				}
				if wd != nil {
					wd.event(e)
				}
				select {
				case o.out <- e:
				case <-o.done:
					reason = "stopped"
					return
				}
			}
		}
	}()
	return o
}

func (o *observedWatch) Stop() {
	o.once.Do(func() {
		close(o.done)
		o.inner.Stop()
	})
}

func (o *observedWatch) ResultChan() <-chan watch.Event { return o.out }
