package projection_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// templates is a Descriptor option whose template cells the test sets, as
// plugin.Registry.MergeDescriptor hands them over.
type templates struct {
	mu   sync.Mutex
	cols []resource.Column
	user []resource.Column
}

func (t *templates) set(load string, exprs ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cols = slices.DeleteFunc(t.cols, func(c resource.Column) bool { return sameLoad(c.TemplateOf, load) })
	for _, x := range exprs {
		t.cols = append(t.cols, resource.Column{ID: realtime.CELCellID(x), Expr: x, TemplateOf: load})
	}
}

// sameLoad reports whether two loads are of one plugin.
func sameLoad(a, b string) bool {
	pa, _, _ := strings.Cut(a, "#")
	pb, _, _ := strings.Cut(b, "#")
	return pa == pb
}

func (t *templates) descriptor(string) *resource.Descriptor {
	t.mu.Lock()
	defer t.mu.Unlock()
	return &resource.Descriptor{Columns: append(slices.Clone(resource.FallbackColumns), t.cols...)}
}

func (t *templates) userColumns(string) []resource.Column {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.user)
}

func newTemplated() (*projection.Projector, *templates) {
	tm := &templates{}
	return projection.New(context.Background(), projection.Options{Descriptor: tm.descriptor, UserColumns: tm.userColumns}), tm
}

const gvr = "core.v1.pods"

func pod(uid string, n int64) *unstructured.Unstructured {
	o := realtimetest.Obj(uid, "ns", "web-"+uid, "1", n)
	o.SetLabels(map[string]string{"app": "web"})
	return o
}

// Template cells are cells of the kind from the load on: each its cel: id
// with a sort:cel: alias, self and row bound to the object.
func TestTemplateCellsJoinTheSet(t *testing.T) {
	p, tm := newTemplated()
	exprs := []string{"self.metadata.name", "row.spec.n * 2", "size(self.metadata.labels)", "metadata.namespace", "plugins.p.x", "self", "quantity('1Gi')"}
	tm.set("p#1", exprs...)
	p.Invalidate(gvr)
	cols := p.Columns(gvr)
	for _, x := range exprs {
		id := realtime.CELCellID(x)
		testza.AssertTrue(t, cols.Has(id), id)
		testza.AssertTrue(t, cols.Has(realtime.SortCellID(id)), "sort alias of "+id)
	}
	obj := pod("u", 21)
	obj.Object["plugins"] = map[string]any{"p": map[string]any{"x": "out"}}
	cells := p.Project("c", gvr, cols, obj, nil)
	testza.AssertEqual(t, "web-u", cellOf(cols, cells, "cel:self.metadata.name").Str())
	testza.AssertEqual(t, int64(42), cellOf(cols, cells, "cel:row.spec.n * 2").Int())
	testza.AssertEqual(t, int64(42), cellOf(cols, cells, "sort:cel:row.spec.n * 2").Int())
	testza.AssertEqual(t, int64(1), cellOf(cols, cells, "cel:size(self.metadata.labels)").Int())
	testza.AssertEqual(t, "ns", cellOf(cols, cells, "cel:metadata.namespace").Str())
	testza.AssertEqual(t, "out", cellOf(cols, cells, "cel:plugins.p.x").Str())
	testza.AssertEqual(t, realtime.CellJSON, cellOf(cols, cells, "cel:self").Kind())
	testza.AssertEqual(t, realtime.JSONCell([]byte(`"1Gi"`)), cellOf(cols, cells, "cel:quantity('1Gi')"), "as View.Sums reads it")

	// A metadata object has no plugin output and no whole object: those
	// cells wait for details; metadata-only ones are computed.
	cells = p.Project("c", gvr, cols, realtimetest.MetaObj("u", "ns", "web-u", "1"), &realtime.Partial{Upgrades: true})
	testza.AssertEqual(t, realtime.CellPending, cellOf(cols, cells, "cel:plugins.p.x").Kind())
	testza.AssertEqual(t, realtime.CellPending, cellOf(cols, cells, "cel:size(self.metadata.labels)").Kind())
	testza.AssertEqual(t, "web-u", cellOf(cols, cells, "cel:self.metadata.name").Str(), "a path through self reads its field")
	testza.AssertEqual(t, "ns", cellOf(cols, cells, "cel:metadata.namespace").Str())

	// Unloaded: gone.
	tm.set("p#2")
	p.Invalidate(gvr)
	testza.AssertFalse(t, p.Columns(gvr).Has("cel:self.metadata.name"))
}

// An object without a status reads in a cell as it does in a panel (ui.Evaluate):
// status.?x finds nothing in it, and is not lost with the expression around it.
func TestTemplateCellsBeforeThereIsAStatus(t *testing.T) {
	p, tm := newTemplated()
	exprs := []string{"status.?phase.orValue('Unknown')", "has(status.phase)", "status.phase", "involvedObject.?name.orValue('none')"}
	tm.set("p#1", exprs...)
	p.Invalidate(gvr)
	cols := p.Columns(gvr)
	cells := p.Project("c", gvr, cols, pod("u", 1), nil)
	testza.AssertEqual(t, "Unknown", cellOf(cols, cells, realtime.CELCellID(exprs[0])).Str())
	testza.AssertEqual(t, realtime.BoolCell(false), cellOf(cols, cells, realtime.CELCellID(exprs[1])))
	testza.AssertEqual(t, realtime.CellNull, cellOf(cols, cells, realtime.CELCellID(exprs[2])).Kind())
	testza.AssertEqual(t, realtime.CellNull, cellOf(cols, cells, realtime.CELCellID(exprs[3])).Kind())
}

// self is bound in cel: cells only: a descriptor or user column that reads a
// field called self evaluates as before.
func TestSelfIsBoundOnlyInCELCells(t *testing.T) {
	p, tm := newTemplated()
	tm.user = []resource.Column{{Name: "Self", Expr: "self"}, {Name: "SelfName", Expr: "self.metadata.name"}}
	p.Invalidate(gvr)
	release, err := p.Require(gvr, []string{"cel:self.metadata.name"})
	testza.AssertNoError(t, err)
	defer release()
	cols := p.Columns(gvr)
	cells := p.Project("c", gvr, cols, pod("u", 1), nil)
	testza.AssertEqual(t, realtime.CellNull, cellOf(cols, cells, "Self").Kind())
	testza.AssertEqual(t, realtime.CellNull, cellOf(cols, cells, "SelfName").Kind())
	testza.AssertEqual(t, "web-u", cellOf(cols, cells, "cel:self.metadata.name").Str())
}

// A template cell that fails for an object is an error cell for that object
// only.
func TestTemplateCellErrorIsLocal(t *testing.T) {
	p, tm := newTemplated()
	tm.set("p#1", "100 / spec.n", "spec.n + 1")
	p.Invalidate(gvr)
	cols := p.Columns(gvr)
	zero := p.Project("c", gvr, cols, pod("a", 0), nil)
	five := p.Project("c", gvr, cols, pod("b", 5), nil)
	testza.AssertEqual(t, realtime.CellError, cellOf(cols, zero, "cel:100 / spec.n").Kind())
	testza.AssertEqual(t, int64(1), cellOf(cols, zero, "cel:spec.n + 1").Int())
	testza.AssertEqual(t, "web-a", cellOf(cols, zero, "Name").Str())
	testza.AssertEqual(t, int64(20), cellOf(cols, five, "cel:100 / spec.n").Int())
}

// sort:cel:<expr> is what a View sorting by a cel: column requires: the cell,
// with its alias; free when the cell is a template cell.
func TestRequireSortOfCELCell(t *testing.T) {
	p, tm := newTemplated()
	release, err := p.Require(gvr, []string{"sort:cel:spec.n + 1"})
	testza.AssertNoError(t, err)
	cols := p.Columns(gvr)
	testza.AssertTrue(t, cols.Has("cel:spec.n + 1"))
	testza.AssertTrue(t, cols.Has("sort:cel:spec.n + 1"))
	release()
	testza.AssertFalse(t, p.Columns(gvr).Has("cel:spec.n + 1"))

	tm.set("p#1", "spec.n + 1")
	p.Invalidate(gvr)
	before := p.Columns(gvr)
	release, err = p.Require(gvr, []string{"sort:cel:spec.n + 1"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, before, p.Columns(gvr), "a template cell's sort is no change")
	release()
	testza.AssertEqual(t, before, p.Columns(gvr))

	_, err = p.Require(gvr, []string{"sort:cel:spec.(("})
	testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err))
}

// A set that returns to an earlier content is the earlier set, so Records on
// it need nothing; a changed definition under the same id gets a new
// generation, so no Store carries the old cell over.
func TestSetsComeBackAndGenerationsTrackDefinitions(t *testing.T) {
	p, tm := newTemplated()
	tm.set("p#1", "spec.n + 1")
	p.Invalidate(gvr)
	with := p.Columns(gvr)
	tm.set("p#2")
	p.Invalidate(gvr)
	tm.set("p#3", "spec.n + 1")
	p.Invalidate(gvr)
	testza.AssertEqual(t, with, p.Columns(gvr))

	tm.user = []resource.Column{{Name: "U", Expr: "spec.n"}}
	p.Invalidate(gvr)
	a := p.Columns(gvr)
	tm.user = []resource.Column{{Name: "U", Expr: "spec.n * 2"}}
	p.Invalidate(gvr)
	b := p.Columns(gvr)
	i, _ := b.Index("U")
	_, carried := b.Carry(i, a)
	testza.AssertFalse(t, carried, "a changed definition is not carried over")
	j, _ := b.Index("Name")
	_, carried = b.Carry(j, a)
	testza.AssertTrue(t, carried)

	// A Record on a, computed by the old definition, reads its new cell as
	// pending until a Store reprojects it, and a dropped id as absent.
	rec := &realtime.Record{Columns: a, Cells: p.Project("c", gvr, a, pod("u", 3), nil)}
	c, ok := rec.Cell("U")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, realtime.CellPending, c.Kind())
	own, _ := rec.OwnCell("U")
	testza.AssertEqual(t, int64(3), own.Int())

	// Projecting a subset by generation evaluates the definition asked for.
	sub := realtime.BuildColumnSet(realtime.ColumnSetSpec{IDs: []string{"U"}, Gens: []uint64{genOf(a, "U")}})
	testza.AssertEqual(t, int64(3), p.Project("c", gvr, sub, pod("u", 3), nil)[0].Int())
	sub = realtime.BuildColumnSet(realtime.ColumnSetSpec{IDs: []string{"U"}, Gens: []uint64{genOf(b, "U")}})
	testza.AssertEqual(t, int64(6), p.Project("c", gvr, sub, pod("u", 3), nil)[0].Int())
}

func genOf(cols *realtime.ColumnSet, id string) uint64 {
	i, _ := cols.Index(id)
	g, _ := cols.Gen(i)
	return g
}

// A plugin whose cells cost too much per object is switched off for that
// kind until its next load; so is the costliest plugin while all are over
// the total. Other plugins' cells stay.
func TestGovernorSwitchesOffCostlyTemplateCells(t *testing.T) {
	restore := projection.SetBudgets(200, 1_000_000)
	defer restore()
	p, tm := newTemplated()
	costly := "[0,1,2,3,4,5,6,7,8,9].all(a, [0,1,2,3,4,5,6,7,8,9].all(b, a + b + spec.n >= 0))"
	tm.set("costly#1", costly)
	tm.set("cheap#1", "spec.n + 1")
	p.Invalidate(gvr)
	project := func(n int) {
		for i := range n {
			cols := p.Columns(gvr)
			p.Project("c", gvr, cols, pod(fmt.Sprint(i), int64(i)), nil)
		}
	}
	project(2048)
	realtimetest.Eventually(t, "costly switched off", func() bool { return !p.Columns(gvr).Has(realtime.CELCellID(costly)) })
	testza.AssertTrue(t, p.SwitchedOff(gvr, "costly"))
	testza.AssertTrue(t, p.Columns(gvr).Has("cel:spec.n + 1"), "the cheap plugin keeps its cells")

	// A new load starts over.
	tm.set("costly#2", costly)
	p.Invalidate(gvr)
	testza.AssertTrue(t, p.Columns(gvr).Has(realtime.CELCellID(costly)))
	testza.AssertFalse(t, p.SwitchedOff(gvr, "costly"))

	// Over the total, each plugin under its own budget: the costliest goes.
	restore2 := projection.SetBudgets(1_000_000, 50)
	defer restore2()
	project(2048)
	realtimetest.Eventually(t, "costliest switched off", func() bool { return !p.Columns(gvr).Has(realtime.CELCellID(costly)) })
	testza.AssertTrue(t, p.Columns(gvr).Has("cel:spec.n + 1"))
}

// A plugin that spends the budget of a whole window on a few objects is
// switched off then: what its calls handle counts, not only their steps.
func TestGovernorDoesNotWaitForAFullWindow(t *testing.T) {
	p, tm := newTemplated()
	costly := "metadata.annotations.big.lowerAscii().size() + spec.n"
	tm.set("costly#1", costly)
	tm.set("cheap#1", "spec.n + 1")
	p.Invalidate(gvr)
	objects := 0
	for ; objects < 256 && !p.SwitchedOff(gvr, "costly"); objects++ {
		o := pod(fmt.Sprint(objects), 1)
		o.SetAnnotations(map[string]string{"big": strings.Repeat("a", 60_000)})
		cols := p.Columns(gvr)
		cells := p.Project("c", gvr, cols, o, nil)
		if cols.Has(realtime.CELCellID(costly)) {
			testza.AssertEqual(t, int64(60_001), cellOf(cols, cells, "cel:"+costly).Int())
		}
	}
	realtimetest.Eventually(t, "costly switched off", func() bool { return !p.Columns(gvr).Has(realtime.CELCellID(costly)) })
	testza.AssertTrue(t, p.Columns(gvr).Has("cel:spec.n + 1"))
	testza.AssertTrue(t, objects < 256, objects)
}

// Whoever hears of the columns may fail at them: the others go on, and the plugin's
// cells are off all the same.
func TestAPanicAtSwitchingOff(t *testing.T) {
	count := caught.Expect(t)
	defer projection.SetBudgets(200, 1_000_000)()
	p, tm := newTemplated()
	costly := "[0,1,2,3,4,5,6,7,8,9].all(a, [0,1,2,3,4,5,6,7,8,9].all(b, a + b + spec.n >= 0))"
	tm.set("costly#1", costly)
	p.Invalidate(gvr)
	defer p.OnColumnsChanged(func(string) { panic("on purpose") })()
	for i := range 2048 {
		p.Project("c", gvr, p.Columns(gvr), pod(fmt.Sprint(i), int64(i)), nil)
	}
	realtimetest.Eventually(t, "the panic", func() bool { return count() == 1 })
	testza.AssertTrue(t, p.SwitchedOff(gvr, "costly"))
	testza.AssertFalse(t, p.Columns(gvr).Has(realtime.CELCellID(costly)))
}
