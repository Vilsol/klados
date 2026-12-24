package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const formManifest = `{
  "schemaVersion": 1, "name": "panel-test", "version": "1.0.0", "displayName": "Panel Test", "minHostVersion": "0.1.0",
  "permissions": {"resources": [{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "patch"]}]},
  "extensions": {"ui": ["ui/"]}
}`

const formTab = `schema: ui/1.0
slot: detailTab
id: edit
label: Edit
gvr: core.v1.nodes
blocks:
  - form:
      id: edit
      inputs:
        - {id: scope, label: Scope, type: select, options: [all, some], default: "'all'"}
        - {id: names, label: Names, type: stringList, when: "input.scope == 'some'", required: true}
        - {id: taint, label: Taint, type: select, options: "spec.?taints.orValue([]).map(t, t.key)"}
        - {id: note, label: Note, type: textarea, maxLength: 3000000}
        - {id: token, label: Token, type: text, sensitive: true, validate: [{rule: "input.token.startsWith('t-')", message: Not a token}]}
      submit: {label: Apply, patch: {body: "{'metadata': {'annotations': {'note': input.note, 'names': input.names}}}"}}
`

func installForm(t *testing.T, template string) {
	t.Helper()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "panel-test")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(formManifest), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "edit.yaml"), []byte(template), 0o600))
}

// formOf is the form of a state's model.
func formOf(t *testing.T, st realtime.PanelState) *ui.Block {
	t.Helper()
	var m struct{ Blocks []*ui.Block }
	testza.AssertNoError(t, json.Unmarshal(st.Model, &m))
	return m.Blocks[0]
}

func fieldOf(t *testing.T, st realtime.PanelState, id string) *ui.FormInput {
	t.Helper()
	for _, in := range formOf(t, st).Inputs {
		if in.ID == id {
			return in
		}
	}
	return nil
}

// A form in a browser and one in this process at the same time: the host
// answers what each user types, and nothing that happens to the cluster, the
// object or the plugin meanwhile takes it from them. (TestInputOutlivesTheObject
// has the object that goes away.)
func TestFormEndToEnd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	installForm(t, formTab)
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRNodes: 3, synthetic.GVRPods: 1}, Namespaces: 1, History: 1024})
	served := &tainter{Handler: api.Handler()}
	net := clustertest.Serve(t, served)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": net.URL()}))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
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

	req := realtime.PanelRequest{
		Plugin: "panel-test", Slot: "detailTab", TemplateID: "edit", Context: id,
		Target: &realtime.PanelTarget{GVR: synthetic.GVRNodes, Name: api.Name(synthetic.GVRNodes, 1)}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	views := []*panelView{sessionPanel(ctx, t, srv, req), localPanel(ctx, t, deps.Panels, req)}
	rev := uint32(0)
	// each has every window put its own values in, and waits for the answers.
	each := func(status realtime.PanelStatus, values func(who string) map[string]any, check func(who string, st realtime.PanelState)) {
		t.Helper()
		if values != nil {
			rev++
			for _, v := range views {
				v.input(realtime.PanelInput{Form: "edit", Rev: rev, Values: values(v.name)})
			}
		}
		for _, v := range views {
			check(v.name, v.until(status, fmt.Sprintf(`"inputRev":%d`, rev)))
		}
	}
	each(realtime.PanelLive, nil, func(_ string, st realtime.PanelState) {
		testza.AssertEqual(t, "all", fieldOf(t, st, "scope").Value)
		testza.AssertNil(t, fieldOf(t, st, "names"))
	})
	testza.AssertEqual(t, uint64(1), deps.panels.Stats().Panels)

	// What is typed decides which fields there are, and is checked.
	secret := "hunter2"
	each(realtime.PanelLive, func(who string) map[string]any {
		return map[string]any{"scope": "some", "note": "typed " + who, "taint": "a", "token": secret}
	}, func(who string, st realtime.PanelState) {
		testza.AssertEqual(t, "This field is required.", fieldOf(t, st, "names").Error)
		testza.AssertEqual(t, "“a” is no longer available. Choose again.", fieldOf(t, st, "taint").Error)
		testza.AssertEqual(t, "Not a token", fieldOf(t, st, "token").Error)
		testza.AssertEqual(t, "typed "+who, fieldOf(t, st, "note").Value)
		testza.AssertNotContains(t, string(st.Model), secret)
	})
	testza.AssertEqual(t, uint64(2), deps.panels.Stats().Panels)
	// The object's options come, for what was typed before.
	served.taint.Store(true)
	testza.AssertNoError(t, api.Update(synthetic.GVRNodes, 1))
	for _, v := range views {
		st := v.until(realtime.PanelLive, `{"value":"b"}`)
		testza.AssertEqual(t, "", fieldOf(t, st, "taint").Error)
	}

	// The cluster is away: typing goes on.
	net.Refuse()
	each(realtime.PanelStale, func(string) map[string]any { return map[string]any{"names": []any{"n1"}} }, func(_ string, st realtime.PanelState) {
		testza.AssertEqual(t, "", fieldOf(t, st, "names").Error)
	})
	net.Restore()
	typed := func(who string, st realtime.PanelState) {
		t.Helper()
		testza.AssertEqual(t, "typed "+who, fieldOf(t, st, "note").Value)
		testza.AssertEqual(t, []any{"n1"}, fieldOf(t, st, "names").Value)
		testza.AssertEqual(t, "Not a token", fieldOf(t, st, "token").Error)
	}
	each(realtime.PanelLive, nil, typed)

	// So it does on a cluster that was made read-only, where nothing can be sent.
	setReadOnly := func(on bool) {
		testza.AssertNoError(t, cfg.Update(func(c *config.Config) { c.ReadOnly = on }))
		for _, v := range views {
			for (formOf(t, v.last).ReadOnly != nil) != on {
				v.last = v.next()
			}
		}
	}
	setReadOnly(true)
	each(realtime.PanelLive, func(string) map[string]any { return map[string]any{} }, typed)
	setReadOnly(false)
	each(realtime.PanelLive, nil, typed)

	// A text of 2 MB, which no message holds, comes whole; it is not sent back.
	each(realtime.PanelLive, func(string) map[string]any { return map[string]any{"note": strings.Repeat("é", 1_000_000)} }, func(who string, st realtime.PanelState) {
		testza.AssertNil(t, fieldOf(t, st, "note").Value)
		testza.AssertEqual(t, "", fieldOf(t, st, "note").Error)
		shown, ok := deps.panels.Shown(st.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, 2_000_000, len(shown.Then.Forms["edit"].Values["note"].(string)))
		testza.AssertNil(t, shown.Then.Forms["edit"].Values["token"])
	})
	each(realtime.PanelLive, func(who string) map[string]any { return map[string]any{"note": "typed " + who} }, typed)

	// The submit is checked over the newest inputs, whatever a client sends with it.
	submit := func(values string) services.ActionResult {
		t.Helper()
		st := views[0].last
		return deps.Plugin.RunAction(ctx, services.ActionRequest{
			Invocation: fmt.Sprintf("form-e2e-%08d", len(values)), Plugin: req.Plugin, Slot: req.Slot, Template: req.TemplateID, Context: id,
			Revision: st.Revision, TargetUID: st.TargetUID, Action: "0:submit:apply", Input: []byte(values),
		})
	}
	res := submit(`{"scope": "some", "names": [], "taint": "c", "note": "n", "token": "hunter2"}`)
	testza.AssertEqual(t, services.RefusedInput, res.Refusal, res.Message)
	testza.AssertEqual(t, map[string]string{
		"names": "This field is required.", "taint": "“c” is no longer available. Choose again.", "token": "Not a token",
	}, res.FieldErrors)
	res = submit(`{"scope": "all", "names": ["smuggled"], "taint": "a", "note": "n", "token": "t-1"}`)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)

	// The plugin comes back with another form: what it still has is as typed. klados
	// may load it once more by itself, as its files changed.
	installForm(t, strings.Replace(formTab, "- {id: scope, label: Scope, type: select, options: [all, some], default: \"'all'\"}", "- {id: scope, label: What, type: text}", 1))
	testza.AssertNoError(t, deps.Plugin.ReloadPlugin("panel-test"))
	for _, v := range views {
		v.until(realtime.PanelLive, `"label":"What"`)
		// The first state of the new form may be from before it has what was typed, as
		// its inputRev says; the clients pass over it.
		st := v.until(realtime.PanelLive, fmt.Sprintf(`"inputRev":%d`, rev))
		testza.AssertEqual(t, int(rev), *formOf(t, st).InputRev)
		testza.AssertEqual(t, "some", fieldOf(t, st, "scope").Value)
		typed(v.name, st)
	}

	// The window closed the form: its secret is gone, the rest is there for one
	// that is drawn anew.
	each(realtime.PanelLive, func(string) map[string]any { return nil }, func(who string, st realtime.PanelState) {
		testza.AssertEqual(t, "typed "+who, fieldOf(t, st, "note").Value)
	})
}
