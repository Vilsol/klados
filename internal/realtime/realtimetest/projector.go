package realtimetest

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// EnricherField is what the fake Projector's enricher writes into every
// object it projects. A Store must not let it into Record.Object.
const EnricherField = "kladosInjected"

// Projector is a scriptable realtime.Projector that follows the Projector
// contract (RunProjectorConformance checks it). A column id is a dot path
// into the object ("metadata.name", "spec.n"); every column also answers
// "sort:<id>" as an alias. Ids offered with Offer are computed on demand
// once required; "cel:<expr>" evaluates a function registered with
// DefineCEL, and an unregistered expression does not compile; any other id
// is unknown and Require leaves it out. The cell "gen" holds the
// Projector's generation (Reproject bumps it), so tests can see a
// reprojection; the cell "context" holds the context name Project was
// called with.
//
// For a metadata object (Project with a Partial) it follows the rules on
// realtime.Projector.Project: an id's identifier is a path's first segment
// ("gen" and "context" read nothing), a cel: expression reads what
// DefineCELReading declared, else every identifier that starts a path in
// it; "plugins" is never available.
type Projector struct {
	mu      sync.Mutex
	base    map[string][]string
	sets    map[string]*realtime.ColumnSet
	need    map[string]map[string]int
	cel     map[string]func(*unstructured.Unstructured) realtime.Cell
	reads   map[string][]string
	offered map[string]map[string]bool
	gates   map[string]chan struct{}
	version uint64
	gen     atomic.Int64
	calls   atomic.Int64

	columns   fanout[string]
	reproject fanout[reprojectEvent]
}

type reprojectEvent struct {
	context, gvr string
	keys         []realtime.ObjectKey
}

func NewProjector() *Projector {
	return &Projector{
		base:    map[string][]string{},
		sets:    map[string]*realtime.ColumnSet{},
		need:    map[string]map[string]int{},
		cel:     map[string]func(*unstructured.Unstructured) realtime.Cell{},
		reads:   map[string][]string{},
		offered: map[string]map[string]bool{},
		gates:   map[string]chan struct{}{},
	}
}

var _ realtime.Projector = (*Projector)(nil)

// DefaultColumns is the column set of a GVR nobody configured.
var DefaultColumns = []string{"metadata.name", "spec.n", "gen"}

// SetColumns replaces gvr's descriptor columns and announces the change.
func (p *Projector) SetColumns(gvr string, ids []string) {
	p.mu.Lock()
	p.base[gvr] = slices.Clone(ids)
	p.rebuild(gvr)
	p.mu.Unlock()
	p.columns.Publish(gvr)
}

// Offer makes ids computable on demand for gvr (like a descriptor's
// overview fields): Require adds them, nothing else does.
func (p *Projector) Offer(gvr string, ids ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offered[gvr] == nil {
		p.offered[gvr] = map[string]bool{}
	}
	for _, id := range ids {
		p.offered[gvr][id] = true
	}
}

// DefineCEL makes expr compile, evaluating to fn's result.
func (p *Projector) DefineCEL(expr string, fn func(*unstructured.Unstructured) realtime.Cell) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cel[expr] = fn
}

// DefineCELReading is DefineCEL for an expression whose free identifiers are
// reads (a macro binding a name the default scan would take for one).
func (p *Projector) DefineCELReading(expr string, reads []string, fn func(*unstructured.Unstructured) realtime.Cell) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cel[expr] = fn
	p.reads[expr] = slices.Clone(reads)
}

var leadingIdent = regexp.MustCompile(`(?:^|[^.\w])([A-Za-z_]\w*)\b(\s*\()?`)

// identifiers is what id reads from an object.
func (p *Projector) identifiers(id string) []string {
	switch id {
	case "gen", "context":
		return nil
	}
	if expr, ok := strings.CutPrefix(id, "cel:"); ok {
		p.mu.Lock()
		reads, declared := p.reads[expr]
		p.mu.Unlock()
		if declared {
			return reads
		}
		var out []string
		for _, m := range leadingIdent.FindAllStringSubmatch(expr, -1) {
			if m[2] == "" && !slices.Contains([]string{"true", "false", "null", "in"}, m[1]) {
				out = append(out, m[1])
			}
		}
		return out
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(id, "sort:"), ".")
	return []string{first}
}

// partialCell applies rules 1 and 3 of Project to a metadata object; ok is
// false when the id is computable (rule 2).
func (p *Projector) partialCell(id string, partial *realtime.Partial) (realtime.Cell, bool) {
	if c, ok := partial.Cells[strings.TrimPrefix(id, "sort:")]; ok {
		return c, true
	}
	computable := true
	for _, ident := range p.identifiers(id) {
		switch {
		case ident == "plugins":
			computable = false
		case ident == "metadata" || ident == "apiVersion" || ident == "kind" || slices.Contains(partial.Fields, ident):
		default:
			computable = false
		}
	}
	if computable {
		return realtime.Cell{}, false
	}
	if partial.Upgrades {
		return realtime.StateCell(realtime.CellPending), true
	}
	return realtime.StateCell(realtime.CellUnavailable), true
}

// Gate makes Project block for objects with uid until the returned function
// is called.
func (p *Projector) Gate(uid string) (open func()) {
	ch := make(chan struct{})
	p.mu.Lock()
	p.gates[uid] = ch
	p.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.gates, uid)
			p.mu.Unlock()
			close(ch)
		})
	}
}

// Reproject bumps the generation and announces that keys (nil for all) of
// gvr in contextName (every context when empty) are out of date.
func (p *Projector) Reproject(contextName, gvr string, keys []realtime.ObjectKey) {
	p.gen.Add(1)
	p.reproject.Publish(reprojectEvent{context: contextName, gvr: gvr, keys: keys})
}

func (p *Projector) Generation() int64 { return p.gen.Load() }

// ProjectCalls counts Project calls.
func (p *Projector) ProjectCalls() int64 { return p.calls.Load() }

// Required reports how many live Require calls hold id for gvr.
func (p *Projector) Required(gvr, id string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.need[gvr][id]
}

func (p *Projector) declared(gvr string) []string {
	if ids, ok := p.base[gvr]; ok {
		return ids
	}
	return DefaultColumns
}

// addable reports whether a required id joins the set: offered ids and
// defined cel: ids. Columns and their sort: aliases are always there;
// anything else is unknown.
func (p *Projector) addable(gvr, id string) bool {
	if expr, ok := strings.CutPrefix(id, "cel:"); ok {
		return p.cel[expr] != nil
	}
	return p.offered[gvr][id] && !slices.Contains(p.declared(gvr), id)
}

func (p *Projector) wanted(gvr string) []string {
	ids := slices.Clone(p.declared(gvr))
	for _, id := range slices.Sorted(maps.Keys(p.need[gvr])) {
		if p.addable(gvr, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (p *Projector) rebuild(gvr string) {
	ids := p.wanted(gvr)
	aliases := map[string]string{}
	for _, id := range p.declared(gvr) {
		aliases[realtime.SortCellID(id)] = id
	}
	p.version++
	p.sets[gvr] = realtime.NewAliasedColumnSet(p.version, ids, aliases)
}

// changes rebuilds gvr's set if the wanted ids differ from the current set.
func (p *Projector) changes(gvr string) bool {
	if cur := p.sets[gvr]; cur != nil && slices.Equal(cur.IDs, p.wanted(gvr)) {
		return false
	}
	p.rebuild(gvr)
	return true
}

func (p *Projector) Columns(gvr string) *realtime.ColumnSet {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sets[gvr] == nil {
		p.rebuild(gvr)
	}
	return p.sets[gvr]
}

func (p *Projector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	p.calls.Add(1)
	p.mu.Lock()
	gate := p.gates[string(obj.GetUID())]
	p.mu.Unlock()
	if gate != nil {
		<-gate
	}
	_ = unstructured.SetNestedField(obj.Object, "yes", "status", EnricherField)
	cells := make([]realtime.Cell, len(cols.IDs))
	for i, id := range cols.IDs {
		if partial != nil {
			if c, ok := p.partialCell(id, partial); ok {
				cells[i] = c
				continue
			}
		}
		cells[i] = p.eval(contextName, id, obj)
	}
	return cells
}

func (p *Projector) eval(contextName, id string, obj *unstructured.Unstructured) realtime.Cell {
	switch id {
	case "gen":
		return realtime.IntCell(p.gen.Load())
	case "context":
		return realtime.StringCell(contextName)
	}
	if expr, ok := strings.CutPrefix(id, "cel:"); ok {
		p.mu.Lock()
		fn := p.cel[expr]
		p.mu.Unlock()
		if fn == nil {
			return realtime.StateCell(realtime.CellUnavailable)
		}
		return fn(obj)
	}
	id = strings.TrimPrefix(id, "sort:")
	v, found, err := unstructured.NestedFieldNoCopy(obj.Object, strings.Split(id, ".")...)
	if err != nil || !found {
		return realtime.Cell{}
	}
	switch v := v.(type) {
	case string:
		return realtime.StringCell(v)
	case int64:
		return realtime.IntCell(v)
	case float64:
		return realtime.DoubleCell(v)
	case bool:
		return realtime.BoolCell(v)
	default:
		return realtime.JSONCell(fmt.Appendf(nil, "%v", v))
	}
}

func (p *Projector) Require(gvr string, ids []string) (func(), error) {
	p.mu.Lock()
	for _, id := range ids {
		if expr, ok := strings.CutPrefix(id, "cel:"); ok && p.cel[expr] == nil {
			p.mu.Unlock()
			return nil, realtime.Errorf(realtime.CodeInvalidArgument, "undefined expression %q", expr)
		}
	}
	if p.need[gvr] == nil {
		p.need[gvr] = map[string]int{}
	}
	if p.sets[gvr] == nil {
		p.rebuild(gvr)
	}
	for _, id := range ids {
		p.need[gvr][id]++
	}
	changed := p.changes(gvr)
	p.mu.Unlock()
	if changed {
		p.columns.Publish(gvr)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			for _, id := range ids {
				p.need[gvr][id]--
				if p.need[gvr][id] == 0 {
					delete(p.need[gvr], id)
				}
			}
			changed := p.changes(gvr)
			p.mu.Unlock()
			if changed {
				p.columns.Publish(gvr)
			}
		})
	}, nil
}

func (p *Projector) OnColumnsChanged(fn func(gvr string)) func() {
	return p.columns.Subscribe(fn)
}

func (p *Projector) OnReproject(fn func(contextName, gvr string, keys []realtime.ObjectKey)) func() {
	return p.reproject.Subscribe(func(e reprojectEvent) { fn(e.context, e.gvr, e.keys) })
}
