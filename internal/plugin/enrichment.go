package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Enrichment runs Wasm enrichers for the realtime list engine, off the
// ingest path (docs/REALTIME_REDESIGN.md, section 6.5):
//
//   - WrapStores attaches it to every Store the engine acquires; each
//     committed change queues the object's key, latest wins, on the executor
//     of every plugin that enriches its GVR and holds get on it. Metadata
//     Records (load plans) are not queued: plugins only see full objects.
//   - The executor reads the stored object bytes when it picks the key up,
//     calls plugin_enrich, and keeps the output per (plugin, context id,
//     GVR, UID) in the output cache (output_cache.go): the last output of
//     each object, kept after the Stores holding it are released, within
//     the cache's limits.
//   - Output is announced through OnReproject (of the Projector
//     WrapProjector returns), so Stores recompute those Records: at once
//     after a quiet period, then in batches of FlushInterval, so a backfill
//     reprojects in batches rather than per object.
//   - WrapProjector's Project puts the outputs into the object as the
//     "plugins" variable before the real Projector evaluates the columns, and
//     turns a plugin column's cell into CellPending until the plugin has run
//     for the object, CellUnavailable while the plugin is degraded, and
//     CellError when the plugin failed for that object. A changed object
//     keeps its previous output until the new one replaces it.
//   - Output, WatchOutput and Focus serve consumers of one object's output
//     (output_read.go), which are enriched before the rest of the queue.
//
// Built-in cells never wait for a plugin, and a plugin only ever delays its
// own cells: each plugin has its own executor and queue.
type Enrichment struct {
	ctx context.Context

	// mu guards plugins, byGVR, attached and byKind. Never held while
	// calling a Store or a callback.
	mu       rwMutex
	plugins  map[string]*enrichedPlugin
	byGVR    map[string][]*enrichedPlugin
	attached map[realtime.Store]*attachment
	byKind   map[kindKey][]*attachment

	// Lock order: cache.mu, then mu, then an attachment's mu.
	cache *outputCache

	focusMu mutex
	focus   map[objectID]int

	watchMu  mutex
	watchers map[objectID][]*outputWatcher
	nwatch   atomic.Int32

	callHook atomic.Pointer[func(plugin string, id ObjectID)]

	reproject fanout[reprojectEvent]

	pendMu  mutex
	pending map[kindKey]map[string]realtime.ObjectKey
	kick    chan struct{}
	now     chan struct{}
	stop    chan struct{}
	done    chan struct{}
}

type reprojectEvent struct {
	ctx, gvr string
	keys     []realtime.ObjectKey
}

// objectID is one object of one context.
type objectID struct {
	kind kindKey
	uid  string
}

// FlushInterval is how long Enrichment collects outputs before announcing
// them while outputs keep coming, so a backfill reprojects in batches rather
// than per object. The first output after a quiet period is announced at
// once.
const FlushInterval = 50 * time.Millisecond

func NewEnrichment(ctx context.Context) *Enrichment {
	e := &Enrichment{
		ctx:      context.WithoutCancel(ctx),
		plugins:  map[string]*enrichedPlugin{},
		byGVR:    map[string][]*enrichedPlugin{},
		attached: map[realtime.Store]*attachment{},
		byKind:   map[kindKey][]*attachment{},
		cache:    newOutputCache(),
		focus:    map[objectID]int{},
		watchers: map[objectID][]*outputWatcher{},
		pending:  map[kindKey]map[string]realtime.ObjectKey{},
		kick:     make(chan struct{}, 1),
		now:      make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go func() {
		defer close(e.done)
		caught.Loop(context.Background(), "drawing anew what a plugin says", e.flushLoop)
	}()
	return e
}

// Close stops announcing. Plugins are not closed: they belong to their owner.
func (e *Enrichment) Close() {
	select {
	case <-e.stop:
	default:
		close(e.stop)
	}
	<-e.done
}

type enrichedPlugin struct {
	name, key string
	rt        *WasmRuntime
	gvrs      map[string]bool
	degraded  atomic.Bool

	callsMu mutex
	calls   map[string]*atomic.Int64

	// Guarded by Enrichment.cache.mu.
	cache pluginOutputs
}

func (p *enrichedPlugin) counter(gvr string) *atomic.Int64 {
	p.callsMu.Lock()
	defer p.callsMu.Unlock()
	c := p.calls[gvr]
	if c == nil {
		c = &atomic.Int64{}
		p.calls[gvr] = c
	}
	return c
}

// SetPlugin starts enriching gvrs with rt for every attached Store. Only
// GVRs the plugin holds get permission for are enriched: a plugin never
// receives objects of a kind it may not read. A plugin of the same name is
// replaced, its outputs dropped (a new version or new permissions may
// compute them differently). It returns the GVRs that were refused.
func (e *Enrichment) SetPlugin(name string, rt *WasmRuntime, gvrs []string, perms PermissionSet) (refused []string) {
	p := &enrichedPlugin{name: name, key: PluginKey(name), rt: rt, gvrs: map[string]bool{}, calls: map[string]*atomic.Int64{},
		cache: pluginOutputs{out: map[kindKey]map[string]*entry{}}}
	for _, gvr := range gvrs {
		if perms.AllowsResource(gvr, "get") {
			p.gvrs[gvr] = true
		} else {
			refused = append(refused, gvr)
		}
	}
	if len(refused) > 0 {
		slox.Warn(e.ctx, "plugin enricher kinds refused: the plugin lacks get permission on them", "plugin", name, "gvrs", refused)
	}
	e.RemovePlugin(name)
	if len(p.gvrs) == 0 || !rt.HasEnrich() {
		return refused
	}
	rt.OnDegrade(func(string) {
		p.degraded.Store(true)
		e.announceAll(p)
		e.notifyPlugin(p.name)
	})

	e.cache.add(p)
	e.mu.Lock()
	e.plugins[name] = p
	var targets []*attachment
	for gvr := range p.gvrs {
		e.byGVR[gvr] = append(slices.Clone(e.byGVR[gvr]), p)
	}
	for _, a := range e.attached {
		if p.gvrs[a.key.GVR] {
			targets = append(targets, a)
		}
	}
	e.mu.Unlock()
	// Cells computed before p was there are blank; the plugin's columns may
	// be in the set long before its module runs.
	e.announceAll(p)
	for _, a := range targets {
		a.queueAll(p)
	}
	e.notifyPlugin(p.name)
	return refused
}

// RemovePlugin stops enriching with the named plugin and drops its output;
// its cells are recomputed (and become unavailable once its columns are gone).
func (e *Enrichment) RemovePlugin(name string) {
	e.mu.Lock()
	p := e.plugins[name]
	if p == nil {
		e.mu.Unlock()
		return
	}
	delete(e.plugins, name)
	for gvr := range p.gvrs {
		e.byGVR[gvr] = slices.DeleteFunc(slices.Clone(e.byGVR[gvr]), func(q *enrichedPlugin) bool { return q == p })
	}
	e.mu.Unlock()
	e.cache.remove(p)
	e.announceAll(p)
	e.notifyPlugin(p.name)
}

// Calls reports how many times plugin was called for gvr.
func (e *Enrichment) Calls(plugin, gvr string) int64 {
	e.mu.RLock()
	p := e.plugins[plugin]
	e.mu.RUnlock()
	if p == nil {
		return 0
	}
	return p.counter(gvr).Load()
}

func (e *Enrichment) pluginsFor(gvr string) []*enrichedPlugin {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.byGVR[gvr]
}

// current reports whether p is still the registered plugin of its name.
func (e *Enrichment) current(p *enrichedPlugin) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.plugins[p.name] == p
}

// held returns the newest Record of uid among the attached Stores of k, and
// the attachment holding it; nil when none holds it.
func (e *Enrichment) held(k kindKey, uid string) (*attachment, *realtime.Record) {
	e.mu.RLock()
	atts := e.byKind[k]
	e.mu.RUnlock()
	var best *attachment
	var rec *realtime.Record
	for _, a := range atts {
		if r := a.current(uid); r != nil && (rec == nil || r.Version > rec.Version) {
			best, rec = a, r
		}
	}
	return best, rec
}

// announce collects key for the next flush; urgent (someone looks at the
// object) flushes without waiting for the interval.
func (e *Enrichment) announce(k kindKey, key realtime.ObjectKey, urgent bool) {
	e.pendMu.Lock()
	m := e.pending[k]
	if m == nil {
		m = map[string]realtime.ObjectKey{}
		e.pending[k] = m
	}
	m[key.UID] = key
	e.pendMu.Unlock()
	ch := e.kick
	if urgent {
		ch = e.now
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (e *Enrichment) announceAll(p *enrichedPlugin) {
	for gvr := range p.gvrs {
		e.reproject.Publish(reprojectEvent{gvr: gvr})
	}
}

// flushLoop publishes collected outputs: the first after a quiet period and
// those of focused objects at once, the rest at most once per FlushInterval.
// It is the only publisher of output announcements, so they reach
// subscribers one at a time and in order.
func (e *Enrichment) flushLoop() {
	var last time.Time
	for {
		select {
		case <-e.kick:
			if wait := FlushInterval - time.Since(last); wait > 0 {
				select {
				case <-time.After(wait):
				case <-e.now:
				case <-e.stop:
					return
				}
			}
		case <-e.now:
		case <-e.stop:
			return
		}
		last = time.Now()
		e.pendMu.Lock()
		pending := e.pending
		e.pending = map[kindKey]map[string]realtime.ObjectKey{}
		e.pendMu.Unlock()
		for k, m := range pending {
			keys := make([]realtime.ObjectKey, 0, len(m))
			for _, key := range m {
				keys = append(keys, key)
			}
			e.reproject.Publish(reprojectEvent{ctx: k.ctx, gvr: k.gvr, keys: keys})
		}
	}
}

// --- Projector ---

// WrapProjector returns inner with plugin output: see Enrichment. Stores,
// Views and Objects must all be given the wrapper.
func (e *Enrichment) WrapProjector(inner realtime.Projector) realtime.Projector {
	return &enrichedProjector{inner: inner, e: e}
}

type enrichedProjector struct {
	inner realtime.Projector
	e     *Enrichment
}

func (p *enrichedProjector) Columns(gvr string) *realtime.ColumnSet { return p.inner.Columns(gvr) }

func (p *enrichedProjector) Require(gvr string, ids []string) (func(), error) {
	return p.inner.Require(gvr, ids)
}

func (p *enrichedProjector) OnColumnsChanged(fn func(gvr string)) func() {
	return p.inner.OnColumnsChanged(fn)
}

// Output is announced for the context it was computed in; a plugin's
// removal or degradation for every context ("").
func (p *enrichedProjector) OnReproject(fn func(contextName, gvr string, keys []realtime.ObjectKey)) func() {
	a := p.inner.OnReproject(fn)
	b := p.e.reproject.Subscribe(func(ev reprojectEvent) { fn(ev.ctx, ev.gvr, ev.keys) })
	return func() { a(); b() }
}

// A metadata object (partial not nil) gets no plugin output: the inner
// Projector leaves plugin cells pending or unavailable.
func (p *enrichedProjector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	if partial != nil {
		return p.inner.Project(contextName, gvr, cols, obj, partial)
	}
	return p.e.project(contextName, gvr, cols, obj, func(gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured) []realtime.Cell {
		return p.inner.Project(contextName, gvr, cols, obj, partial)
	})
}

// ProjectWithStats keeps the inner Projector's debug statistics
// (realtime.StatsProjector) under the plugin layer.
func (p *enrichedProjector) ProjectWithStats(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial, st *realtime.ProjectStats) []realtime.Cell {
	sp, ok := p.inner.(realtime.StatsProjector)
	if !ok {
		return p.Project(contextName, gvr, cols, obj, partial)
	}
	if partial != nil {
		return sp.ProjectWithStats(contextName, gvr, cols, obj, partial, st)
	}
	return p.e.project(contextName, gvr, cols, obj, func(gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured) []realtime.Cell {
		return sp.ProjectWithStats(contextName, gvr, cols, obj, partial, st)
	})
}

// project binds each plugin's output for obj and fixes up its columns'
// cells. What a cell shows, by the entry of (contextName, gvr, uid):
//
//   - none: CellPending (never computed, evicted, or dropped);
//   - computed for obj's resourceVersion: the output;
//   - computed for an older resourceVersion while a Store followed the
//     object: the output, until the new one replaces it (PLUGIN_UI.md 3.10:
//     list cells carry no staleness marker);
//   - kept while no Store followed the object, which has changed since:
//     CellPending, as if none. That output may be arbitrarily old, and a
//     list cell cannot say so;
//   - failed: CellError. Degraded plugin: CellUnavailable.
func (e *Enrichment) project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, inner func(string, *realtime.ColumnSet, *unstructured.Unstructured) []realtime.Cell) []realtime.Cell {
	plugins := e.pluginsFor(gvr)
	if len(plugins) == 0 {
		return inner(gvr, cols, obj)
	}
	k := kindKey{contextName, gvr}
	uid, rv := string(obj.GetUID()), obj.GetResourceVersion()
	shown := make([]realtime.CellKind, len(plugins))
	vars := make(map[string]any, len(plugins))
	e.cache.mu.RLock()
	for i, p := range plugins {
		switch en := p.cache.get(k, uid); {
		case en == nil || en.unconfirmed(rv):
			shown[i] = realtime.CellPending
		case en.fail != failNone:
			shown[i] = realtime.CellError
		default:
			if en.value != nil {
				vars[p.key] = en.value
			}
		}
	}
	e.cache.mu.RUnlock()
	obj.Object[PluginsField] = vars
	cells := inner(gvr, cols, obj)
	for i, id := range cols.IDs {
		name, ok := PluginOfCell(id)
		if !ok || i >= len(cells) {
			continue
		}
		j := slices.IndexFunc(plugins, func(p *enrichedPlugin) bool { return p.name == name })
		if j < 0 {
			continue
		}
		switch {
		case plugins[j].degraded.Load():
			cells[i] = realtime.StateCell(realtime.CellUnavailable)
		case shown[j] != realtime.CellNull:
			cells[i] = realtime.StateCell(shown[j])
		}
	}
	return cells
}

// PluginColumnID is the id of a plugin's list column in the Projector's set:
// "<plugin>/<column id>". Plugin names cannot contain "/", so these never
// collide with descriptor columns.
func PluginColumnID(plugin, id string) string { return plugin + "/" + id }

// PluginOfCell returns the plugin a column, input or sort cell id belongs to.
func PluginOfCell(id string) (string, bool) {
	id = strings.TrimPrefix(id, "sort:")
	if strings.HasPrefix(id, "cel:") {
		return "", false
	}
	name, _, ok := strings.Cut(id, "/")
	return name, ok && name != ""
}

// --- Stores ---

// WrapStores returns inner with every acquired Store attached to e while
// referenced.
func (e *Enrichment) WrapStores(inner realtime.Stores) realtime.Stores {
	return &enrichedStores{inner: inner, e: e}
}

type enrichedStores struct {
	inner realtime.Stores
	e     *Enrichment
}

func (s *enrichedStores) Acquire(ctx context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	st, release, err := s.inner.Acquire(ctx, key)
	if err != nil {
		return st, release, err
	}
	s.e.attach(st)
	var once sync.Once
	return st, func() {
		once.Do(func() {
			s.e.detach(st)
			release()
		})
	}, nil
}

func (s *enrichedStores) AcquireExisting(ctx context.Context, key realtime.SourceKey) (realtime.Store, func(), bool) {
	st, release, ok := s.inner.AcquireExisting(ctx, key)
	if !ok {
		return nil, nil, false
	}
	s.e.attach(st)
	var once sync.Once
	return st, func() {
		once.Do(func() {
			s.e.detach(st)
			release()
		})
	}, true
}

func (s *enrichedStores) Lookup(key realtime.SourceKey) realtime.Store { return s.inner.Lookup(key) }

func (s *enrichedStores) Normalize(sc realtime.Scope) realtime.Scope { return s.inner.Normalize(sc) }

func (s *enrichedStores) AcquireScope(ctx context.Context, sc realtime.Scope) (realtime.Coverage, func(), error) {
	cov, release, err := s.inner.AcquireScope(ctx, sc)
	if err != nil {
		return cov, release, err
	}
	w := &coverageWatch{e: s.e, cov: cov, held: map[realtime.Store]bool{}}
	// Before the first sync, which may take long: a change meanwhile is noticed.
	cancel := cov.Subscribe(func() {
		go func() {
			defer caught.Panic(s.e.ctx, "giving plugins the objects of a list", nil)
			w.sync()
		}()
	})
	w.sync()
	var once sync.Once
	return cov, func() {
		once.Do(func() {
			cancel()
			w.close()
			release()
		})
	}, nil
}

// coverageWatch keeps the Stores of one Coverage attached. Coverage callbacks
// only start a sync on another goroutine; syncs serialise on mu.
type coverageWatch struct {
	e      *Enrichment
	cov    realtime.Coverage
	mu     sync.Mutex
	held   map[realtime.Store]bool
	closed bool
}

func (w *coverageWatch) sync() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	now := map[realtime.Store]bool{}
	for _, st := range w.cov.Current().Stores {
		now[st] = true
		if !w.held[st] {
			w.e.attach(st)
			w.held[st] = true
		}
	}
	for st := range w.held {
		if !now[st] {
			delete(w.held, st)
			w.e.detach(st)
		}
	}
}

func (w *coverageWatch) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	for st := range w.held {
		w.e.detach(st)
	}
	w.held = nil
}

// attachment is one Store e follows, shared by every reference to it.
type attachment struct {
	e     *Enrichment
	store realtime.Store
	key   realtime.SourceKey
	kind  kindKey
	refs  int

	mu   mutex
	recs map[string]*realtime.Record
	// The UIDs deleted since the snapshot that attach is taking; nil once that
	// is in recs.
	gone     map[string]bool
	cancel   func()
	closed   bool
	overflow map[*enrichedPlugin]bool
}

func (e *Enrichment) attach(st realtime.Store) {
	e.mu.Lock()
	if a := e.attached[st]; a != nil {
		a.refs++
		e.mu.Unlock()
		return
	}
	key := st.Key()
	k := kindKey{key.Context, key.GVR}
	a := &attachment{e: e, store: st, key: key, kind: k, refs: 1, recs: map[string]*realtime.Record{}, gone: map[string]bool{}, overflow: map[*enrichedPlugin]bool{}}
	e.attached[st] = a
	e.byKind[k] = append(slices.Clone(e.byKind[k]), a)
	e.mu.Unlock()
	attached := false
	defer func() {
		if !attached { // a panic, after which it can be attached once more
			e.detach(st)
		}
	}()

	snapshot, cancel := st.Subscribe(a)
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		cancel()
		attached = true
		return
	}
	a.cancel = cancel
	for _, rec := range snapshot {
		if _, ok := a.recs[rec.UID]; !ok && !a.gone[rec.UID] {
			a.recs[rec.UID] = rec
		}
	}
	a.gone = nil
	a.mu.Unlock()
	plugins := e.pluginsFor(k.gvr)
	e.follow(plugins, a, snapshot)
	for _, p := range plugins {
		a.queueAll(p)
	}
	e.notifyKind(k)
	attached = true
}

// cacheChunk bounds how many objects one hold of the cache lock covers when a
// whole Store is attached or detached, so projection is never blocked long.
const cacheChunk = 1024

// follow marks the outputs of recs as followed again: off the retained LRU,
// and stale where the object has changed since its output was computed. What
// counts is what a holds now, asked under the cache lock: a may have been
// detached, or the object deleted, since it was given recs, and unfollow has
// then let go of the output, which nothing would do again.
func (e *Enrichment) follow(plugins []*enrichedPlugin, a *attachment, recs []*realtime.Record) {
	if len(plugins) == 0 {
		return
	}
	now := nowNanos()
	for chunk := range slices.Chunk(recs, cacheChunk) {
		e.cache.mu.Lock()
		for _, rec := range chunk {
			cur := a.current(rec.UID)
			if cur == nil {
				continue
			}
			for _, p := range plugins {
				if en := p.cache.get(a.kind, rec.UID); en != nil {
					e.cache.follow(&p.cache, en, cur.ResourceVersion, now)
				}
			}
		}
		e.cache.mu.Unlock()
	}
}

func (e *Enrichment) detach(st realtime.Store) {
	e.mu.Lock()
	a := e.attached[st]
	if a == nil {
		e.mu.Unlock()
		return
	}
	a.refs--
	if a.refs > 0 {
		e.mu.Unlock()
		return
	}
	delete(e.attached, st)
	if others := slices.DeleteFunc(slices.Clone(e.byKind[a.kind]), func(o *attachment) bool { return o == a }); len(others) == 0 {
		delete(e.byKind, a.kind)
	} else {
		e.byKind[a.kind] = others
	}
	e.mu.Unlock()

	a.mu.Lock()
	a.closed = true
	cancel := a.cancel
	recs := a.recs
	a.recs = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	uids := make([]string, 0, len(recs))
	for uid := range recs {
		uids = append(uids, uid)
	}
	// Read once a holds nothing: a plugin set later follows nothing through a.
	e.unfollow(e.pluginsFor(a.kind.gvr), a.kind, uids, false)
	e.notifyKind(a.kind)
}

// unfollow lets go of the outputs of uids, which a Store no longer holds:
// kept as retained, or dropped when the objects were deleted or their
// outputs are not retained, then evicted down to the limits. Outputs whose
// object another attached Store holds stay as they are. That is decided
// under the cache lock: a Store attached meanwhile follows its outputs under
// it too, after its Records are in place, so it either is seen here or finds
// what this left.
func (e *Enrichment) unfollow(plugins []*enrichedPlugin, k kindKey, uids []string, deleted bool) {
	if len(plugins) == 0 || len(uids) == 0 {
		return
	}
	now := nowNanos()
	var dropped []*entry
	for chunk := range slices.Chunk(uids, cacheChunk) {
		e.cache.mu.Lock()
		keep := !deleted && e.cache.retainable(k)
		e.mu.RLock()
		atts := e.byKind[k]
		e.mu.RUnlock()
		for _, uid := range chunk {
			if slices.ContainsFunc(atts, func(a *attachment) bool { return a.current(uid) != nil }) {
				continue
			}
			for _, p := range plugins {
				po := &p.cache
				if po.removed {
					continue
				}
				if deleted && po.calling != nil && *po.calling == (objectID{k, uid}) {
					po.deleted = true
				}
				switch en := po.get(k, uid); {
				case en == nil:
				case keep:
					e.cache.retain(po, en, now)
				default:
					e.cache.unlink(po, en)
				}
			}
		}
		for _, p := range plugins {
			ev, _ := e.cache.evict(p, 0)
			dropped = append(dropped, ev...)
		}
		e.cache.mu.Unlock()
	}
	e.notifyEntries(dropped)
}

func (a *attachment) current(uid string) *realtime.Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.recs[uid]
}

func (a *attachment) OnChanges(changes []realtime.Change) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	var changed []*realtime.Record
	var deleted []string
	for _, c := range changes {
		if c.Old != nil && (c.New == nil || c.Old.UID != c.New.UID) {
			delete(a.recs, c.Old.UID)
			if a.gone != nil {
				a.gone[c.Old.UID] = true
			}
			deleted = append(deleted, c.Old.UID)
		}
		if c.New == nil {
			continue
		}
		a.recs[c.New.UID] = c.New
		changed = append(changed, c.New)
	}
	a.mu.Unlock()

	e := a.e
	plugins := e.pluginsFor(a.key.GVR)
	e.unfollow(plugins, a.kind, deleted, true)
	var todo [][]string
	if len(plugins) > 0 && len(changed) > 0 {
		todo = e.observe(plugins, a, changed)
	}
	// Watchers learn of the change (Stale) before the new output can come.
	if e.nwatch.Load() > 0 {
		ids := make([]objectID, 0, len(changed)+len(deleted))
		for _, uid := range deleted {
			ids = append(ids, objectID{a.kind, uid})
		}
		for _, rec := range changed {
			ids = append(ids, objectID{a.kind, rec.UID})
		}
		e.notify(ids...)
	}
	for i, p := range plugins {
		if todo == nil {
			break
		}
		for _, uid := range todo[i] {
			if !a.queue(p, uid) {
				break
			}
		}
	}
}

// observe follows the outputs of changed Records, as follow does, and returns,
// per plugin, the UIDs whose output is not for their current resourceVersion.
func (e *Enrichment) observe(plugins []*enrichedPlugin, a *attachment, changed []*realtime.Record) [][]string {
	todo := make([][]string, len(plugins))
	now := nowNanos()
	e.cache.mu.Lock()
	defer e.cache.mu.Unlock()
	for _, rec := range changed {
		cur := a.current(rec.UID)
		if cur == nil || !enrichable(cur) {
			continue
		}
		for i, p := range plugins {
			if en := p.cache.get(a.kind, rec.UID); en != nil {
				e.cache.follow(&p.cache, en, cur.ResourceVersion, now)
				if en.rv == cur.ResourceVersion {
					continue
				}
			}
			todo[i] = append(todo[i], rec.UID)
		}
	}
	return todo
}

func (a *attachment) OnStatus(realtime.Status) {}

// queue schedules uid on p's executor: ahead of the queue while someone looks
// at the object (Focus). On overflow it asks for a requeue of everything
// once the queue has room, and returns false.
func (a *attachment) queue(p *enrichedPlugin, uid string) bool {
	e := a.e
	key := a.kind.ctx + "/" + a.kind.gvr + "/" + uid
	job := func() { e.run(p, a.kind, uid) }
	var ok bool
	if e.focused(objectID{a.kind, uid}) {
		ok = p.rt.EnqueueFirst(key, job)
	} else {
		ok = p.rt.Enqueue(key, job)
	}
	if ok {
		return true
	}
	if active, _ := p.rt.State(); !active {
		return false
	}
	a.mu.Lock()
	first := !a.overflow[p] && !a.closed
	a.overflow[p] = true
	a.mu.Unlock()
	if first {
		p.rt.Resync(func() {
			a.mu.Lock()
			delete(a.overflow, p)
			a.mu.Unlock()
			a.queueAll(p)
		})
	}
	return false
}

// queueAll queues every Record whose output is not for its current
// resourceVersion.
func (a *attachment) queueAll(p *enrichedPlugin) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	recs := make([]*realtime.Record, 0, len(a.recs))
	for _, rec := range a.recs {
		recs = append(recs, rec)
	}
	a.mu.Unlock()
	var todo []string
	e := a.e
	e.cache.mu.RLock()
	for _, rec := range recs {
		if !enrichable(rec) {
			continue
		}
		if en := p.cache.get(a.kind, rec.UID); en != nil && en.rv == rec.ResourceVersion {
			continue
		}
		todo = append(todo, rec.UID)
	}
	e.cache.mu.RUnlock()
	for _, uid := range todo {
		if !a.queue(p, uid) {
			return
		}
	}
}

// enrichable reports whether plugins are called for rec: never for a
// metadata Record (load plans), whose plugin cells stay pending or
// unavailable; it is queued when the full Record commits, as a change. Nor
// for a Record without object bytes (a rows-only Store): there is nothing to
// hand the plugin, and no entry is kept for it (Output reports the reason).
func enrichable(rec *realtime.Record) bool { return !rec.MetadataOnly && !rec.Object.None() }

// run enriches the newest Record of uid among the attached Stores of k.
// Executor only.
func (e *Enrichment) run(p *enrichedPlugin, k kindKey, uid string) {
	if p.degraded.Load() || !e.current(p) {
		return
	}
	// Before the Record is read, so a delete after that is noticed.
	e.cache.mu.Lock()
	p.cache.calling, p.cache.deleted = &objectID{k, uid}, false
	e.cache.mu.Unlock()
	defer func() {
		e.cache.mu.Lock()
		p.cache.calling = nil
		e.cache.mu.Unlock()
	}()
	_, rec := e.held(k, uid)
	if rec == nil || !enrichable(rec) {
		return
	}
	e.cache.mu.RLock()
	en := p.cache.get(k, uid)
	done := en != nil && en.rv == rec.ResourceVersion
	e.cache.mu.RUnlock()
	if done {
		return
	}
	if hook := e.callHook.Load(); hook != nil {
		(*hook)(p.name, ObjectID{Context: k.ctx, GVR: k.gvr, UID: uid})
	}
	fail := failNone
	p.counter(k.gvr).Add(1)
	out, err := p.rt.callEnrich(k.ctx, k.gvr, rec.Object.JSON())
	if errors.Is(err, ErrDegraded) {
		return
	}
	var value any
	if err == nil {
		value, err = decodeOutput(out)
	}
	if err != nil {
		slox.Debug(e.ctx, "plugin enricher failed for an object", "plugin", p.name, "context", k.ctx, "gvr", k.gvr, "uid", uid, "error", err)
		value, fail = nil, failEnrich
	}
	// The object may have changed or been released meanwhile: the output is
	// stored for the version it was computed from, as followed only if a
	// Store still holds the object. Nothing is stored for one deleted
	// meanwhile, or released and not to be retained.
	e.cache.mu.Lock()
	_, cur := e.held(k, uid)
	var stored bool
	var dropped []*entry
	if cur != nil || (!p.cache.deleted && e.cache.retainable(k)) {
		dropped, stored = e.cache.put(e.ctx, p, k, uid, rec.ResourceVersion, value, fail, cur, nowNanos())
	}
	e.cache.mu.Unlock()
	if !stored {
		return
	}
	e.announce(k, realtime.ObjectKey{UID: uid, Namespace: rec.Namespace, Name: rec.Name}, e.focused(objectID{k, uid}))
	e.notify(objectID{k, uid})
	e.notifyEntries(dropped)
}

// fanout delivers values to subscribers one Publish at a time. Subscribe's
// cancel never waits; a Publish already running may still call a cancelled
// subscriber once.
type fanout[T any] struct {
	mu   sync.Mutex
	pub  sync.Mutex
	subs []*fanoutSub[T]
}

type fanoutSub[T any] struct {
	fn   func(T)
	live atomic.Bool
}

func (f *fanout[T]) Subscribe(fn func(T)) func() {
	s := &fanoutSub[T]{fn: fn}
	s.live.Store(true)
	f.mu.Lock()
	f.subs = append(f.subs, s)
	f.mu.Unlock()
	return func() {
		s.live.Store(false)
		f.mu.Lock()
		f.subs = slices.DeleteFunc(f.subs, func(x *fanoutSub[T]) bool { return x == s })
		f.mu.Unlock()
	}
}

func (f *fanout[T]) Publish(v T) {
	f.pub.Lock()
	defer f.pub.Unlock()
	f.mu.Lock()
	subs := slices.Clone(f.subs)
	f.mu.Unlock()
	for _, s := range subs {
		if s.live.Load() {
			s.fn(v)
		}
	}
}

// PluginsField is the CEL variable that holds plugin enricher output, one
// entry per plugin under its PluginKey: plugins.<key>.<field>.
const PluginsField = "plugins"

// PluginKey is a plugin's entry under PluginsField: its name in camelCase,
// so "cert-manager" is plugins.certManager.
func PluginKey(name string) string {
	var b strings.Builder
	upper := false
	for _, r := range name {
		if r == '-' {
			upper = true
			continue
		}
		if upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(r)
	}
	return b.String()
}

// decodeOutput decodes a plugin's JSON output, keeping integers exact.
func decodeOutput(out []byte) (any, error) {
	if len(out) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return normalizeNumbers(v), nil
}

// normalizeNumbers turns json.Number into int64 or float64, the types the
// CEL bindings and unstructured helpers expect.
func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, item := range t {
			t[k] = normalizeNumbers(item)
		}
	case []any:
		for i, item := range t {
			t[i] = normalizeNumbers(item)
		}
	}
	return v
}
