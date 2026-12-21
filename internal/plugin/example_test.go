package plugin_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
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
	testza.AssertEqual(t, []string{"Name", "Status", "Age", "node-annotator/taints"}, ids)
	col := merged.Columns[3]
	testza.AssertEqual(t, "plugins.nodeAnnotator.taintCount", col.Expr)
	testza.AssertEqual(t, map[string]string{"readiness": "plugins.nodeAnnotator.readinessSummary"}, col.Inputs)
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
	i, _ = cols.Index("node-annotator/taints")
	testza.AssertEqual(t, int64(1), cells[i].Int())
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
