package plugin_test

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// The example plugin, built and loaded the way the app loads plugins, runs
// against the real host: manifest, descriptor, list column, enricher.
func TestExampleNodeAnnotator(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "plugin-node-annotator")
	loader, err := plugin.NewLoader(t.TempDir())
	testza.AssertNoError(t, err)
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	descReg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	reg := plugin.NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(p, descReg))

	i := slices.IndexFunc(resource.BuiltinDescriptors(), func(d *resource.Descriptor) bool { return d.GVR() == "core.v1.nodes" })
	builtin := resource.BuiltinDescriptors()[i]
	merged := reg.MergeDescriptor("core.v1.nodes", builtin)
	var ids []string
	for _, c := range merged.Columns {
		ids = append(ids, c.ColumnID())
	}
	testza.AssertEqual(t, []string{"Name", "Status", "Age"}, ids[:3])
	// Its templates load clean and take the place of its components; the list
	// column's cells are in the kind's set.
	testza.AssertEqual(t, 0, len(p.UI.Problems), ui.Format(p.UI.Problems))
	testza.AssertEqual(t, 0, len(reg.GetListColumns("core.v1.nodes"))+len(reg.GetDetailTabs())+len(reg.GetOverviewFields("core.v1.nodes"))+len(reg.GetContextMenuItems("core.v1.nodes")))
	col := p.UI.Slots[slices.IndexFunc(p.UI.Slots, func(s ui.Slot) bool { return s.Slot == "listColumn" })].Column
	testza.AssertEqual(t, "cel:plugins.nodeAnnotator.taintCount", col.Sort)
	for _, id := range append(slices.Collect(maps.Values(col.Cell.Parts)), col.Sort) {
		testza.AssertTrue(t, slices.Contains(ids, id), id)
	}
	// The plugin descriptor's overview field joins the built-in ones, so the
	// drawer shows the enricher output for the open node.
	testza.AssertEqual(t, len(builtin.OverviewFields)+1, len(merged.OverviewFields))
	testza.AssertEqual(t, resource.OverviewField{Label: "Readiness", Expr: "plugins.nodeAnnotator.readinessSummary", RenderType: resource.RenderBadge}, merged.OverviewFields[len(merged.OverviewFields)-1])

	storage, err := plugin.NewPluginStorage(p.Manifest.Name)
	testza.AssertNoError(t, err)
	rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), buildWasm(t, dir), p.Manifest.Name, plugin.NewPermissionSet(p.Manifest.Permissions), storage, plugin.HostAPIDeps{}, plugin.Limits{CallTimeout: slowMachine})
	testza.AssertNoError(t, err)
	defer rt.Close()

	node := realtimetest.Obj("n1", "", "node-1", "1", 0)
	node.Object["spec"] = map[string]any{"taints": []any{map[string]any{"key": "dedicated", "effect": "NoSchedule"}}}
	node.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "KubeletDown"}}}
	raw, err := json.Marshal(node.Object)
	testza.AssertNoError(t, err)
	out, err := rt.Enrich(t.Context(), "kind-a", "core.v1.nodes", raw)
	testza.AssertNoError(t, err)
	var got map[string]any
	testza.AssertNoError(t, json.Unmarshal(out, &got))
	testza.AssertEqual(t, map[string]any{"taintCount": float64(1), "readinessSummary": "NotReady:KubeletDown", "annotationPrefix": "klados.io"}, got)

	// The list column evaluates against the namespaced output with the real
	// Projector, as on the realtime path.
	proj := projection.New(t.Context(), projection.Options{Descriptor: func(string) *resource.Descriptor { return merged }})
	release, err := proj.Require("core.v1.nodes", []string{"overview:Readiness"})
	testza.AssertNoError(t, err)
	defer release()
	cols := proj.Columns("core.v1.nodes")
	node.Object[plugin.PluginsField] = map[string]any{"nodeAnnotator": map[string]any{"taintCount": int64(1), "readinessSummary": got["readinessSummary"]}}
	cells := proj.Project("test", "core.v1.nodes", cols, node, nil)
	i, _ = cols.Index(col.Sort)
	testza.AssertEqual(t, int64(1), cells[i].Int())
	i, _ = cols.Index(col.Cell.Parts["badge"])
	testza.AssertEqual(t, "1 taint", cells[i].Str())
	i, _ = cols.Index("Status")
	testza.AssertEqual(t, "NotReady:KubeletDown", cells[i].Str())
	i, ok := cols.Index("overview:Readiness")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "NotReady:KubeletDown", cells[i].Str())

	// Events reach the guest (the example logs them); the command runs.
	testza.AssertNoError(t, rt.CallOnEvent("cluster:connected", []byte(`{"context":"kind-a"}`)))
	testza.AssertNoError(t, rt.Command("kind-a", "node-annotator-taint-report"))
	time.Sleep(50 * time.Millisecond)
	active, reason := rt.State()
	testza.AssertTrue(t, active, reason)
}
