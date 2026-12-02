package resource_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/resource"
)

// The fixture is written from generator.ts by
// frontend/src/lib/registry/__tests__/generator.golden.test.ts, which also
// checks it, so a change to either generator fails one of the two tests.
const goldenFile = "testdata/discovery_descriptors.json"

type goldenColumn struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Expr       string `json:"expr"`
	RenderType string `json:"renderType"`
	Hidden     bool   `json:"hidden"`
}

type goldenField struct {
	Label      string `json:"label"`
	Expr       string `json:"expr"`
	RenderType string `json:"renderType"`
}

type goldenAction struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type goldenDescriptor struct {
	Group          string         `json:"group"`
	Version        string         `json:"version"`
	Resource       string         `json:"resource"`
	Kind           string         `json:"kind"`
	ClusterScoped  bool           `json:"clusterScoped"`
	Columns        []goldenColumn `json:"columns"`
	OverviewFields []goldenField  `json:"overviewFields"`
	DetailPanels   []string       `json:"detailPanels"`
	Actions        []goldenAction `json:"actions"`
}

type goldenCase struct {
	Name       string              `json:"name"`
	Input      cluster.APIResource `json:"input"`
	Descriptor goldenDescriptor    `json:"descriptor"`
	ViewIDs    []string            `json:"viewColumnIds"`
	Sort       string              `json:"defaultSort"`
}

func goldenCases(t *testing.T) []goldenCase {
	t.Helper()
	raw, err := os.ReadFile(goldenFile)
	testza.AssertNoError(t, err)
	var f struct {
		Cases []goldenCase `json:"cases"`
	}
	testza.AssertNoError(t, json.Unmarshal(raw, &f))
	testza.AssertGreater(t, len(f.Cases), 10)
	return f.Cases
}

func normalize(d *resource.Descriptor) goldenDescriptor {
	out := goldenDescriptor{
		Group: d.Group, Version: d.Version, Resource: d.Resource, Kind: d.Kind, ClusterScoped: d.ClusterScoped,
		Columns: []goldenColumn{}, OverviewFields: []goldenField{}, DetailPanels: slices.Clone(d.DetailPanels), Actions: []goldenAction{},
	}
	for _, c := range d.Columns {
		out.Columns = append(out.Columns, goldenColumn{ID: c.ColumnID(), Name: c.Name, Expr: c.Expr, RenderType: string(c.RenderType), Hidden: c.Hidden})
	}
	for _, f := range d.OverviewFields {
		out.OverviewFields = append(out.OverviewFields, goldenField{Label: f.Label, Expr: f.Expr, RenderType: string(f.RenderType)})
	}
	for _, a := range d.Actions {
		out.Actions = append(out.Actions, goldenAction{Name: a.Name, Label: a.Label})
	}
	return out
}

func TestGenerateDescriptorMatchesTheFrontendGenerator(t *testing.T) {
	for _, c := range goldenCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			testza.AssertEqual(t, c.Descriptor, normalize(resource.GenerateDescriptor(c.Input)))
		})
	}
}

// notCompiling are the golden columns whose translated expression is not CEL
// the Projector compiles; the derived descriptor leaves them out.
var notCompiling = map[string][]string{
	"jsonpath shapes": {"Braces", "Escaped"},
}

// Every column id the new list asks for (ViewColumns over the frontend's
// generated descriptor) and its default sort are cells the Projector computes
// from the derived descriptor, except columns whose expression does not
// compile: those are unavailable, and the kind's other columns stay.
func TestDerivedDescriptorServesTheIDsTheListAsksFor(t *testing.T) {
	for _, c := range goldenCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
			derived.Update("c", []cluster.APIResource{c.Input})
			p := projection.New(context.Background(), projection.Options{Descriptor: derived.Get})
			set := p.Columns(c.Input.GVR)
			var missing []string
			for _, id := range c.ViewIDs {
				if !set.Has(id) {
					missing = append(missing, id)
				}
			}
			slices.Sort(missing)
			testza.AssertEqual(t, notCompiling[c.Name], missing)
			testza.AssertTrue(t, set.Has(realtime.SortCellID(c.Sort)), "default sort %q", c.Sort)
		})
	}
}

func TestDerivedPrinterColumnsAreCostLimited(t *testing.T) {
	var shapes goldenCase
	for _, c := range goldenCases(t) {
		if c.Name == "jsonpath shapes" {
			shapes = c
		}
	}
	derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	derived.Update("c", []cluster.APIResource{shapes.Input})
	p := projection.New(context.Background(), projection.Options{Descriptor: derived.Get})
	gvr := shapes.Input.GVR
	set := p.Columns(gvr)
	n := make([]any, 100)
	for i := range n {
		n[i] = int64(i)
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "g", "namespace": "ns"},
		"spec":     map[string]any{"n": n, "dollar": "d"},
		"status":   map[string]any{"last": int64(1)},
	}}
	cells := p.Project("c", gvr, set, obj, nil)
	at := func(id string) realtime.Cell {
		i, ok := set.Index(id)
		testza.AssertTrue(t, ok, id)
		return cells[i]
	}
	testza.AssertEqual(t, realtime.StateCell(realtime.CellError), at("Comprehension"), "cut off at the cost limit")
	testza.AssertEqual(t, realtime.StringCell("d"), at("Dollar"))
	testza.AssertEqual(t, realtime.StringCell("g"), at("Name"))
	testza.AssertEqual(t, realtime.Cell{}, at("NoDot"), "a missing field is an empty cell")
}

func crd(gvr string, columns ...cluster.AdditionalPrinterColumn) cluster.APIResource {
	return cluster.APIResource{GVR: gvr, Kind: "Widget", Namespaced: true, PrinterColumns: columns}
}

func columnNames(d *resource.Descriptor) []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, c := range d.Columns {
		out = append(out, c.Name)
	}
	return out
}

// One descriptor per GVR: the first context to report discovery of it wins,
// its rediscoveries replace it, and the next context takes over when it stops
// listing the GVR.
func TestDiscoveryDescriptorsFirstContextWins(t *testing.T) {
	const gvr = "example.com.v1.widgets"
	d := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	testza.AssertNil(t, d.Get(gvr), "not discovered")
	testza.AssertNil(t, d.Update("idle", nil), "a context without discovery claims nothing")

	testza.AssertEqual(t, []string{gvr}, d.Update("a", []cluster.APIResource{crd(gvr, cluster.AdditionalPrinterColumn{Name: "A", JSONPath: ".spec.a"})}))
	testza.AssertEqual(t, []string{"Name", "Namespace", "A", "Age"}, columnNames(d.Get(gvr)))

	testza.AssertNil(t, d.Update("b", []cluster.APIResource{crd(gvr, cluster.AdditionalPrinterColumn{Name: "B", JSONPath: ".spec.b"})}), "a later context does not change it")
	testza.AssertEqual(t, []string{"Name", "Namespace", "A", "Age"}, columnNames(d.Get(gvr)))

	testza.AssertNil(t, d.Update("a", []cluster.APIResource{crd(gvr, cluster.AdditionalPrinterColumn{Name: "A", JSONPath: ".spec.a"})}), "the same discovery again")

	testza.AssertEqual(t, []string{gvr}, d.Update("a", []cluster.APIResource{crd(gvr, cluster.AdditionalPrinterColumn{Name: "A2", JSONPath: ".spec.a2"})}), "the CRD changed")
	testza.AssertEqual(t, []string{"Name", "Namespace", "A2", "Age"}, columnNames(d.Get(gvr)))

	testza.AssertEqual(t, []string{gvr}, d.Update("a", nil), "the CRD was deleted in a")
	testza.AssertEqual(t, []string{"Name", "Namespace", "B", "Age"}, columnNames(d.Get(gvr)))

	testza.AssertEqual(t, []string{gvr}, d.Update("b", nil))
	testza.AssertNil(t, d.Get(gvr))
}

// Update reports only kinds whose derived descriptor was asked for: kinds
// with a built-in or plugin descriptor never are, so discovery of a cluster
// with only those, and its rediscoveries, invalidate nothing.
func TestDiscoveryDescriptorsReportOnlyKindsTheyDescribe(t *testing.T) {
	const gvr = "example.com.v1.widgets"
	pods := cluster.APIResource{GVR: "core.v1.pods", Kind: "Pod", Namespaced: true}
	d := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	testza.AssertNil(t, d.Update("a", []cluster.APIResource{pods}), "first discovery of built-in kinds")
	testza.AssertNil(t, d.Update("a", []cluster.APIResource{pods}), "rediscovery")
	testza.AssertNil(t, d.Update("a", []cluster.APIResource{pods, crd(gvr)}), "a CRD nobody lists yet")
	testza.AssertNotNil(t, d.Get(gvr))
	testza.AssertNil(t, d.Update("a", []cluster.APIResource{pods, crd(gvr)}), "unchanged")
	testza.AssertEqual(t, []string{gvr}, d.Update("a", []cluster.APIResource{crd(gvr, cluster.AdditionalPrinterColumn{Name: "A", JSONPath: ".spec.a"})}), "pods gone, the CRD changed")
}

func TestDiscoveryDescriptorsLeaveOutColumnsThatDoNotCompile(t *testing.T) {
	const gvr = "example.com.v1.widgets"
	d := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	d.Update("a", []cluster.APIResource{crd(gvr,
		cluster.AdditionalPrinterColumn{Name: "Good", JSONPath: ".spec.good"},
		cluster.AdditionalPrinterColumn{Name: "Bad", JSONPath: ".spec.(("},
		cluster.AdditionalPrinterColumn{Name: "Undeclared", JSONPath: ".spec.nope(1)"},
		cluster.AdditionalPrinterColumn{Name: "Also", JSONPath: ".status.also"},
	)})
	testza.AssertEqual(t, []string{"Name", "Namespace", "Good", "Also", "Age"}, columnNames(d.Get(gvr)))
}
