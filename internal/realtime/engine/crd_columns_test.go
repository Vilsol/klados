package engine_test

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/resource"
)

const widgetsGVR = "example.com.v1.widgets"

// widgetAPI serves a fixed list of widgets (custom resources) and a watch
// that never changes them.
type widgetAPI struct{ objs []map[string]any }

func (a widgetAPI) List(_ context.Context, _ metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	for _, o := range a.objs {
		each((&unstructured.Unstructured{Object: o}).DeepCopy())
	}
	return metav1.ListMeta{ResourceVersion: "1"}, nil
}

func (widgetAPI) Watch(ctx context.Context, _ metav1.ListOptions) (watch.Interface, error) {
	w := watch.NewFake()
	go func() {
		<-ctx.Done()
		w.Stop()
	}()
	return w, nil
}

type widgetConnector struct{ api widgetAPI }

func (c widgetConnector) API(realtime.SourceKey) (source.API, error) { return c.api, nil }
func (widgetConnector) Changed(string) <-chan struct{}               { return nil }

func widget(name string, size any, phase string) map[string]any {
	spec := map[string]any{}
	if size != nil {
		spec["size"] = size
	}
	return map[string]any{
		"apiVersion": "example.com/v1", "kind": "Widget",
		"metadata": map[string]any{"name": name, "namespace": "default", "uid": "uid-" + name, "resourceVersion": "1", "creationTimestamp": "2026-01-01T00:00:00Z"},
		"spec":     spec,
		"status":   map[string]any{"phase": phase, "ready": phase == "Running"},
	}
}

func widgetDiscovery(printer ...cluster.AdditionalPrinterColumn) []cluster.APIResource {
	return []cluster.APIResource{{
		GVR: widgetsGVR, Kind: "Widget", Namespaced: true,
		Subresources:   cluster.ResourceSubresources{Scale: true},
		PrinterColumns: printer,
	}}
}

// A CRD's printer columns (and its scale subresource's Replicas) are cells
// computed on the server from a descriptor derived from discovery: real
// values, a numeric sort by an integer printer column, a CEL filter over one,
// and a CRD change after connect reaching rows already shown.
func TestCRDPrinterColumnsGetCellsSortAndFilter(t *testing.T) {
	reg, _ := builtins(t)
	derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	derived.Update(ctxName, widgetDiscovery(
		cluster.AdditionalPrinterColumn{Name: "Size", Type: "integer", JSONPath: ".spec.size"},
		cluster.AdditionalPrinterColumn{Name: "Phase", Type: "string", JSONPath: ".status.phase"},
		cluster.AdditionalPrinterColumn{Name: "Broken", Type: "string", JSONPath: "{.status.phase}"},
	))
	s := newStackWith(t, widgetConnector{widgetAPI{objs: []map[string]any{
		widget("w-a", int64(10), "Running"),
		widget("w-b", int64(2), "Pending"),
		widget("w-c", nil, "Running"),
		widget("w-d", int64(33), "Failed"),
	}}}, stackOptions{descriptor: func(gvr string) *resource.Descriptor {
		if d, ok := reg.Get(gvr); ok {
			return d
		}
		return derived.Get(gvr)
	}})
	c := s.dial(true, 0)

	q := &kladosv1.ViewQuery{
		Context: ctxName, Gvr: widgetsGVR,
		Sort:      &kladosv1.Sort{ColumnId: "Size"},
		ColumnIds: []string{"Name", "Size", "Phase", "Replicas", "Broken", "Ready"},
	}
	c.open(1, q, 50)
	c.wait(1, "sorted by Size, the widget without one last", func(v *view) bool {
		return live(v) && v.total == 4 && slicesEqual(v.names(), []string{"w-b", "w-a", "w-d", "w-c"})
	})
	c.mu.Lock()
	a := c.views[1].row("w-a")
	testza.AssertEqual(t, int64(10), cell(a, 1))
	testza.AssertEqual(t, "Running", cell(a, 2))
	testza.AssertEqual(t, kladosv1.CellState_CELL_STATE_UNAVAILABLE, a.GetCells()[4].GetState(), "a column that does not compile")
	testza.AssertEqual(t, kladosv1.CellState_CELL_STATE_UNAVAILABLE, a.GetCells()[5].GetState(), "not a printer column yet")
	testza.AssertEqual(t, "", cell(c.views[1].row("w-c"), 1), "a missing field is empty")
	c.mu.Unlock()

	q.Sort = &kladosv1.Sort{ColumnId: "Phase", Descending: true}
	q.Filter = &kladosv1.Filter{Cel: `spec.size > 5`}
	c.update(1, q, 50)
	c.wait(1, "filtered by Size, sorted by Phase", func(v *view) bool {
		return v.rev == 2 && live(v) && v.total == 2 && slicesEqual(v.names(), []string{"w-a", "w-d"})
	})

	gvrs := derived.Update(ctxName, widgetDiscovery(
		cluster.AdditionalPrinterColumn{Name: "Size", Type: "integer", JSONPath: ".spec.size"},
		cluster.AdditionalPrinterColumn{Name: "Phase", Type: "string", JSONPath: ".status.phase"},
		cluster.AdditionalPrinterColumn{Name: "Ready", Type: "boolean", JSONPath: ".status.ready"},
	))
	testza.AssertEqual(t, []string{widgetsGVR}, gvrs)
	s.eng.Projector.Invalidate(gvrs...)
	c.wait(1, "the new printer column's cells", func(v *view) bool {
		r := v.row("w-a")
		return r != nil && cell(r, 5) == true
	})
}

// A CRD with a scale subresource gets the Replicas column (spec.replicas by
// default).
func TestCRDScaleSubresourceGetsAReplicasColumn(t *testing.T) {
	derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	derived.Update(ctxName, widgetDiscovery())
	obj := widget("w-a", nil, "Running")
	obj["spec"] = map[string]any{"replicas": int64(3)}
	s := newStackWith(t, widgetConnector{widgetAPI{objs: []map[string]any{obj}}}, stackOptions{descriptor: derived.Get})
	c := s.dial(true, 0)
	c.open(1, &kladosv1.ViewQuery{Context: ctxName, Gvr: widgetsGVR, Sort: &kladosv1.Sort{ColumnId: "Age"}, ColumnIds: []string{"Name", "Replicas"}}, 50)
	c.wait(1, "the Replicas cell", func(v *view) bool {
		r := v.row("w-a")
		return live(v) && r != nil && cell(r, 1) == int64(3)
	})
}
