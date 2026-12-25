package projection_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

type pluginEnricher struct{ called *atomic.Bool }

func (e pluginEnricher) Enrich(string, *unstructured.Unstructured) error {
	e.called.Store(true)
	return nil
}
func (pluginEnricher) GetPluginName() string { return "evil" }

type panicky struct{}

func (panicky) Enrich(string, *unstructured.Unstructured) error { panic("boom") }

type marker struct{}

func (marker) Enrich(_ string, o *unstructured.Unstructured) error {
	return unstructured.SetNestedField(o.Object, "yes", "status", "marked")
}

func cellOf(cols *realtime.ColumnSet, cells []realtime.Cell, id string) realtime.Cell {
	i, ok := cols.Index(id)
	if !ok {
		return realtime.StateCell(realtime.CellUnavailable)
	}
	return cells[i]
}

func TestEnrichersRunGuardedAndWithoutPlugins(t *testing.T) {
	enr := resource.NewEnricherRegistry()
	var called atomic.Bool
	enr.Register("core.v1.things", pluginEnricher{&called})
	enr.Register("core.v1.things", panicky{})
	enr.Register("core.v1.things", marker{})
	p := projection.New(context.Background(), projection.Options{
		Enrichers:   enr,
		UserColumns: func(string) []resource.Column { return []resource.Column{{Name: "Marked", Expr: "status.marked"}} },
	})
	cols := p.Columns("core.v1.things")
	cells := p.Project("", "core.v1.things", cols, realtimetest.Obj("u", "ns", "n", "1", 1), nil)
	testza.AssertFalse(t, called.Load(), "a plugin enricher ran on the ingest path")
	testza.AssertEqual(t, "yes", cellOf(cols, cells, "Marked").Str())
	testza.AssertEqual(t, "n", cellOf(cols, cells, "Name").Str())
}

func TestColumnSetComposition(t *testing.T) {
	desc := &resource.Descriptor{Version: "v1", Resource: "things", Columns: []resource.Column{
		{Name: "Name", Expr: "metadata.name"},
		{ID: "n", Name: "N", Expr: "spec.n", SortExpr: "-spec.n", Inputs: map[string]string{"b": "spec", "a": "metadata"}},
		{Name: "sort:bad", Expr: "spec.n"},
	}, OverviewFields: []resource.OverviewField{{Label: "Created", Expr: "metadata.creationTimestamp", RenderType: resource.RenderAge}}}
	p := projection.New(context.Background(), projection.Options{
		Descriptor: func(string) *resource.Descriptor { return desc },
		UserColumns: func(string) []resource.Column {
			return []resource.Column{{Name: "Name", Expr: "metadata.uid"}, {Name: "Mine", Expr: "spec.n * 2"}}
		},
	})
	cols := p.Columns("core.v1.things")
	testza.AssertEqual(t, []string{"Name", "Name:health", "n", "n:a", "n:b", "sort:n", "Controlled By", "sort:Controlled By", "Mine"}, cols.IDs)
	testza.AssertTrue(t, cols.Has("sort:Name"))
	testza.AssertTrue(t, cols.Has("sort:Mine"))
	cells := p.Project("", "core.v1.things", cols, realtimetest.Obj("u", "ns", "web", "1", 4), nil)
	testza.AssertEqual(t, "web", cellOf(cols, cells, "Name").Str())
	testza.AssertEqual(t, int64(-4), cellOf(cols, cells, "sort:n").Int())
	testza.AssertEqual(t, int64(8), cellOf(cols, cells, "Mine").Int())
	testza.AssertEqual(t, int64(8), cellOf(cols, cells, "sort:Mine").Int())
	testza.AssertEqual(t, realtime.CellJSON, cellOf(cols, cells, "n:b").Kind())

	release, err := p.Require("core.v1.things", []string{"overview:Created", "overview:Missing", "action:none", "cel:spec.n > 3"})
	testza.AssertNoError(t, err)
	with := p.Columns("core.v1.things")
	testza.AssertTrue(t, with.Has("overview:Created"))
	testza.AssertFalse(t, with.Has("overview:Missing"))
	testza.AssertFalse(t, with.Has("action:none"))
	obj := realtimetest.Obj("u", "ns", "web", "1", 4)
	_ = unstructured.SetNestedField(obj.Object, "2026-01-02T03:04:05Z", "metadata", "creationTimestamp")
	cells = p.Project("", "core.v1.things", with, obj, nil)
	testza.AssertEqual(t, realtime.CellTime, cellOf(with, cells, "overview:Created").Kind())
	testza.AssertTrue(t, cellOf(with, cells, "cel:spec.n > 3").Bool())
	release()

	// A set handed out before the release still projects, by the
	// definitions it was built with while the Projector keeps them (an
	// incremental backfill asks for exactly those); what it can no longer
	// evaluate, once enough newer definitions retired it, is unavailable.
	cells = p.Project("", "core.v1.things", with, obj, nil)
	testza.AssertLen(t, cells, len(with.IDs))
	testza.AssertTrue(t, cellOf(with, cells, "cel:spec.n > 3").Bool())
	testza.AssertEqual(t, "web", cellOf(with, cells, "Name").Str())
	for i := range 300 {
		r, err := p.Require("core.v1.things", []string{fmt.Sprintf("cel:spec.n > %d", 100+i)})
		testza.AssertNoError(t, err)
		r()
	}
	cells = p.Project("", "core.v1.things", with, obj, nil)
	testza.AssertEqual(t, realtime.CellUnavailable, cellOf(with, cells, "cel:spec.n > 3").Kind())
	testza.AssertEqual(t, "web", cellOf(with, cells, "Name").Str())
}

func TestInvalidate(t *testing.T) {
	var mu sync.Mutex
	expr := "spec.n"
	user := []resource.Column{{Name: "U", Expr: "spec.n"}}
	p := projection.New(context.Background(), projection.Options{UserColumns: func(string) []resource.Column {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(user)
		out[0].Expr = expr
		return out
	}})
	gvr := "core.v1.things"
	first := p.Columns(gvr)
	var changed, reprojected atomic.Int32
	defer p.OnColumnsChanged(func(string) { changed.Add(1) })()
	defer p.OnReproject(func(c, g string, keys []realtime.ObjectKey) {
		if c == "" && g == gvr && keys == nil {
			reprojected.Add(1)
		}
	})()

	p.Invalidate()
	testza.AssertEqual(t, first, p.Columns(gvr), "nothing changed, yet the set did")
	testza.AssertEqual(t, int32(0), changed.Load())

	mu.Lock()
	expr = "spec.n + 1"
	mu.Unlock()
	p.Invalidate(gvr)
	second := p.Columns(gvr)
	testza.AssertTrue(t, second != first && second.Version > first.Version)
	testza.AssertEqual(t, first.IDs, second.IDs)
	testza.AssertEqual(t, int32(1), changed.Load())
	testza.AssertEqual(t, int32(1), reprojected.Load(), "same ids, new expression: Stores need a reprojection")
	cells := p.Project("", gvr, second, realtimetest.Obj("u", "ns", "n", "1", 1), nil)
	testza.AssertEqual(t, int64(2), cellOf(second, cells, "U").Int())

	mu.Lock()
	user = append(user, resource.Column{Name: "V", Expr: "spec.n"})
	mu.Unlock()
	p.Invalidate(gvr)
	testza.AssertEqual(t, int32(2), changed.Load())
	testza.AssertEqual(t, int32(1), reprojected.Load(), "a new id is backfilled by the Stores; no extra reprojection")
}

func TestBrokenColumnIsErrorCells(t *testing.T) {
	p := projection.New(context.Background(), projection.Options{UserColumns: func(string) []resource.Column {
		return []resource.Column{{Name: "Bad", Expr: "spec.(("}, {Name: "Typed", Expr: "1 + 'a'"}}
	}})
	cols := p.Columns("core.v1.things")
	cells := p.Project("", "core.v1.things", cols, realtimetest.Obj("u", "ns", "n", "1", 1), nil)
	testza.AssertEqual(t, realtime.CellError, cellOf(cols, cells, "Bad").Kind())
	testza.AssertEqual(t, realtime.CellError, cellOf(cols, cells, "Typed").Kind())
	testza.AssertEqual(t, "n", cellOf(cols, cells, "Name").Str())
}

type drains map[string]bool

func (d drains) IsActive(contextName, node string) bool { return d[contextName+"/"+node] }

func TestNodeDrainCellReadsTheContext(t *testing.T) {
	reg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	enr := resource.NewEnricherRegistry()
	testza.AssertNoError(t, resource.RegisterBuiltin(reg, enr, drains{"c/n1": true}))
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	gvr := "core.v1.nodes"
	cols := p.Columns(gvr)
	node := func() *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Node"}}
		o.SetName("n1")
		o.SetUID("u1")
		return o
	}
	testza.AssertEqual(t, "Draining", cellOf(cols, p.Project("c", gvr, cols, node(), nil), "Drain").Str())
	testza.AssertNotEqual(t, "Draining", cellOf(cols, p.Project("d", gvr, cols, node(), nil), "Drain").Str())
}

// Section 22.6 on the built-in pods columns, and a plugin column that reads
// only metadata: plugin columns are never computed from a metadata object.
func TestPartialBuiltinPods(t *testing.T) {
	reg, enr := builtins(t)
	p := projection.New(context.Background(), projection.Options{
		Descriptor: func(gvr string) *resource.Descriptor {
			d, _ := reg.Get(gvr)
			c := *d
			c.Columns = append(slices.Clone(d.Columns), resource.Column{ID: "plugin:p:name", Name: "PN", Expr: "metadata.name",
				RenderType: "plugin", Inputs: map[string]string{"n": "metadata.name"}, SortExpr: "metadata.name"})
			return &c
		},
		Enrichers: enr,
	})
	gvr := "core.v1.pods"
	cols := p.Columns(gvr)
	obj := realtimetest.MetaObj("u", "ns", "web", "1")
	obj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "rs", UID: "o", Controller: new(true)}})
	cells := p.Project("", gvr, cols, obj, &realtime.Partial{Upgrades: true})
	testza.AssertEqual(t, "web", cellOf(cols, cells, "Name").Str())
	testza.AssertEqual(t, "ReplicaSet/rs", cellOf(cols, cells, "sort:Controlled By").Str())
	for _, id := range []string{"Namespace", "Age", "Controlled By"} {
		testza.AssertNotEqual(t, realtime.CellPending, cellOf(cols, cells, id).Kind(), id)
	}
	for _, id := range []string{"Ready", "Containers", "sort:Containers", "Status", "Restarts", "Node", "IP", "QoS",
		"plugin:p:name", "plugin:p:name:n", "sort:plugin:p:name"} {
		testza.AssertEqual(t, realtime.CellPending, cellOf(cols, cells, id).Kind(), id)
	}
	cells = p.Project("", gvr, cols, obj, &realtime.Partial{Cells: map[string]realtime.Cell{"Restarts": realtime.IntCell(1)}})
	testza.AssertEqual(t, realtime.IntCell(1), cellOf(cols, cells, "Restarts"))
	testza.AssertEqual(t, realtime.IntCell(1), cellOf(cols, cells, "sort:Restarts"))
	testza.AssertEqual(t, realtime.CellUnavailable, cellOf(cols, cells, "Ready").Kind())
}
