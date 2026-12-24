package plugin

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// ObjectID names one object of one context by UID.
type ObjectID struct {
	Context string // context id
	GVR     string
	UID     string
}

// OutputRef names one plugin's output for one object. Plugin is the
// plugin's name, not its key (PluginKey): the name says whose output it is.
type OutputRef struct {
	ObjectID
	Plugin string
}

// OutputState is what is known of a plugin's output for an object.
type OutputState uint8

const (
	// Nothing is known: no attached Store holds the object and no output is
	// kept for it (never seen, deleted, evicted, or dropped when its
	// cluster disconnected).
	OutputAbsent OutputState = iota
	// An attached Store holds the object and the plugin enriches its kind,
	// but no output is kept for it yet: it is queued (or the Record is
	// metadata only, and is queued once the full object arrives).
	OutputPending
	// Value was computed for the object's current resourceVersion.
	OutputFresh
	// Value is the last output, computed for an older version of the object
	// (the new one is queued), or kept while no Store followed the object so
	// it cannot be confirmed. StaleSince says since when.
	OutputStale
	// The enricher failed for the object, its output did not fit in the
	// plugin's memory budget, or the Store keeps no bytes of the object to
	// enrich (rows-only). Reason says which.
	OutputError
	// The plugin does not enrich the kind: not loaded, disabled, lacking get
	// permission on the kind, or degraded (its breaker opened).
	OutputUnavailable
)

func (s OutputState) String() string {
	return [...]string{"absent", "pending", "fresh", "stale", "error", "unavailable"}[s]
}

// Output is one read of a plugin's output for an object. Value is shared:
// read it, never modify it.
type Output struct {
	State OutputState
	Value any
	// The object's resourceVersion Value was computed for.
	ResourceVersion string
	// For OutputStale: when the value stopped being known current (the first
	// newer version an attached Store held, or when no Store followed the
	// object any more). A panel marks a value stale once this is 2 s old
	// (PLUGIN_UI.md 3.10).
	StaleSince time.Time
	// For OutputError.
	Reason string
}

// Output reads ref's output now. It neither requires a column nor triggers
// any projection: it reads what the enrichment keeps.
func (e *Enrichment) Output(ref OutputRef) Output {
	e.mu.RLock()
	p := e.plugins[ref.Plugin]
	e.mu.RUnlock()
	if p == nil || !p.gvrs[ref.GVR] || p.degraded.Load() {
		return Output{State: OutputUnavailable}
	}
	k := kindKey{ref.Context, ref.GVR}
	_, rec := e.held(k, ref.UID)
	e.cache.mu.RLock()
	defer e.cache.mu.RUnlock()
	en := p.cache.get(k, ref.UID)
	switch {
	case en == nil && rec != nil && rec.Object.None() && !rec.MetadataOnly:
		return Output{State: OutputError, ResourceVersion: rec.ResourceVersion, Reason: failNoObject.String()}
	case en == nil && rec != nil:
		return Output{State: OutputPending}
	case en == nil:
		return Output{State: OutputAbsent}
	case en.fail != failNone && rec != nil && rec.ResourceVersion != en.rv:
		return Output{State: OutputPending}
	case en.fail != failNone:
		return Output{State: OutputError, ResourceVersion: en.rv, Reason: en.fail.String()}
	}
	out := Output{State: OutputFresh, Value: en.value, ResourceVersion: en.rv}
	if rec == nil || rec.ResourceVersion != en.rv {
		out.State = OutputStale
		since := en.staleAt
		if since == 0 || (en.retainedAt != 0 && en.retainedAt < since) {
			since = en.retainedAt
		}
		if since == 0 {
			since = nowNanos()
		}
		out.StaleSince = time.Unix(0, since)
	}
	return out
}

// WatchOutput calls fn after ref's Output may have changed: a new output,
// the object changing (the value turns stale), the object deleted, the
// plugin loaded, removed or degraded, a Store holding the object attached or
// released. Calls may be coalesced and may come when nothing changed; fn
// follows the callback rules of internal/realtime (prompt, no waiting) and
// may call Output. While watched, the object is enriched before the rest of
// the queue (Focus). cancel is idempotent.
func (e *Enrichment) WatchOutput(ref OutputRef, fn func()) (cancel func()) {
	id := objectID{kindKey{ref.Context, ref.GVR}, ref.UID}
	w := &outputWatcher{plugin: ref.Plugin, fn: fn}
	w.live.Store(true)
	e.watchMu.Lock()
	e.watchers[id] = append(e.watchers[id], w)
	e.watchMu.Unlock()
	e.nwatch.Add(1)
	unfocus := e.Focus(ref.ObjectID)
	var once sync.Once
	return func() {
		once.Do(func() {
			w.live.Store(false)
			e.watchMu.Lock()
			if ws := slices.DeleteFunc(e.watchers[id], func(x *outputWatcher) bool { return x == w }); len(ws) > 0 {
				e.watchers[id] = ws
			} else {
				delete(e.watchers, id)
			}
			e.watchMu.Unlock()
			e.nwatch.Add(-1)
			unfocus()
		})
	}
}

type outputWatcher struct {
	plugin string
	fn     func()
	live   atomic.Bool
}

// notify calls the watchers of ids.
func (e *Enrichment) notify(ids ...objectID) {
	if e.nwatch.Load() == 0 || len(ids) == 0 {
		return
	}
	var fns []*outputWatcher
	e.watchMu.Lock()
	for _, id := range ids {
		fns = append(fns, e.watchers[id]...)
	}
	e.watchMu.Unlock()
	call(fns)
}

func (e *Enrichment) notifyEntries(dropped []*entry) {
	if e.nwatch.Load() == 0 || len(dropped) == 0 {
		return
	}
	ids := make([]objectID, len(dropped))
	for i, en := range dropped {
		ids[i] = objectID{en.kind, en.uid}
	}
	e.notify(ids...)
}

// notifyWhere calls the watchers of every object match accepts.
func (e *Enrichment) notifyWhere(match func(objectID, *outputWatcher) bool) {
	if e.nwatch.Load() == 0 {
		return
	}
	var fns []*outputWatcher
	e.watchMu.Lock()
	for id, ws := range e.watchers {
		for _, w := range ws {
			if match(id, w) {
				fns = append(fns, w)
			}
		}
	}
	e.watchMu.Unlock()
	call(fns)
}

func (e *Enrichment) notifyKind(k kindKey) {
	e.notifyWhere(func(id objectID, _ *outputWatcher) bool { return id.kind == k })
}

func (e *Enrichment) notifyPlugin(name string) {
	e.notifyWhere(func(_ objectID, w *outputWatcher) bool { return w.plugin == name })
}

func call(ws []*outputWatcher) {
	for _, w := range ws {
		if w.live.Load() {
			w.fn()
		}
	}
}

// Focus marks an object as looked at until release: every plugin that
// enriches its kind enriches it ahead of its queue, now if its output is not
// for the version an attached Store holds, and at each later change. An
// object watch (WrapObjects) and WatchOutput focus their object; a panel
// over an object focuses it the same way. release is idempotent.
func (e *Enrichment) Focus(id ObjectID) (release func()) {
	o := objectID{kindKey{id.Context, id.GVR}, id.UID}
	e.focusMu.Lock()
	e.focus[o]++
	first := e.focus[o] == 1
	e.focusMu.Unlock()
	if first {
		e.prioritize(o)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			e.focusMu.Lock()
			if e.focus[o]--; e.focus[o] <= 0 {
				delete(e.focus, o)
			}
			e.focusMu.Unlock()
		})
	}
}

func (e *Enrichment) focused(o objectID) bool {
	e.focusMu.Lock()
	defer e.focusMu.Unlock()
	return e.focus[o] > 0
}

// prioritize queues o ahead of every plugin's queue where its output is not
// current.
func (e *Enrichment) prioritize(o objectID) {
	a, rec := e.held(o.kind, o.uid)
	if rec == nil || !enrichable(rec) {
		return
	}
	for _, p := range e.pluginsFor(o.kind.gvr) {
		e.cache.mu.RLock()
		en := p.cache.get(o.kind, o.uid)
		done := en != nil && en.rv == rec.ResourceVersion
		e.cache.mu.RUnlock()
		if !done {
			a.queue(p, o.uid)
		}
	}
}

// ForgetContext drops the retained outputs of a context: its cluster
// disconnected. Outputs of objects attached Stores still show stay, as the
// Stores' Records do, and go when those Stores are released, unless the
// context connected again before that (RememberContext); reconnecting
// re-enriches what changed.
func (e *Enrichment) ForgetContext(contextID string) {
	var dropped []*entry
	e.cache.mu.Lock()
	e.cache.forgotten[contextID] = true
	for p := range e.cache.plugins {
		po := &p.cache
		for k, m := range po.out {
			if k.ctx != contextID {
				continue
			}
			for _, en := range m {
				if en.inLRU {
					e.cache.unlink(po, en)
					dropped = append(dropped, en)
				}
			}
		}
	}
	e.cache.mu.Unlock()
	e.notifyEntries(dropped)
}

// RememberContext ends ForgetContext: the context's cluster connected, so
// its outputs are retained again.
func (e *Enrichment) RememberContext(contextID string) {
	e.cache.mu.Lock()
	defer e.cache.mu.Unlock()
	delete(e.cache.forgotten, contextID)
}

// WrapObjects returns inner whose watches Focus their object, so a detail
// page or drawer gets its plugin output before the rest of its kind.
func (e *Enrichment) WrapObjects(inner realtime.Objects) realtime.Objects {
	return &focusedObjects{inner: inner, e: e}
}

type focusedObjects struct {
	inner realtime.Objects
	e     *Enrichment
}

func (o *focusedObjects) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cellIDs []string) (realtime.ObjectWatch, func(), error) {
	w, release, err := o.inner.Watch(ctx, ref, need, cellIDs)
	if err != nil {
		return w, release, err
	}
	f := &watchFocus{e: o.e, ctx: ref.Context, gvr: ref.GVR, w: w}
	cancel := w.Subscribe(f.update)
	f.update()
	var once sync.Once
	return w, func() {
		once.Do(func() {
			cancel()
			f.close()
			release()
		})
	}, nil
}

// watchFocus focuses the object a watch currently shows; the UID changes
// when the object is deleted and created again under its name.
type watchFocus struct {
	e        *Enrichment
	ctx, gvr string
	w        realtime.ObjectWatch

	mu      mutex
	uid     string
	release func()
	closed  bool
}

func (f *watchFocus) update() {
	rec, _ := f.w.Current()
	uid := ""
	if rec != nil {
		uid = rec.UID
	}
	f.mu.Lock()
	if f.closed || uid == f.uid {
		f.mu.Unlock()
		return
	}
	old := f.release
	f.uid, f.release = uid, nil
	if uid != "" {
		f.release = f.e.Focus(ObjectID{Context: f.ctx, GVR: f.gvr, UID: uid})
	}
	f.mu.Unlock()
	if old != nil {
		old()
	}
}

func (f *watchFocus) close() {
	f.mu.Lock()
	f.closed = true
	release := f.release
	f.release = nil
	f.mu.Unlock()
	if release != nil {
		release()
	}
}
