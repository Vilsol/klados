package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

func builtinWorld(t *testing.T, caps Capabilities) (context.Context, *synthetic.Cluster, Deps, string) {
	t.Helper()
	return builtinWorldOf(t, synthetic.Config{Count: map[string]int{synthetic.GVRConfigMaps: 1}, BareKinds: 2, Namespaces: 1, History: 1024}, caps)
}

func builtinWorldOf(t *testing.T, cluster synthetic.Config, caps Capabilities) (context.Context, *synthetic.Cluster, Deps, string) {
	t.Helper()
	api := synthetic.New(cluster)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": clustertest.Serve(t, api.Handler()).URL()}))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := Bootstrap(ctx, NewHub(ctx), cfg, sessiontest.Load(t), caps)
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	mgr := deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	return ctx, api, deps, id
}

// The port-forward button of a Service's port, and a text that is not in the
// model, for a window of klados' own panel.
func TestBuiltinPanelActionsAndTexts(t *testing.T) {
	ctx, api, deps, id := builtinWorld(t, Capabilities{Mode: "desktop", NoPlugins: true, PortForwarding: true})
	const path = "/api/v1/namespaces/ns-000/services/svc-0000000"
	patch(t, api.Handler(), path, `{"spec":{"ports":[{"name":"http","port":8080}]}}`)
	req := realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: "service", Context: id,
		Target: &realtime.PanelTarget{GVR: "core.v1.services", Namespace: "ns-000", Name: "svc-0000000"}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	st := localPanel(ctx, t, deps.Panels, req).until(realtime.PanelLive, "Forward port 8080")
	click := services.ActionRequest{
		Invocation: "invocation-number-1", Plugin: ui.App, Slot: "detailTab", Template: "service", Context: id,
		Revision: st.Revision, TargetUID: st.TargetUID, Action: "1[0]:forward",
	}
	res := deps.Plugin.RunAction(ctx, click)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, []any{"portForward", 8080, "svc-0000000"}, []any{res.Perform.Panel, res.Perform.Port, res.Perform.Target.Name})
	click.Invocation, click.Plugin = "invocation-number-2", "node-annotator"
	testza.AssertEqual(t, services.ActionRefused, deps.Plugin.RunAction(ctx, click).Status)

	long := strings.Repeat("0123456789", 5000)
	patch(t, api.Handler(), "/api/v1/namespaces/ns-000/configmaps/config-0000000", `{"data":{"long":"`+long+`"}}`)
	req.TemplateID, req.Target = "configmap", &realtime.PanelTarget{GVR: synthetic.GVRConfigMaps, Namespace: "ns-000", Name: "config-0000000"}
	st = localPanel(ctx, t, deps.Panels, req).until(realtime.PanelLive, `"size":50000`)
	ask := services.PanelTextRequest{Plugin: ui.App, Slot: "detailTab", Template: "configmap", Context: id, Revision: st.Revision, Key: "1.0[long].0"}
	text, err := deps.Plugin.PanelText(ask)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, text == long)
	h := &PluginHandler{svc: deps.Plugin}
	_, err = h.PanelText(ctx, &kladosv1.PluginPanelTextRequest{Panel: &kladosv1.PluginPanelState{PluginName: ui.App, Slot: "detailTab", TemplateId: "service", Context: id, Revision: st.Revision}, Key: ask.Key})
	testza.AssertEqual(t, connect.CodeNotFound, connect.CodeOf(err))
}

// klados' own panels are there without a plugin, also where plugins are off,
// and follow their object to its end.
func TestBuiltinPanelEndToEnd(t *testing.T) {
	ctx, api, deps, id := builtinWorld(t, Capabilities{Mode: "server", NoPlugins: true})
	const widgets = "example.com.v1.widgets"
	req := realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: "conditions", Context: id,
		Target: &realtime.PanelTarget{GVR: widgets, Namespace: "ns-000", Name: "widget-0000001"}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	view := localPanel(ctx, t, deps.Panels, req)
	view.until(realtime.PanelLive, "No conditions reported on this resource.")
	patch(t, api.Handler(), "/apis/example.com/v1/namespaces/ns-000/widgets/widget-0000001", `{"status":{"conditions":[{"type":"Ready","status":"False","reason":"OutOfPaint"}]}}`)
	view.until(realtime.PanelLive, "OutOfPaint")
	testza.AssertNoError(t, api.Delete(widgets, 1))
	view.until(realtime.PanelError, "OutOfPaint")

	// The link of a RoleBinding to a ClusterRole, which has no namespace.
	patch(t, api.Handler(), "/apis/rbac.authorization.k8s.io/v1/namespaces/ns-000/rolebindings/binding-0000000", `{"roleRef":{"apiGroup":"rbac.authorization.k8s.io","kind":"ClusterRole","name":"clusterrole-0000000"}}`)
	req.TemplateID, req.Target = "binding", &realtime.PanelTarget{GVR: "rbac.authorization.k8s.io.v1.rolebindings", Namespace: "ns-000", Name: "binding-0000000"}
	_, err := deps.App.ClusterManager().DiscoverResources(id)
	testza.AssertNoError(t, err)
	localPanel(ctx, t, deps.Panels, req).until(realtime.PanelLive, `"kind":"ClusterRole","name":"clusterrole-0000000"`)

	req.TemplateID, req.Target = "nothing", &realtime.PanelTarget{GVR: widgets, Namespace: "ns-000", Name: "widget-0000000"}
	_, err = deps.Panels.Open(ctx, req, func() {})
	testza.AssertEqual(t, realtime.CodeNotFound, realtime.CodeOf(err))
	req.TemplateID, req.Target.GVR = "pdb", widgets
	_, err = deps.Panels.Open(ctx, req, func() {})
	testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err))
}

// No plugin can be the one behind klados' own panels.
func TestBuiltinPanelsAreNoPlugin(t *testing.T) {
	raw := `{"schemaVersion": 1, "name": "@klados", "version": "9.9.9", "displayName": "klados", "minHostVersion": "0.0.0", "extensions": {"ui": ["ui/"]}}`
	testza.AssertNotNil(t, json.Unmarshal([]byte(raw), &types.ManifestV1Json{}))

	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	xdg.Reload()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "@klados")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(raw), 0o600))
	template := "schema: ui/1.0\nslot: detailTab\nid: conditions\ngvr: example.com.v1.widgets\nlabel: Mine\nblocks:\n  - text: mine\n"
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "conditions.yaml"), []byte(template), 0o600))
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", nil))
	deps, err := Bootstrap(t.Context(), NewHub(t.Context()), cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	first := panelPlugins{deps.Plugin, nil}.list()[0]
	testza.AssertEqual(t, "conditions.yaml", first.UI.Template("detailTab", "conditions").File)
	served, ok := panelPlugins{deps.Plugin, nil}.Plugin(ui.App)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "*", served.UI.Template("detailTab", "conditions").GVR)
}

func patch(t *testing.T, api http.Handler, path, body string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/merge-patch+json")
	res := httptest.NewRecorder()
	api.ServeHTTP(res, req)
	testza.AssertEqual(t, http.StatusOK, res.Code, res.Body.String())
}

// The page of a cluster counts over the engine: each number is of the lists
// behind it, which it leads to.
func TestClusterPage(t *testing.T) {
	ctx, api, deps, id := builtinWorldOf(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 30, synthetic.GVRNodes: 2, synthetic.GVRDeployments: 3}, BareKinds: 1, Namespaces: 1, History: 1024}, Capabilities{Mode: "server", NoPlugins: true})
	_, err := deps.App.ClusterManager().DiscoverResources(id)
	testza.AssertNoError(t, err)
	node := func(i int, body string) {
		patch(t, api.Handler(), "/api/v1/nodes/"+api.Name(synthetic.GVRNodes, i), body)
	}
	node(0, `{"status":{"allocatable":{"cpu":"4","memory":"8Gi","pods":"110"},"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.31.2"}}}`)
	node(1, `{"spec":{"unschedulable":true},"status":{"allocatable":{"cpu":"4","memory":"8Gi","pods":"110"},"conditions":[{"type":"Ready","status":"False"}],"nodeInfo":{"kubeletVersion":"v1.30.1"}}}`)
	view := localPanel(ctx, t, deps.Panels, realtime.PanelRequest{Plugin: ui.App, Slot: "page", TemplateID: "cluster", Context: id, Caps: realtime.RendererCaps{Model: "model/1.0"}})
	for _, says := range []string{
		`"label":"Nodes not ready","value":{"t":"number","text":"1"`,
		`"label":"Pods","value":{"t":"number","text":"30","value":30},"sub":"30 running"`,
		`"label":"DaemonSets","value":{"t":"number","state":"unavailable"`,
		`"label":"Cordoned","value":{"t":"number","text":"1"`,
		`"label":"30 of 220"`, `v1.30.1 (1)`, `"label":"3.3 / 8 cores"`,
	} {
		view.until(realtime.PanelLive, says)
	}
}
