// Package projection implements realtime.Projector: Go enrichers, then the
// columns of a kind evaluated with cel-go (docs/REALTIME_REDESIGN.md, section
// 6).
package projection

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Options says where a Projector's columns come from. The functions are
// called with the Projector's lock held and must not call back into it.
type Options struct {
	// Descriptor returns the descriptor of gvr whose columns, overview fields
	// and actions the cells come from: the built-in one with plugin
	// contributions merged in (plugin columns replace the built-in ones, as
	// the frontend merges them), or nil for a kind without a descriptor,
	// which gets resource.FallbackColumns.
	Descriptor func(gvr string) *resource.Descriptor
	// UserColumns returns the user-defined columns of gvr from server-side
	// configuration.
	UserColumns func(gvr string) []resource.Column
	// Enrichers run before the expressions. Plugin enrichers
	// (resource.NamedEnricher) are skipped: untrusted code never runs on
	// the ingest path (section 6.5).
	Enrichers *resource.EnricherRegistry
	// CostLimit bounds every expression; 0 means DefaultCostLimit.
	CostLimit uint64
}

// Projector is the realtime.Projector of the app. Project is lock-free and
// safe from any number of ingest workers; set changes serialise on mu and
// publish their callbacks after the new set is in place.
type Projector struct {
	ctx  context.Context
	opts Options
	comp *compiler
	logs logOnce

	// entries is gvr -> *gvrEntry; entries are created under mu and never
	// removed.
	entries sync.Map

	mu      sync.Mutex
	version uint64
	nextGen uint64
	// Template cells (resource.Column.TemplateOf), guarded by mu: the last
	// load seen per plugin, and the plugins whose cells the governor
	// switched off per GVR until their next load.
	loads map[string]string
	off   map[string]map[string]bool

	columns   fanout[string]
	reproject fanout[reprojectEvent]
}

type reprojectEvent struct {
	context, gvr string
	keys         []realtime.ObjectKey
}

type gvrEntry struct {
	cur    atomic.Pointer[state]
	latest realtime.LatestColumns
	// Guarded by Projector.mu: on-demand ids by reference count, and the
	// compiled cel: expressions they hold.
	need map[string]int
	cel  map[string]*evaluator
	// The sets this GVR had before, newest first: a set that returns to one
	// of them (a plugin reloaded, a filter closed and opened again) is that
	// set again, so Records still on it need nothing.
	recent []*state
	// Definition generations by signature (realtime.ColumnSetSpec.Gens),
	// and the evaluator of each generation, for sets other than the current
	// one: an incremental backfill asks for ids by the generation of the set
	// it targets. A generation is issued again only while its evaluator is
	// kept, so a cell labelled with it always holds its definition's value.
	gens  map[string]uint64
	byGen atomic.Pointer[map[uint64]*evaluator]
	gov   governor
}

const (
	// recentSets bounds gvrEntry.recent.
	recentSets = 4
	// keptGens bounds the evaluators kept by generation per GVR; past it the
	// oldest not in use are retired.
	keptGens = 256
)

// state is one column set of a GVR with its evaluators. Immutable.
type state struct {
	set   *realtime.ColumnSet
	evals []*evaluator
	byID  map[string]*evaluator
	defs  []def
	// Template cells by evaluator index: the index of its plugin in costs,
	// or -1. Nil when the set has none.
	owner []int
	costs []*ownerCost
	// The same, by id, for sets the Store builds over some of the ids.
	ownerOf map[string]int
}

type def struct {
	id, expr string
	kind     evalKind
	// aliasOf names the cell a sort: id reads when the column has no sortExpr.
	aliasOf string
	ev      *evaluator
	// The cell belongs to a plugin's column.
	plugin bool
	// The column's expression comes from a printer column's JSONPath
	// (resource.Column.FromJSONPath).
	jsonPath bool
	// The plugin whose template the cel: cell comes from.
	owner string
}

// signature identifies a definition for its generation: what decides the
// cell's value. The owner does not.
func (d def) signature() string {
	return fmt.Sprintf("%s\x00%s\x00%d\x00%t\x00%t", d.id, d.expr, d.kind, d.plugin, d.jsonPath)
}

// renderPlugin is plugin.RenderPlugin, the render type of plugin columns.
const renderPlugin resource.RenderType = "plugin"

var (
	_ realtime.Projector      = (*Projector)(nil)
	_ realtime.StatsProjector = (*Projector)(nil)
)

func New(ctx context.Context, opts Options) *Projector {
	p := &Projector{ctx: ctx, opts: opts, comp: newCompiler(opts.CostLimit), loads: map[string]string{}, off: map[string]map[string]bool{}}
	p.logs.ctx = ctx
	return p
}

func (p *Projector) entry(gvr string) *gvrEntry {
	if e, ok := p.entries.Load(gvr); ok {
		return e.(*gvrEntry)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entryLocked(gvr)
}

func (p *Projector) entryLocked(gvr string) *gvrEntry {
	if e, ok := p.entries.Load(gvr); ok {
		return e.(*gvrEntry)
	}
	e := &gvrEntry{need: map[string]int{}, cel: map[string]*evaluator{}, gens: map[string]uint64{}}
	p.rebuildLocked(gvr, e)
	p.entries.Store(gvr, e)
	return e
}

func (p *Projector) Columns(gvr string) *realtime.ColumnSet {
	return p.entry(gvr).cur.Load().set
}

// Require follows the rules on realtime.Projector.Require. cel: ids are
// compiled before anything changes, so a refused call adds nothing.
func (p *Projector) Require(gvr string, ids []string) (func(), error) {
	ids = slices.Clone(ids)
	compiled := map[string]*evaluator{}
	for i, id := range ids {
		// sort:cel:X is the alias every cel: cell has: requiring it requires
		// the cell.
		if rest, ok := strings.CutPrefix(id, "sort:"); ok && strings.HasPrefix(rest, "cel:") {
			id, ids[i] = rest, rest
		}
		expr, ok := strings.CutPrefix(id, "cel:")
		if !ok {
			continue
		}
		ev, err := p.comp.compile(gvr, id, expr, kindValue)
		if err != nil {
			return nil, realtime.Errorf(realtime.CodeInvalidArgument, "CEL filter %q: %v", expr, err)
		}
		compiled[expr] = ev
	}

	p.mu.Lock()
	e := p.entryLocked(gvr)
	for _, id := range ids {
		e.need[id]++
	}
	for expr, ev := range compiled {
		if e.cel[expr] == nil {
			e.cel[expr] = ev
		}
	}
	changed, reproject := p.rebuildLocked(gvr, e)
	p.mu.Unlock()
	p.announce(gvr, changed, reproject)

	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			for _, id := range ids {
				e.need[id]--
				if e.need[id] > 0 {
					continue
				}
				delete(e.need, id)
				if expr, ok := strings.CutPrefix(id, "cel:"); ok {
					delete(e.cel, expr)
				}
			}
			changed, reproject := p.rebuildLocked(gvr, e)
			p.mu.Unlock()
			p.announce(gvr, changed, reproject)
		})
	}, nil
}

// Invalidate re-reads the column sources of gvrs (every GVR asked about so
// far when none are given): call it after descriptors, plugins or user
// columns change. GVRs whose set changed are announced through
// OnColumnsChanged; when only expressions changed under the same ids, also
// through OnReproject, because no Record lacks an id then.
func (p *Projector) Invalidate(gvrs ...string) {
	p.mu.Lock()
	if len(gvrs) == 0 {
		p.entries.Range(func(k, _ any) bool {
			gvrs = append(gvrs, k.(string))
			return true
		})
	}
	type result struct {
		gvr                 string
		changed, reproject bool
	}
	var results []result
	for _, gvr := range gvrs {
		e, ok := p.entries.Load(gvr)
		if !ok {
			continue
		}
		changed, reproject := p.rebuildLocked(gvr, e.(*gvrEntry))
		results = append(results, result{gvr, changed, reproject})
	}
	p.mu.Unlock()
	for _, r := range results {
		p.announce(r.gvr, r.changed, r.reproject)
	}
}

// Reproject announces that cells of keys (every object when nil) of gvr in
// contextName (every context when empty) are out of date for a reason
// outside the objects, such as node drain state.
func (p *Projector) Reproject(contextName, gvr string, keys []realtime.ObjectKey) {
	p.reproject.Publish(reprojectEvent{context: contextName, gvr: gvr, keys: slices.Clone(keys)})
}

func (p *Projector) announce(gvr string, changed, reproject bool) {
	if changed {
		p.columns.Publish(gvr)
	}
	if reproject {
		p.reproject.Publish(reprojectEvent{gvr: gvr})
	}
}

func (p *Projector) OnColumnsChanged(fn func(gvr string)) func() {
	return p.columns.Subscribe(fn)
}

func (p *Projector) OnReproject(fn func(contextName, gvr string, keys []realtime.ObjectKey)) func() {
	return p.reproject.Subscribe(func(e reprojectEvent) { fn(e.context, e.gvr, e.keys) })
}

// rebuildLocked recomputes gvr's set and stores it if it differs. changed
// reports a new set; reproject reports that it has the same ids as the old
// one but different expressions.
func (p *Projector) rebuildLocked(gvr string, e *gvrEntry) (changed, reproject bool) {
	prev := e.cur.Load()
	defs := p.definitions(gvr, e)
	if prev != nil && sameDefs(prev.defs, defs) {
		return false, false
	}
	next := p.reused(e, defs)
	if next == nil {
		next = p.build(gvr, e, prev, defs)
	}
	if prev != nil {
		e.recent = slices.DeleteFunc(e.recent, func(s *state) bool { return s == next || s == prev })
		e.recent = slices.Insert(e.recent, 0, prev)
		e.recent = e.recent[:min(len(e.recent), recentSets)]
	}
	p.keepGens(e, next)
	e.cur.Store(next)
	e.latest.Store(next.set)
	if prev == nil {
		return false, false
	}
	return true, slices.Equal(prev.set.IDs, next.set.IDs) && maps.Equal(aliasMap(prev.defs), aliasMap(defs))
}

// keepGens records the evaluators of next's generations and retires the
// oldest ones no kept set uses once there are more than keptGens. mu held.
func (p *Projector) keepGens(e *gvrEntry, next *state) {
	old := map[uint64]*evaluator{}
	if m := e.byGen.Load(); m != nil {
		old = *m
	}
	m := maps.Clone(old)
	for i, ev := range next.evals {
		if g, ok := next.set.Gen(i); ok {
			m[g] = ev
		}
	}
	if len(m) > keptGens {
		used := map[uint64]bool{}
		for _, s := range append([]*state{next}, e.recent...) {
			for i := range s.set.IDs {
				if g, ok := s.set.Gen(i); ok {
					used[g] = true
				}
			}
		}
		for _, g := range slices.Sorted(maps.Keys(m)) {
			if len(m) <= keptGens {
				break
			}
			if !used[g] {
				delete(m, g)
			}
		}
		for sig, g := range e.gens {
			if _, ok := m[g]; !ok {
				delete(e.gens, sig)
			}
		}
	}
	e.byGen.Store(&m)
}

// evaluatorAt returns the evaluator of cols' cell i for a set that is not
// st's: by the cell's generation when cols has them, else by id in st. Nil
// when the Projector no longer has it.
func evaluatorAt(e *gvrEntry, st *state, cols *realtime.ColumnSet, i int) *evaluator {
	if g, ok := cols.Gen(i); ok {
		if m := e.byGen.Load(); m != nil {
			return (*m)[g]
		}
		return nil
	}
	return st.byID[cols.IDs[i]]
}

// reused returns the earlier state with exactly defs, or nil.
func (p *Projector) reused(e *gvrEntry, defs []def) *state {
	for _, s := range e.recent {
		if sameDefs(s.defs, defs) {
			return s
		}
	}
	return nil
}

func (p *Projector) build(gvr string, e *gvrEntry, prev *state, defs []def) *state {
	var reuse map[string]*evaluator
	if prev != nil {
		reuse = prev.byID
	}
	var ids []string
	var gens []uint64
	aliases := map[string]string{}
	byID := map[string]*evaluator{}
	var evals []*evaluator
	var owner []int
	var costs []*ownerCost
	ownerOf := map[string]int{}
	for i := range defs {
		d := &defs[i]
		if d.aliasOf != "" {
			aliases[d.id] = d.aliasOf
			continue
		}
		ev := d.ev
		if ev == nil {
			if old := reuse[d.id]; old != nil && old.expr == d.expr && old.kind == d.kind && old.pluginColumn == d.plugin && old.jsonPath == d.jsonPath {
				ev = old
			} else {
				ev = p.compileDef(gvr, *d)
			}
		}
		sig := d.signature()
		gen, ok := e.gens[sig]
		if !ok {
			p.nextGen++
			gen = p.nextGen
			e.gens[sig] = gen
		}
		o := -1
		if d.owner != "" {
			o = slices.IndexFunc(costs, func(c *ownerCost) bool { return c.plugin == d.owner })
			if o < 0 {
				o = len(costs)
				costs = append(costs, e.gov.cost(d.owner))
			}
			ownerOf[d.id] = o
		}
		ids = append(ids, d.id)
		gens = append(gens, gen)
		evals = append(evals, ev)
		owner = append(owner, o)
		byID[d.id] = ev
	}
	p.version++
	next := &state{
		set:   realtime.BuildColumnSet(realtime.ColumnSetSpec{Version: p.version, IDs: ids, Aliases: aliases, Gens: gens, Latest: &e.latest}),
		evals: evals, byID: byID, defs: defs,
	}
	if len(costs) > 0 {
		next.owner, next.costs, next.ownerOf = owner, costs, ownerOf
	}
	return next
}

func aliasMap(defs []def) map[string]string {
	out := map[string]string{}
	for _, d := range defs {
		if d.aliasOf != "" {
			out[d.id] = d.aliasOf
		}
	}
	return out
}

func sameDefs(a, b []def) bool {
	return slices.EqualFunc(a, b, func(x, y def) bool {
		return x.id == y.id && x.expr == y.expr && x.kind == y.kind && x.aliasOf == y.aliasOf && x.plugin == y.plugin && x.jsonPath == y.jsonPath && x.owner == y.owner
	})
}

func (p *Projector) compileDef(gvr string, d def) *evaluator {
	ev, err := p.comp.compile(gvr, d.id, d.expr, d.kind)
	if err != nil {
		slox.Warn(p.ctx, "column expression does not compile", "gvr", gvr, "id", d.id, "expr", d.expr, "error", err)
		ev = broken(gvr, d.id, d.expr)
	}
	ev.pluginColumn = d.plugin
	ev.jsonPath = d.jsonPath
	return ev
}

// definitions lists every cell of gvr's set, in set order: descriptor (or
// fallback) columns, the controller column, user columns, each with its
// inputs and sort cell, then the on-demand ids currently required.
func (p *Projector) definitions(gvr string, e *gvrEntry) []def {
	var desc *resource.Descriptor
	if p.opts.Descriptor != nil {
		desc = p.opts.Descriptor(gvr)
	}
	cols := resource.FallbackColumns
	if desc != nil {
		cols = desc.Columns
	}
	cols = append(slices.Clip(cols), resource.ControlledByColumn)
	if p.opts.UserColumns != nil {
		cols = append(cols, p.opts.UserColumns(gvr)...)
	}

	var defs []def
	seen := map[string]bool{}
	add := func(d def) bool {
		if d.id == "" || seen[d.id] {
			return false
		}
		seen[d.id] = true
		defs = append(defs, d)
		return true
	}
	var templ []def
	for _, c := range cols {
		id := c.ColumnID()
		if c.TemplateOf != "" {
			if d, ok := p.templateCell(gvr, c); ok {
				templ = append(templ, d)
			}
			continue
		}
		plugin := c.RenderType == renderPlugin
		if realtime.IsDerivedCellID(id) || !add(def{id: id, expr: c.Expr, kind: kindFor(c.RenderType), plugin: plugin, jsonPath: c.FromJSONPath}) {
			p.logs.once(fmt.Sprintf("dup|%s|%s", gvr, id), "column skipped: duplicate or reserved id", "gvr", gvr, "id", id)
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(c.Inputs)) {
			add(def{id: id + ":" + name, expr: c.Inputs[name], plugin: plugin})
		}
		common := resource.CommonInputs[id]
		for _, name := range slices.Sorted(maps.Keys(common)) {
			add(def{id: id + ":" + name, expr: common[name], plugin: plugin})
		}
		if c.SortExpr != "" {
			add(def{id: realtime.SortCellID(id), expr: c.SortExpr, kind: kindFor(c.RenderType), plugin: plugin})
		} else {
			add(def{id: realtime.SortCellID(id), aliasOf: id})
		}
	}
	for _, d := range templ {
		add(d)
	}
	for _, id := range slices.Sorted(maps.Keys(e.need)) {
		if seen[id] {
			continue
		}
		if d, ok := onDemand(desc, e, id); ok {
			add(d)
		}
	}
	// Every cel: cell sorts by itself.
	for _, d := range slices.Clone(defs) {
		if strings.HasPrefix(d.id, "cel:") && d.aliasOf == "" {
			add(def{id: realtime.SortCellID(d.id), aliasOf: d.id})
		}
	}
	return defs
}

// templateCell is the definition of a plugin template's cell, unless the
// column is malformed or the governor switched the plugin's cells off for
// gvr until its next load. mu held.
func (p *Projector) templateCell(gvr string, c resource.Column) (def, bool) {
	plugin, _, _ := strings.Cut(c.TemplateOf, "#")
	if last, ok := p.loads[plugin]; !ok || last != c.TemplateOf {
		// A new load of the plugin starts with a clean slate.
		p.loads[plugin] = c.TemplateOf
		for _, off := range p.off {
			delete(off, plugin)
		}
	}
	if c.ID != realtime.CELCellID(c.Expr) || strings.TrimSpace(c.Expr) == "" {
		p.logs.once("templ|"+gvr+"|"+c.ID, "template cell skipped: its id is not cel:<expr>", "gvr", gvr, "id", c.ID, "plugin", plugin)
		return def{}, false
	}
	if p.off[gvr][plugin] {
		return def{}, false
	}
	return def{id: c.ID, expr: c.Expr, owner: plugin}, true
}

// onDemand resolves an id a descriptor offers without listing it as a
// column: a cel: expression, an overview field or an action's disabledWhen.
func onDemand(desc *resource.Descriptor, e *gvrEntry, id string) (def, bool) {
	if expr, ok := strings.CutPrefix(id, "cel:"); ok {
		ev := e.cel[expr]
		return def{id: id, expr: expr, ev: ev}, ev != nil
	}
	if desc == nil {
		return def{}, false
	}
	if label, ok := strings.CutPrefix(id, "overview:"); ok {
		for _, f := range desc.OverviewFields {
			if f.Label == label {
				return def{id: id, expr: f.Expr, kind: kindFor(f.RenderType)}, true
			}
		}
	}
	if name, ok := strings.CutPrefix(id, "action:"); ok {
		for _, a := range desc.Actions {
			if a.Name == name {
				return def{id: id, expr: a.DisabledWhen, kind: kindAction}, true
			}
		}
	}
	return def{}, false
}

// Project runs the enrichers of gvr on obj (which the caller owns) and
// evaluates every id of cols. contextName reaches enrichers that read state
// outside the object (node drain state). For a metadata object (partial not
// nil) ids follow the rules on realtime.Projector.Project.
func (p *Projector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	return p.project(contextName, gvr, cols, obj, partial, nil)
}

// ProjectWithStats is Project, adding its times and missing values to st
// instead of logging them (realtime.StatsProjector).
func (p *Projector) ProjectWithStats(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial, st *realtime.ProjectStats) []realtime.Cell {
	return p.project(contextName, gvr, cols, obj, partial, st)
}

func (p *Projector) project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial, stats *realtime.ProjectStats) (cells []realtime.Cell) {
	cells = make([]realtime.Cell, len(cols.IDs))
	defer func() {
		if r := recover(); r != nil {
			p.logs.once("panic|"+gvr, "projection panicked", "gvr", gvr, "panic", fmt.Sprint(r))
			for i := range cells {
				cells[i] = realtime.StateCell(realtime.CellError)
			}
		}
	}()
	var t time.Time
	if stats != nil {
		t = time.Now()
	}
	p.enrich(contextName, gvr, obj)
	if stats != nil {
		now := time.Now()
		stats.Enrich += now.Sub(t)
		t = now
	}
	l := evalLog{once: &p.logs, stats: stats, obj: obj}
	e := p.entry(gvr)
	st := e.cur.Load()
	switch {
	case partial != nil:
		for i, id := range cols.IDs {
			ev := st.byID[id]
			if st.set != cols {
				ev = evaluatorAt(e, st, cols, i)
			}
			cells[i] = partialCell(id, ev, obj.Object, partial, &l)
		}
	case st.owner != nil:
		p.projectTemplates(gvr, e, st, cols, obj.Object, cells, &l)
	case st.set == cols:
		for i, ev := range st.evals {
			cells[i] = ev.eval(obj.Object, &l)
		}
	default:
		for i := range cols.IDs {
			if ev := evaluatorAt(e, st, cols, i); ev != nil {
				cells[i] = ev.eval(obj.Object, &l)
			} else {
				cells[i] = realtime.StateCell(realtime.CellUnavailable)
			}
		}
	}
	if stats != nil {
		stats.Cells += time.Since(t)
	}
	return cells
}

// partialCell is id's cell on a metadata object; ev is nil when the
// Projector no longer knows id.
func partialCell(id string, ev *evaluator, obj map[string]any, partial *realtime.Partial, l *evalLog) realtime.Cell {
	if len(partial.Cells) > 0 {
		if c, ok := partial.Cells[id]; ok {
			return c
		}
		if col, ok := strings.CutPrefix(id, "sort:"); ok {
			if c, ok := partial.Cells[col]; ok {
				return c
			}
		}
	}
	switch {
	case ev == nil:
		return realtime.StateCell(realtime.CellUnavailable)
	case ev.computable(partial.Fields):
		return ev.eval(obj, l)
	case partial.Upgrades:
		return realtime.StateCell(realtime.CellPending)
	default:
		return realtime.StateCell(realtime.CellUnavailable)
	}
}

func (p *Projector) enrich(contextName, gvr string, obj *unstructured.Unstructured) {
	if p.opts.Enrichers == nil {
		return
	}
	enrichers := p.opts.Enrichers.GetAll(gvr)
	for _, en := range enrichers {
		if _, plugin := en.(resource.NamedEnricher); plugin {
			continue
		}
		p.guard(gvr, en, func() error { return en.Enrich(contextName, obj) })
	}
	for _, en := range enrichers {
		if pe, ok := en.(resource.ProjectionEnricher); ok {
			if _, plugin := en.(resource.NamedEnricher); !plugin {
				p.guard(gvr, en, func() error { return pe.EnrichProjection(contextName, obj) })
			}
		}
	}
}

// guard runs one enricher; arbitrary cluster data must not take a worker
// down with it.
func (p *Projector) guard(gvr string, en resource.Enricher, fn func() error) {
	defer func() {
		if r := recover(); r != nil {
			p.logs.once(fmt.Sprintf("enricher-panic|%s|%T", gvr, en), "enricher panicked", "gvr", gvr, "enricher", fmt.Sprintf("%T", en), "panic", fmt.Sprint(r))
		}
	}()
	if err := fn(); err != nil {
		p.logs.once(fmt.Sprintf("enricher|%s|%T", gvr, en), "enricher failed", "gvr", gvr, "enricher", fmt.Sprintf("%T", en), "error", err)
	}
}
