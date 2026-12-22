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

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// klados' own panels are there without a plugin, also where plugins are off,
// and follow their object to its end.
func TestBuiltinPanelEndToEnd(t *testing.T) {
	api := synthetic.New(synthetic.Config{BareKinds: 2, Namespaces: 1, History: 1024})
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": clustertest.Serve(t, api.Handler()).URL()}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := Bootstrap(ctx, NewHub(ctx), cfg, sessiontest.Load(t), Capabilities{Mode: "server", NoPlugins: true})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	mgr := deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))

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
