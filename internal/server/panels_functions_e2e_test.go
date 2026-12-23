package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

var functionTabs = map[string]string{"pods": `schema: ui/1.0
slot: detailTab
id: pods
label: Pods
gvr: core.v1.pods
data:
  p: {fn: pods, args: {ns: metadata.namespace}}
blocks:
  - table:
      rows: data.p.pods
      columns: [{label: Name, value: {text: row.name}}]
  - text: "note: ${data.p.note}."
  - actions:
      - id: label
        label: Label
        command: act-do
        mutates: true
        args: {do: "['patch', 'note']", body: "{'metadata': {'labels': {'seen': 'yes'}}}", note: "'by ' + metadata.name"}
        onSuccess: {toast: "it has ${result.patched.metadata.labels.seen}", refresh: [p]}
      - {id: flood, label: Flood, command: act-flood, mutates: false}
      - {id: tidy, label: Tidy, command: work, mutates: true, args: {pods: "['-', '-']"}, onSuccess: {toast: "${string(result.pods)} looked at", refresh: [p]}}
      - {id: endless, label: Endless, command: endless, mutates: false, args: {say: "'on and on'", times: "1"}}
`, "hang": `schema: ui/1.0
slot: detailTab
id: hang
label: Hang
gvr: core.v1.pods
data:
  l: {fn: loop}
blocks:
  - text: "${string(data.l)}"
  - text: "of ${metadata.name}"
`}

// installGuests puts the test guest into a fresh plugins directory, under each
// of the names.
func installGuests(t *testing.T, names ...string) {
	t.Helper()
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	wasm := filepath.Join(t.TempDir(), "plugin.wasm")
	build := exec.Command("go", "build", "-buildmode=c-shared", "-o", wasm, ".")
	build.Dir = filepath.Join("..", "plugin", "testdata", "guest")
	build.Env = append(slices.Clone(userEnv), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	out, err := build.CombinedOutput()
	testza.AssertNoError(t, err, string(out))
	module, err := os.ReadFile(wasm)
	testza.AssertNoError(t, err)
	for _, name := range names {
		dir := filepath.Join(xdg.DataHome, "klados", "plugins", name)
		testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "plugin.wasm"), module, 0o600))
		for id, body := range functionTabs {
			testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", id+".yaml"), []byte(body), 0o600))
		}
		manifest, err := json.Marshal(map[string]any{
			"schemaVersion": 1, "name": name, "version": "1.0.0", "displayName": name, "minHostVersion": "2.1.0",
			"permissions": map[string]any{"storage": true, "resources": []any{map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []string{"get", "list", "watch", "patch"}}}},
			"extensions": map[string]any{
				"ui": []string{"ui/"}, "enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []string{}},
				"data": []any{map[string]any{"name": "pods", "timeout": "2s"}, map[string]any{"name": "loop", "timeout": "1s"}},
			},
		})
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600))
	}
}

// ended waits for the end of the panel.
func (v *panelView) ended() error {
	v.t.Helper()
	for v.last.Ended == nil {
		v.last = v.next()
	}
	return v.last.Ended
}

// A tab whose table comes from a data function, and an action of a plugin that
// changes the object: for a browser and for a client in this process at once.
// What a plugin does wrong is its own trouble, and a reload ends it.
func TestPluginFunctionsEndToEnd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	installGuests(t, "guest-a", "guest-b")
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1, History: 1024})
	net := clustertest.Serve(t, api.Handler())
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": net.URL()}))

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	realtimetest.Eventually(t, "the plugins run", func() bool {
		return !slices.ContainsFunc(deps.Plugin.ListPlugins(), func(p plugin.PluginInfo) bool { return p.Status != string(plugin.StatusActive) })
	})
	mgr := deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	srv := New(ctx, hub, deps, Options{
		Addr: "127.0.0.1:0", Capabilities: Capabilities{Mode: "server"}, Assets: testAssets,
		AllowedOrigins: []string{devOrigin}, LoopbackOnly: true, AuthToken: testToken,
	})
	testza.AssertNoError(t, srv.Start(ctx))
	t.Cleanup(func() { _ = srv.Stop() })

	pod := api.Name(synthetic.GVRPods, 1)
	panelOf := func(plugin, template string) realtime.PanelRequest {
		return realtime.PanelRequest{
			Plugin: plugin, Slot: "detailTab", TemplateID: template, Context: id, Caps: realtime.RendererCaps{Model: "model/1.0"},
			Target: &realtime.PanelTarget{GVR: synthetic.GVRPods, Namespace: api.Namespace(synthetic.GVRPods, 1), Name: pod},
		}
	}
	clicks := 0
	click := func(st realtime.PanelState, plugin, action string) services.ActionResult {
		clicks++
		req := services.ActionRequest{
			Invocation: fmt.Sprintf("invocation-number-%d", clicks), Plugin: plugin, Slot: "detailTab", Template: "pods", Context: id,
			Revision: st.Revision, TargetUID: st.TargetUID, Action: "2:" + action,
		}
		res := deps.Plugin.RunAction(ctx, req)
		if res.Status == services.ActionConfirm {
			req.Confirms = res.Confirmation.ID
			res = deps.Plugin.RunAction(ctx, req)
		}
		return res
	}

	browser, client := sessionPanel(ctx, t, srv, panelOf("guest-a", "pods")), localPanel(ctx, t, deps.Panels, panelOf("guest-a", "pods"))
	other := localPanel(ctx, t, deps.Panels, panelOf("guest-b", "pods"))
	for _, v := range []*panelView{browser, client, other} {
		st := v.until(realtime.PanelLive, "note: .")
		for i := range 3 {
			testza.AssertContains(t, string(st.Model), api.Name(synthetic.GVRPods, i), v.name)
		}
	}

	// The action changes the pod, and shows what the plugin gave back.
	res := click(browser.last, "guest-a", "label")
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed "+pod+" (pods). The plugin says: it has yes", res.Success.Toast)
	for _, v := range []*panelView{browser, client} {
		v.until(realtime.PanelLive, "note: by "+pod+".")
	}

	// A flood of ui.invalidate: the panel is there, and so is the plugin.
	res = click(client.last, "guest-a", "flood")
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	realtimetest.Eventually(t, "the next click", func() bool {
		res = click(client.last, "guest-a", "label")
		return res.Refusal != services.RefusedBusy
	})
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)

	// Operations go on after their answer; every client hears of them.
	h := &PluginHandler{svc: deps.Plugin}
	operation := func(id string) (op services.Operation) {
		list, err := h.ListOperations(ctx, nil)
		testza.AssertNoError(t, err)
		var all []services.Operation
		testza.AssertNoError(t, json.Unmarshal(list.GetResultJson(), &all))
		i := slices.IndexFunc(all, func(o services.Operation) bool { return o.ID == id })
		if i < 0 {
			t.Fatalf("operation %q is not listed", id)
		}
		return all[i]
	}
	changed := make(chan struct{}, 1)
	defer hub.On("plugin:operations", func([]byte) {
		select {
		case changed <- struct{}{}:
		default:
		}
	})()
	until := func(id string, is func(services.Operation) bool) services.Operation {
		for !is(operation(id)) {
			select {
			case <-changed:
			case <-ctx.Done():
				t.Fatalf("it did not come to that: %+v", operation(id))
			}
		}
		return operation(id)
	}
	ended := func(op services.Operation) bool { return op.Status != services.ActionRunning }
	tidy, endless := click(client.last, "guest-a", "tidy"), click(other.last, "guest-b", "endless")
	testza.AssertEqual(t, services.ActionRunning, tidy.Status, tidy.Message)
	testza.AssertEqual(t, services.ActionRunning, endless.Status, endless.Message)
	testza.AssertEqual(t, "Nothing was changed. The plugin says: 2 looked at", until(tidy.Operation, ended).Result)
	testza.AssertEqual(t, "on and on", until(endless.Operation, func(op services.Operation) bool { return op.Steps > 1 }).Message)
	_, err = h.CancelOperation(ctx, &kladosv1.PluginOperationRequest{Id: endless.Operation})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, services.ActionCancelled, until(endless.Operation, ended).Status)
	_, err = h.CancelOperation(ctx, &kladosv1.PluginOperationRequest{Id: "nothing"})
	testza.AssertEqual(t, connect.CodeNotFound, connect.CodeOf(err))

	// One that hangs is stopped, with all that is its plugin's.
	hangs := localPanel(ctx, t, deps.Panels, panelOf("guest-a", "hang"))
	hangs.until(realtime.PanelLive, "of "+pod)
	for _, v := range []*panelView{hangs, browser, client} {
		testza.AssertContains(t, v.ended().Error(), "plugin_data timed out after 1s", v.name)
	}
	testza.AssertNoError(t, api.Update(synthetic.GVRPods, 1))
	res = click(other.last, "guest-b", "label")
	testza.AssertEqual(t, services.ActionDone, res.Status, "another plugin goes on: %s", res.Message)
	other.until(realtime.PanelLive, "note: by "+pod+".")

	// Loaded anew it has forgotten everything, also when it was in the middle.
	testza.AssertNoError(t, deps.Plugin.ReloadPlugin("guest-a"))
	again := localPanel(ctx, t, deps.Panels, panelOf("guest-a", "pods"))
	again.until(realtime.PanelLive, "note: .")
	testza.AssertNoError(t, deps.Plugin.Functions().Invalidate("guest-b", "", nil))
	testza.AssertNoError(t, deps.Plugin.ReloadPlugin("guest-b"))
	other.until(realtime.PanelLive, "note: .")
}
