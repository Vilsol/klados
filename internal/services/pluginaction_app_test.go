package services

import (
	"testing"
	"testing/fstest"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
)

// asApp makes the plugin's templates klados' own, which may delete pods and open
// port-forwards.
func asApp(d *door, templates map[string]string) {
	files := fstest.MapFS{}
	for name, body := range templates {
		files[name+".yaml"] = &fstest.MapFile{Data: []byte(body)}
	}
	d.svc.app = appTemplates{
		ui:     ui.Load(ui.Input{App: files}),
		allows: func(gvr, verb string) bool { return verb == "get" || verb == "delete" && gvr == podsGVR },
		opens:  func(panel string) bool { return panel == "portForward" },
	}
	for _, p := range d.svc.app.ui.Problems {
		d.t.Fatal(p)
	}
}

func (d *door) openApp(action string, obj map[string]any) ActionRequest {
	req := d.open("detailTab", "tab", action, obj)
	f := d.panels.shown[d.revs]
	f.req.Plugin, req.Plugin, f.template = ui.App, ui.App, d.svc.app.ui.Template("detailTab", "tab")
	return req
}

const appActions = `- {label: Forward, openPanel: portForward, port: "8000 + 80"}
- {label: Logs, openPanel: logs}
- {label: Delete, delete: {}}
- {label: Patch, patch: {body: "{'spec': {'a': 1}}"}}`

// klados' own templates pass the checks of plugins, and are asked about like
// theirs. What they may do is the list in the binary.
func TestRunAction_KladosOwnTemplates(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	asApp(d, tabWith(appActions))
	web := pod("web", "u1", nil)

	res := d.run(d.openApp("0:forward", web))
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, []any{"portForward", 8080, "web", podsGVR}, []any{res.Perform.Panel, res.Perform.Port, res.Perform.Target.Name, res.Perform.Target.GVR})
	assertRefused(t, RefusedPermission, d.run(d.openApp("0:logs", web)))
	assertRefused(t, RefusedPermission, d.run(d.openApp("0:patch", web)))

	var forward ActionRequest
	del := d.openApp("0:delete", web)
	res = d.run(del)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, ui.App, res.Confirmation.Plugin)
	testza.AssertLen(t, d.did, 0)
	testza.AssertEqual(t, ActionDone, d.confirm(del).Status)
	testza.AssertLen(t, d.did, 1)
	testza.AssertEqual(t, "klados", pluginManager(d.did[0].plugin))

	// A klados without plugins has them, too.
	d.svc.appService.ForceReadOnly()
	del, forward = d.openApp("0:delete", web), d.openApp("0:forward", web)
	d.svc.registry = nil
	testza.AssertEqual(t, ActionDone, d.run(forward).Status)
	assertRefused(t, RefusedReadOnly, d.run(del))
}

// No plugin's panel passes for klados' own, whichever way round it is asked.
func TestRunAction_NoPluginIsKlados(t *testing.T) {
	d := newDoor(t, tabWith("- {label: Delete, delete: {}}"))
	asApp(d, tabWith(appActions))
	web := pod("web", "u1", nil)

	req := d.open("detailTab", "tab", "0:delete", web)
	req.Plugin = ui.App
	assertRefused(t, RefusedInvalid, d.run(req))
	req = d.openApp("0:delete", web)
	req.Plugin = "pp"
	assertRefused(t, RefusedInvalid, d.run(req))
	// A plugin's template in a panel that says it is klados'.
	req = d.openApp("0:delete", web)
	d.panels.shown[d.revs].template = d.svc.registry.UI("pp").Template("detailTab", "tab")
	assertRefused(t, RefusedReloaded, d.run(req))
	testza.AssertLen(t, d.did, 0)
}

// The app's own panels are opened by RunAction, too, and only those that the
// manifest asks for.
func TestRunAction_OpenPanel(t *testing.T) {
	d := newDoor(t, tabWith("- {label: Forward, openPanel: portForward, port: \"80\", confirm: Really}\n- {label: Editor, openPanel: edit}"))
	web := pod("web", "u1", nil)
	req := d.open("detailTab", "tab", "0:forward", web)
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	res := d.confirm(req)
	testza.AssertEqual(t, []any{ActionDone, "portForward", 80}, []any{res.Status, res.Perform.Panel, res.Perform.Port}, res.Message)
	testza.AssertEqual(t, "edit", d.run(d.open("detailTab", "tab", "0:editor", web)).Perform.Panel)

	c := &checkedAction{plugin: "pp", manifest: d.svc.registry.GetLoadedPlugin("pp").Manifest, act: &ui.ResolvedAction{}}
	for _, panel := range []string{"logs", "terminal"} {
		c.act.Effect.Panel = panel
		testza.AssertNotNil(t, panelLimits(c), panel)
	}
}

func TestBuiltinTemplatesMayDoLittle(t *testing.T) {
	testza.AssertTrue(t, builtin.Allows(podsGVR, "list"))
	// patch is for labels and annotations (TestTemplatesDoWhatTheyMay).
	for _, verb := range []string{"create", "update", "delete"} {
		testza.AssertFalse(t, builtin.Allows(podsGVR, verb), verb)
	}
	testza.AssertFalse(t, builtin.Opens("edit"))
}

func TestPanelText(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	_ = d.open("detailTab", "tab", "0:suspend", pod("web", "u1", nil))
	d.panels.shown[d.revs].texts = map[string]string{"1": "the whole of it"}
	req := PanelTextRequest{Plugin: "pp", Slot: "detailTab", Template: "tab", Context: d.id, Revision: d.revs, Key: "1"}
	text, err := d.svc.PanelText(req)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "the whole of it", text)

	for name, change := range map[string]func(r *PanelTextRequest){
		"another text":     func(r *PanelTextRequest) { r.Key = "2" },
		"another state":    func(r *PanelTextRequest) { r.Revision++ },
		"another plugin":   func(r *PanelTextRequest) { r.Plugin = ui.App },
		"another template": func(r *PanelTextRequest) { r.Template = "other" },
		"another cluster":  func(r *PanelTextRequest) { r.Context = "k0" },
	} {
		other := req
		change(&other)
		_, err := d.svc.PanelText(other)
		testza.AssertNotNil(t, err, name)
	}
	_, err = (&PluginService{}).PanelText(req)
	testza.AssertNotNil(t, err)
}
