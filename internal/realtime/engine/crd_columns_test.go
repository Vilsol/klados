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
	testza.AssertEqual(t, kladosv1.CellState_CELL_STATE_UNAVAILABLE, a.GetCells()[4].GetState(), "a path outside the JSONPath dialect")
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

func conditionsWidget(name string, conditions []any, lastSeen string, ports ...int64) map[string]any {
	obj := widget(name, nil, "Running")
	status := map[string]any{"conditions": conditions}
	if lastSeen != "" {
		status["last-seen"] = lastSeen
	}
	addresses := []any{}
	for _, p := range ports {
		addresses = append(addresses, map[string]any{"port": p})
	}
	status["addresses"] = addresses
	obj["status"] = status
	return obj
}

func condition(fields ...string) map[string]any {
	c := map[string]any{}
	for i := 0; i+1 < len(fields); i += 2 {
		c[fields[i]] = fields[i+1]
	}
	return c
}

// The printer columns real CRDs use most (cert-manager, Argo, Flux, Cluster
// API): a filter on conditions, a hyphenated key and an indexed path get the
// cells kubectl prints (the first match, nothing when none), sort by them
// with empty cells last, and the generated expressions filter rows.
func TestCRDFilterHyphenAndIndexColumnsGetCellsSortAndFilter(t *testing.T) {
	derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	derived.Update(ctxName, widgetDiscovery(
		cluster.AdditionalPrinterColumn{Name: "Ready", Type: "string", JSONPath: `.status.conditions[?(@.type=="Ready")].status`},
		cluster.AdditionalPrinterColumn{Name: "Last Seen", Type: "string", JSONPath: ".status.last-seen"},
		cluster.AdditionalPrinterColumn{Name: "Port", Type: "integer", JSONPath: ".status.addresses[0].port"},
	))
	exprs := map[string]string{}
	for _, c := range derived.Get(widgetsGVR).Columns {
		exprs[c.Name] = c.Expr
	}
	testza.AssertEqual(t, `status["last-seen"]`, exprs["Last Seen"])

	s := newStackWith(t, widgetConnector{widgetAPI{objs: []map[string]any{
		conditionsWidget("w-a", []any{condition("type", "Ready", "status", "True")}, "2026-01-03", 443),
		conditionsWidget("w-b", []any{condition("type", "Synced", "status", "True"), condition("type", "Ready", "status", "False")}, "2026-01-01", 80, 8080),
		conditionsWidget("w-c", []any{condition("type", "Synced", "status", "True")}, ""),
		conditionsWidget("w-d", []any{condition("reason", "NoType"), condition("type", "Ready", "status", "Unknown"), condition("type", "Ready", "status", "True")}, "2026-01-02", 8443),
	}}}, stackOptions{descriptor: derived.Get})
	c := s.dial(true, 0)

	q := &kladosv1.ViewQuery{
		Context: ctxName, Gvr: widgetsGVR,
		Sort:      &kladosv1.Sort{ColumnId: "Ready"},
		ColumnIds: []string{"Name", "Ready", "Last Seen", "Port"},
	}
	c.open(1, q, 50)
	c.wait(1, "sorted by Ready, the widget without a Ready condition last", func(v *view) bool {
		return live(v) && v.total == 4 && slicesEqual(v.names(), []string{"w-b", "w-a", "w-d", "w-c"})
	})
	c.mu.Lock()
	b, cw, d := c.views[1].row("w-b"), c.views[1].row("w-c"), c.views[1].row("w-d")
	testza.AssertEqual(t, []any{"w-b", "False", "2026-01-01", int64(80)}, []any{cell(b, 0), cell(b, 1), cell(b, 2), cell(b, 3)})
	testza.AssertEqual(t, "Unknown", cell(d, 1), "the first Ready condition, as kubectl prints it")
	testza.AssertEqual(t, []any{"", "", ""}, []any{cell(cw, 1), cell(cw, 2), cell(cw, 3)}, "no match, a missing key and an empty list are empty cells")
	c.mu.Unlock()

	q.Sort = &kladosv1.Sort{ColumnId: "Port", Descending: true}
	c.update(1, q, 50)
	c.wait(1, "sorted by Port, numerically", func(v *view) bool {
		return v.rev == 2 && live(v) && slicesEqual(v.names(), []string{"w-d", "w-a", "w-b", "w-c"})
	})

	q.Sort = &kladosv1.Sort{ColumnId: "Last Seen", Descending: true}
	q.Filter = &kladosv1.Filter{Cel: "(" + exprs["Ready"] + `) != "False" && (` + exprs["Port"] + ") != null"}
	c.update(1, q, 50)
	c.wait(1, "filtered by Ready and Port, sorted by Last Seen", func(v *view) bool {
		return v.rev == 3 && live(v) && v.total == 2 && slicesEqual(v.names(), []string{"w-a", "w-d"})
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
