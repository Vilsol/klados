package plugin

import (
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
	testza.AssertEqual(t, []string{"Name=metadata.name", "Namespace=metadata.namespace", "Ready=status.ready"}, columnNames(r.MergeDescriptor("x.io.v1.things", nil).Columns))
	for _, d := range r.GetDescriptors() {
		testza.AssertEqual(t, "evil", d.Plugin)
		testza.AssertFalse(t, d.KladosColumns)
	}

	r.SetKladosColumns([]string{"core.v1.nodes", "x.io.v1.things"})
	testza.AssertEqual(t, columnNames(builtin.Columns), columnNames(r.MergeDescriptor("core.v1.nodes", builtin).Columns))
	own := []resource.Column{{Name: "Name", Expr: "metadata.name"}, {Name: "Printed", Expr: "spec.x"}}
	testza.AssertEqual(t, columnNames(own), columnNames(r.MergeDescriptorOver("x.io.v1.things", nil, own).Columns))
	for _, d := range r.GetDescriptors() {
		testza.AssertEqual(t, 0, len(d.Columns))
		testza.AssertTrue(t, d.KladosColumns)
	}
	r.SetKladosColumns(nil)
	testza.AssertEqual(t, 2, len(r.MergeDescriptor("core.v1.nodes", builtin).Columns))
}
