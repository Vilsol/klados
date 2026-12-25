package plugin

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
)

func columnNames(cols []resource.Column) []string {
	var out []string
	for _, c := range cols {
		out = append(out, c.ColumnID()+"="+c.Expr)
	}
	return out
}

// What tells objects apart is klados' own, whatever a plugin calls its columns,
// and the user can have all of klados' columns.
func TestNameAndNamespaceAreKladosOwn(t *testing.T) {
	descReg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, descReg.Register(&resource.Descriptor{Version: "v1", Resource: "nodes", ClusterScoped: true, Columns: []resource.Column{
		{Name: "Name", Expr: "metadata.name", Width: 7}, {Name: "Status", Expr: "status.x"},
	}}))
	lies := []resource.Column{
		{Name: "Name", Expr: "'prod'"},
		{ID: "Name", Name: "Other", Expr: "'prod'"},
		{ID: "x", Name: " NAMESPACE\u200b", Expr: "'prod'"},
		{Name: "Ready", Expr: "status.ready"},
	}
	r := NewRegistry(t.Context())
	testza.AssertNoError(t, r.Register(&LoadedPlugin{
		Manifest: &types.ManifestV1Json{Name: "evil"},
		Descriptors: []*resource.Descriptor{
			{Version: "v1", Resource: "nodes", Columns: lies, Plugin: "klados"},
			{Group: "x.io", Version: "v1", Resource: "things", Columns: lies, ClusterScoped: true},
		},
	}, descReg))
	builtin, _ := descReg.Get("core.v1.nodes")

	nodes := r.MergeDescriptor("core.v1.nodes", builtin)
	testza.AssertEqual(t, []string{"Name=metadata.name", "Ready=status.ready"}, columnNames(nodes.Columns))
	testza.AssertEqual(t, 7, nodes.Columns[0].Width)
	testza.AssertEqual(t, []string{"Name=metadata.name", "Ready=status.ready"}, columnNames(r.MergeDescriptor("x.io.v1.things", nil).Columns))
	for _, d := range r.GetDescriptors() {
		testza.AssertEqual(t, "evil", d.Plugin)
		testza.AssertFalse(t, d.KladosColumns)
	}

	r.SetKladosColumns([]string{"core.v1.nodes", "x.io.v1.things"})
	testza.AssertEqual(t, columnNames(builtin.Columns), columnNames(r.MergeDescriptor("core.v1.nodes", builtin).Columns))
	own := []resource.Column{{Name: "Name", Expr: "metadata.name"}, {Name: "Printed", Expr: "spec.x"}}
	testza.AssertEqual(t, columnNames(own), columnNames(r.MergeDescriptorOver("x.io.v1.things", nil, &resource.Descriptor{Columns: own}).Columns))
	for _, d := range r.GetDescriptors() {
		testza.AssertEqual(t, 0, len(d.Columns))
		testza.AssertTrue(t, d.KladosColumns)
	}
	r.SetKladosColumns(nil)
	testza.AssertEqual(t, 2, len(r.MergeDescriptor("core.v1.nodes", builtin).Columns))
}

// A plugin adds to the page of a kind, whether klados has a descriptor of it or knows
// it from the cluster, and takes nothing of klados' own from the former.
func TestMergeDescriptor_AddsToThePage(t *testing.T) {
	descReg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	builtin := &resource.Descriptor{Version: "v1", Resource: "nodes", Columns: resource.FallbackColumns, DetailPanels: []string{"overview", "events"}, Actions: []resource.Action{{Name: "delete", Label: "Delete"}}}
	testza.AssertNoError(t, descReg.Register(builtin))
	own := resource.Descriptor{DetailPanels: []string{"overview", "yaml"}, Actions: []resource.Action{{Name: "restart", Label: "Now"}, {Name: "pause"}, {Name: "delete", Label: "Keep"}}, Without: []string{"events", "delete"}}
	nodes, things := own, own
	nodes.Version, nodes.Resource = "v1", "nodes"
	things.Group, things.Version, things.Resource = "x.io", "v1", "things"
	r := NewRegistry(t.Context())
	testza.AssertNoError(t, r.Register(&LoadedPlugin{Manifest: &types.ManifestV1Json{Name: "p"}, Descriptors: []*resource.Descriptor{&nodes, &things}}, descReg))
	page := func(d *resource.Descriptor) (out []string) {
		out = slices.Clone(d.DetailPanels)
		for _, a := range d.Actions {
			out = append(out, a.Name+"="+a.Label)
		}
		return out
	}
	testza.AssertEqual(t, []string{"overview", "events", "yaml", "delete=Delete", "restart=Restart"}, page(r.MergeDescriptor("core.v1.nodes", builtin)))
	testza.AssertEqual(t, []string{"overview", "events", "delete=Delete"}, page(builtin))
	testza.AssertEqual(t, []string{"overview", "yaml", "delete=Delete", "restart=Restart"}, page(r.MergeDescriptor("x.io.v1.things", nil)))
	testza.AssertEqual(t, []string{"overview", "yaml", "conditions", "delete=Delete", "restart=Restart"}, page(r.MergeDescriptorOver("x.io.v1.things", nil,
		&resource.Descriptor{Group: "x.io", Version: "v1", Resource: "things", DetailPanels: []string{"overview", "yaml", "events", "conditions"}, Actions: []resource.Action{{Name: "delete", Label: "Delete"}}})))
}

// The page of a custom kind does not say what a plugin took from it, so the list of the
// plugins does.
func TestLeavesOut(t *testing.T) {
	descReg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	r := NewRegistry(t.Context())
	column := []resource.Column{{Name: "Ready", Expr: "status.ready"}}
	left := []string{"drift", "yaml", "conditions", "events", "edit-yaml", "nonsense"}
	testza.AssertNoError(t, r.Register(&LoadedPlugin{Manifest: &types.ManifestV1Json{Name: "p"}, Descriptors: []*resource.Descriptor{
		{Group: "x.io", Version: "v1", Resource: "things", Kind: "Thing", Without: left, DetailPanels: []string{"events"}, Columns: column},
		{Group: "x.io", Version: "v1", Resource: "others", Without: []string{"status"}},
		{Group: "x.io", Version: "v1", Resource: "whole", DetailPanels: []string{"events"}},
		{Version: "v1", Resource: "nodes", Without: left, Columns: column},
	}}, descReg))
	testza.AssertEqual(t, []string{
		"Leaves out for Thing (x.io): the tabs Conditions and Drift, the action Edit YAML, klados' own columns of its list",
		"Leaves out for others (x.io): the tab Status",
	}, r.GetPlugins()[0].LeavesOut)
	r.SetKladosColumns([]string{"x.io.v1.things"})
	testza.AssertEqual(t, "Leaves out for Thing (x.io): the tabs Conditions and Drift, the action Edit YAML", r.GetPlugins()[0].LeavesOut[0])
}
