package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/resource"
)

// oldPathNodeFixture is what the old list path sends the webview for a node
// enriched by the rebuilt node-annotator. The frontend's old-path test
// renders the example's descriptor and list column from the same file.
var oldPathNodeFixture = filepath.Join("..", "..", "frontend", "src", "lib", "plugins", "__tests__", "fixtures", "node-annotator-old-path.json")

// The example plugin on the old list path (the new list engine off): the
// list RPC enriches inline and the node carries plugins.nodeAnnotator.
// KLADOS_UPDATE_FIXTURES=1 rewrites the frontend fixture.
func TestExampleNodeAnnotatorOnTheOldListPath(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "plugin-node-annotator")
	loader, err := plugin.NewLoader(t.TempDir())
	testza.AssertNoError(t, err)
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)

	node := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": "worker-1", "uid": "node-uid-1", "resourceVersion": "42", "creationTimestamp": "2026-11-01T00:00:00Z"},
		"spec": map[string]any{"taints": []any{
			map[string]any{"key": "dedicated", "value": "gpu", "effect": "NoSchedule"},
			map[string]any{"key": "node-role.kubernetes.io/control-plane", "effect": "NoSchedule"},
		}},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	}}
	nodesGVR := schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{nodesGVR: "NodeList"}, node)
	enrichers := resource.NewEnricherRegistry()
	engine := resource.NewResourceEngine(fakeConnections{conn: &cluster.Connection{Dynamic: dyn}}, enrichers)

	storage, err := plugin.NewPluginStorage(p.Manifest.Name)
	testza.AssertNoError(t, err)
	rt, err := plugin.NewWasmRuntime(t.Context(), buildWasm(t, dir), p.Manifest.Name, plugin.NewPermissionSet(p.Manifest.Permissions), storage, plugin.HostAPIDeps{K8s: engine})
	testza.AssertNoError(t, err)
	defer rt.Close()
	for _, gvr := range p.Manifest.Extensions.Enrichers.Gvrs {
		enrichers.Register(gvr, &plugin.PluginEnricher{Runtime: rt, GVR: gvr, PluginName: p.Manifest.Name, Ctx: t.Context()})
	}

	items, _, err := engine.List(t.Context(), "kind-a", "core.v1.nodes", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(items))
	testza.AssertEqual(t, map[string]any{"nodeAnnotator": map[string]any{"taintCount": int64(2), "readinessSummary": "Ready", "annotationPrefix": "klados.io"}}, items[0]["plugins"])
	testza.AssertEqual(t, "True", items[0]["status"].(map[string]any)["conditions"].([]any)[0].(map[string]any)["status"], "the object itself is untouched")

	got, err := json.MarshalIndent(items[0], "", "  ")
	testza.AssertNoError(t, err)
	got = append(got, '\n')
	if os.Getenv("KLADOS_UPDATE_FIXTURES") == "1" {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(oldPathNodeFixture), 0o755))
		testza.AssertNoError(t, os.WriteFile(oldPathNodeFixture, got, 0o644))
	}
	want, err := os.ReadFile(oldPathNodeFixture)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(want), string(got))
}
