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
//     calls plugin_enrich, and keeps the output per (plugin, GVR, UID).
//   - Output is announced in batches through OnReproject (of the Projector
//     WrapProjector returns), so Stores recompute those Records.
//   - WrapProjector's Project puts the outputs into the object as the
//     "plugins" variable before the real Projector evaluates the columns, and
//     turns a plugin column's cell into CellPending until the plugin has run
//     for the object, CellUnavailable while the plugin is degraded, and
//     CellError when the plugin failed for that object.
//
// Built-in cells never wait for a plugin, and a plugin only ever delays its
// own cells: each plugin has its own executor and queue.
type Enrichment struct {
	ctx context.Context

	// mu guards plugins, byGVR and attached. Never held while calling a
	// Store or a callback.
	mu       sync.RWMutex
	plugins  map[string]*enrichedPlugin
	byGVR    map[string][]*enrichedPlugin
	attached map[realtime.Store]*attachment

	reproject fanout[reprojectEvent]

	pendMu  sync.Mutex
	pending map[string]map[string]realtime.ObjectKey
	kick    chan struct{}
	stop    chan struct{}
	done    chan struct{}
}

type reprojectEvent struct {
	gvr  string
	keys []realtime.ObjectKey
}

// FlushInterval is how long Enrichment collects outputs before announcing
// them, so a backfill reprojects in batches rather than per object.
const FlushInterval = 50 * time.Millisecond

func NewEnrichment(ctx context.Context) *Enrichment {
	e := &Enrichment{
		ctx:      context.WithoutCancel(ctx),
		plugins:  map[string]*enrichedPlugin{},
		byGVR:    map[string][]*enrichedPlugin{},
		attached: map[realtime.Store]*attachment{},
		pending:  map[string]map[string]realtime.ObjectKey{},
		kick:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go e.flushLoop()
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

	mu    sync.RWMutex
	out   map[string]map[string]output
	calls map[string]*atomic.Int64
}

type output struct {
	rv     string
	value  any
	failed bool
}

func (p *enrichedPlugin) get(gvr, uid string) (output, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	o, ok := p.out[gvr][uid]
	return o, ok
}

func (p *enrichedPlugin) set(gvr, uid string, o output) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.out[gvr]
	if m == nil {
		m = map[string]output{}
		p.out[gvr] = m
	}
	m[uid] = o
}

func (p *enrichedPlugin) drop(gvr, uid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.out[gvr], uid)
}

func (p *enrichedPlugin) counter(gvr string) *atomic.Int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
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
// replaced. It returns the GVRs that were refused.
func (e *Enrichment) SetPlugin(name string, rt *WasmRuntime, gvrs []string, perms PermissionSet) (refused []string) {
	p := &enrichedPlugin{name: name, key: PluginKey(name), rt: rt, gvrs: map[string]bool{}, out: map[string]map[string]output{}, calls: map[string]*atomic.Int64{}}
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
	})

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
	for _, a := range targets {
		a.queueAll(p)
	}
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
	e.announceAll(p)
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

func (e *Enrichment) plugin(name string) *enrichedPlugin {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.plugins[name]
}

func (e *Enrichment) announce(gvr string, key realtime.ObjectKey) {
	e.pendMu.Lock()
	m := e.pending[gvr]
	if m == nil {
		m = map[string]realtime.ObjectKey{}
		e.pending[gvr] = m
	}
	m[key.UID] = key
	e.pendMu.Unlock()
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

func (e *Enrichment) announceAll(p *enrichedPlugin) {
	for gvr := range p.gvrs {
		e.reproject.Publish(reprojectEvent{gvr: gvr})
	}
}

// flushLoop publishes collected outputs at most once per FlushInterval. It is
// the only publisher of output announcements, so they reach subscribers one
// at a time and in order.
func (e *Enrichment) flushLoop() {
	defer close(e.done)
	for {
		select {
		case <-e.kick:
		case <-e.stop:
			return
		}
		select {
		case <-time.After(FlushInterval):
		case <-e.stop:
			return
		}
		e.pendMu.Lock()
		pending := e.pending
		e.pending = map[string]map[string]realtime.ObjectKey{}
		e.pendMu.Unlock()
		for gvr, m := range pending {
			keys := make([]realtime.ObjectKey, 0, len(m))
			for _, k := range m {
				keys = append(keys, k)
			}
			e.reproject.Publish(reprojectEvent{gvr: gvr, keys: keys})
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

// Plugin output is keyed by kind and uid, not by cluster, so a plugin's
// reprojection is announced for every context ("").
func (p *enrichedProjector) OnReproject(fn func(contextName, gvr string, keys []realtime.ObjectKey)) func() {
	a := p.inner.OnReproject(fn)
	b := p.e.reproject.Subscribe(func(ev reprojectEvent) { fn("", ev.gvr, ev.keys) })
	return func() { a(); b() }
}

// A metadata object (partial not nil) gets no plugin output: the inner
// Projector leaves plugin cells pending or unavailable.
func (p *enrichedProjector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	if partial != nil {
		return p.inner.Project(contextName, gvr, cols, obj, partial)
	}
	return p.e.project(gvr, cols, obj, func(gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured) []realtime.Cell {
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
	return p.e.project(gvr, cols, obj, func(gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured) []realtime.Cell {
		return sp.ProjectWithStats(contextName, gvr, cols, obj, partial, st)
	})
}

func (e *Enrichment) project(gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, inner func(string, *realtime.ColumnSet, *unstructured.Unstructured) []realtime.Cell) []realtime.Cell {
	plugins := e.pluginsFor(gvr)
	uid := string(obj.GetUID())
	if len(plugins) > 0 {
		vars := make(map[string]any, len(plugins))
		for _, p := range plugins {
			if o, ok := p.get(gvr, uid); ok && !o.failed && o.value != nil {
				vars[p.key] = o.value
			}
		}
		obj.Object[PluginsField] = vars
	}
	cells := inner(gvr, cols, obj)
	for i, id := range cols.IDs {
		name, ok := PluginOfCell(id)
		if !ok || i >= len(cells) {
			continue
		}
		p := e.plugin(name)
		if p == nil || !p.gvrs[gvr] {
			continue
		}
		o, done := p.get(gvr, uid)
		switch {
		case p.degraded.Load():
			cells[i] = realtime.StateCell(realtime.CellUnavailable)
		case !done:
			cells[i] = realtime.StateCell(realtime.CellPending)
		case o.failed:
			cells[i] = realtime.StateCell(realtime.CellError)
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
	w.sync()
	cancel := cov.Subscribe(func() { go w.sync() })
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
		}
	}
	for st := range w.held {
		if !now[st] {
			w.e.detach(st)
		}
	}
	w.held = now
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
	refs  int

	mu       sync.Mutex
	recs     map[string]*realtime.Record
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
	a := &attachment{e: e, store: st, key: st.Key(), refs: 1, recs: map[string]*realtime.Record{}, overflow: map[*enrichedPlugin]bool{}}
	e.attached[st] = a
	e.mu.Unlock()

	snapshot, cancel := st.Subscribe(a)
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		cancel()
		return
	}
	a.cancel = cancel
	for _, rec := range snapshot {
		if _, ok := a.recs[rec.UID]; !ok {
			a.recs[rec.UID] = rec
		}
	}
	a.mu.Unlock()
	for _, p := range e.pluginsFor(a.key.GVR) {
		a.queueAll(p)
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
	var others []*attachment
	for _, o := range e.attached {
		if o.key.GVR == a.key.GVR {
			others = append(others, o)
		}
	}
	plugins := e.byGVR[a.key.GVR]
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
	// Output for objects no other attached Store holds would never see their
	// delete; drop it.
	for uid := range recs {
		if slices.ContainsFunc(others, func(o *attachment) bool { return o.current(uid) != nil }) {
			continue
		}
		for _, p := range plugins {
			p.drop(a.key.GVR, uid)
		}
	}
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
		if c.New == nil {
			if c.Old != nil {
				delete(a.recs, c.Old.UID)
				deleted = append(deleted, c.Old.UID)
			}
			continue
		}
		if c.Old != nil && c.Old.UID != c.New.UID {
			delete(a.recs, c.Old.UID)
		}
		a.recs[c.New.UID] = c.New
		changed = append(changed, c.New)
	}
	a.mu.Unlock()

	plugins := a.e.pluginsFor(a.key.GVR)
	for _, p := range plugins {
		for _, uid := range deleted {
			p.drop(a.key.GVR, uid)
		}
		for _, rec := range changed {
			if !enrichable(rec) {
				continue
			}
			if o, ok := p.get(a.key.GVR, rec.UID); ok && o.rv == rec.ResourceVersion {
				continue
			}
			if !a.queue(p, rec.UID) {
				break
			}
		}
	}
}

func (a *attachment) OnStatus(realtime.Status) {}

// queue schedules uid on p's executor. On overflow it asks for a requeue of
// everything once the queue has room, and returns false.
func (a *attachment) queue(p *enrichedPlugin, uid string) bool {
	gvr := a.key.GVR
	ok := p.rt.Enqueue(gvr+"/"+uid, func() { a.run(p, uid) })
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
	for _, rec := range recs {
		if !enrichable(rec) {
			continue
		}
		if o, ok := p.get(a.key.GVR, rec.UID); ok && o.rv == rec.ResourceVersion {
			continue
		}
		if !a.queue(p, rec.UID) {
			return
		}
	}
}

// enrichable reports whether plugins are called for rec: never for a
// metadata Record (load plans), whose plugin cells stay pending or
// unavailable; it is queued when the full Record commits, as a change.
func enrichable(rec *realtime.Record) bool { return !rec.MetadataOnly }

// run enriches the newest Record of uid. Executor only.
func (a *attachment) run(p *enrichedPlugin, uid string) {
	rec := a.current(uid)
	gvr := a.key.GVR
	if rec == nil || !enrichable(rec) || p.degraded.Load() {
		return
	}
	if o, ok := p.get(gvr, uid); ok && o.rv == rec.ResourceVersion {
		return
	}
	o := output{rv: rec.ResourceVersion}
	if rec.Object == nil {
		o.failed = true
	} else {
		p.counter(gvr).Add(1)
		out, err := p.rt.callEnrich(a.key.Context, gvr, rec.Object)
		if errors.Is(err, ErrDegraded) {
			return
		}
		if err == nil {
			o.value, err = decodeOutput(out)
		}
		if err != nil {
			slox.Debug(a.e.ctx, "plugin enricher failed for an object", "plugin", p.name, "gvr", gvr, "uid", uid, "error", err)
			o.failed = true
		}
	}
	p.set(gvr, uid, o)
	a.e.announce(gvr, realtime.ObjectKey{UID: uid, Namespace: rec.Namespace, Name: rec.Name})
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
