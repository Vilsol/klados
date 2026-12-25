package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"google.golang.org/protobuf/reflect/protoreflect"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
)

// Every status and refusal the service gives has its own value on the wire,
// and every value of the wire is given.
func TestRunAction_EveryAnswerIsTranslated(t *testing.T) {
	check := func(name string, enum protoreflect.EnumDescriptor, mapped []protoreflect.EnumNumber) {
		slices.Sort(mapped)
		var want []protoreflect.EnumNumber
		for i := 1; i < enum.Values().Len(); i++ {
			want = append(want, enum.Values().Get(i).Number())
		}
		testza.AssertEqual(t, want, mapped, name)
	}
	var statuses, refusals []protoreflect.EnumNumber
	for _, s := range actionStatuses {
		statuses = append(statuses, s.Number())
	}
	for _, r := range actionRefusals {
		refusals = append(refusals, r.Number())
	}
	check("status", kladosv1.PluginRunActionResponse_STATUS_OK.Descriptor(), statuses)
	check("refusal", kladosv1.PluginRunActionResponse_REFUSAL_INVALID.Descriptor(), refusals)

	res, err := actionResponse(services.ActionResult{Status: services.ActionFailed, FieldErrors: map[string]string{"who": "nobody"}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]string{"who": "nobody"}, res.GetFieldErrors())
}

func TestRunAction_WhatIsAskedIsTranslated(t *testing.T) {
	in := actionRequest(context.Background(), &kladosv1.PluginRunActionRequest{
		InvocationId: "i", Action: "0:bulk:a", After: "before",
		Row:  &kladosv1.PluginActionRow{Name: "web", Uid: "u", Version: 7},
		Rows: []*kladosv1.PluginActionRow{{Key: "a"}, {Namespace: "shop", Name: "b", Uid: "ub"}},
	})
	testza.AssertEqual(t, services.ActionRequest{
		Invocation: "i", Action: "0:bulk:a", After: "before", Client: in.Client,
		Row:  &services.ActionRow{Name: "web", UID: "u", Version: 7},
		Rows: []services.ActionRow{{Key: "a"}, {Namespace: "shop", Name: "b", UID: "ub"}},
	}, in)
}

type onePanel struct {
	services.ShownPanel
	in *ui.Bindings
}

func (p onePanel) Shown(rev uint64) (services.ShownPanel, bool) {
	p.Live = p
	return p.ShownPanel, rev == 7
}
func (p onePanel) Now() (*ui.Bindings, bool) { return p.in, true }
func (p onePanel) Refresh([]string)          {}
func (p onePanel) Row(context.Context, string, services.ActionRow) (ui.Row, bool, error) {
	return ui.Row{}, false, nil
}

const actionPlugin = `{"schemaVersion":1,"name":"action-test","version":"1.0.0","displayName":"Action test","minHostVersion":"1.0.0",
"permissions":{"resources":[{"group":"","version":"v1","resource":"pods","verbs":["get","patch"]}]},"extensions":{"ui":["ui"]}}`

const actionTemplate = `schema: ui/1.0
slot: detailTab
id: tab
label: Tab
gvr: core.v1.pods
blocks:
  - actions:
      - {label: Name, copy: metadata.name}
      - {label: Pause, confirm: "Pause ${metadata.name}?", patch: {body: "{'spec': {'paused': true}}", undo: {body: "{'spec': {'paused': null}}"}}}
      - {label: Touch, patch: {body: "{'metadata': {}}"}, confirm: "Touch ${metadata.name}?"}
      - {label: Ask, copy: metadata.name, confirm: "Copy ${metadata.name}?"}
`

// RunAction over the wire: an answer with what to do, a refusal that is no
// RPC error, and read-only mode decided by what the action does.
func TestRunAction_OverTheWire(t *testing.T) {
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "action-test")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o755))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(actionPlugin), 0o644))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(actionTemplate), 0o644))
	p := newTwoProds(t)
	ctx := context.Background()
	_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)

	plugins := p.srv.deps.Plugin.ListPlugins()
	i := slices.IndexFunc(plugins, func(i plugin.PluginInfo) bool { return i.Name == "action-test" })
	testza.AssertTrue(t, i >= 0)
	ns, name := p.apiB.Namespace(synthetic.GVRPods, 0), p.apiB.Name(synthetic.GVRPods, 0)
	got, err := p.c.resource.GetResource(ctx, &kladosv1.GetResourceRequest{Context: p.second, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
	testza.AssertNoError(t, err)
	var pod map[string]any
	testza.AssertNoError(t, json.Unmarshal(got.GetResultJson(), &pod))
	uid := pod["metadata"].(map[string]any)["uid"].(string)
	in := &ui.Bindings{Object: pod, Host: ui.Host{ClusterID: p.second, Now: time.Now()}}
	p.srv.deps.Plugin.SetActionPanels(onePanel{in: in, ShownPanel: services.ShownPanel{
		Request:   realtime.PanelRequest{Plugin: "action-test", Slot: "detailTab", TemplateID: "tab", Context: p.second, Target: &realtime.PanelTarget{GVR: synthetic.GVRPods, Namespace: ns, Name: name}},
		TargetUID: uid,
		Template:  plugins[i].UI.Template("detailTab", "tab"),
		Then:      in,
	}})
	send := func(id, action string, change func(*kladosv1.PluginRunActionRequest)) *kladosv1.PluginRunActionResponse {
		t.Helper()
		req := &kladosv1.PluginRunActionRequest{
			InvocationId: "invocation-over-wire-" + id, Action: action,
			Panel: &kladosv1.PluginPanelState{PluginName: "action-test", Slot: "detailTab", TemplateId: "tab", Context: p.second, Revision: 7, TargetUid: uid},
		}
		change(req)
		res, err := p.c.plugin.RunAction(ctx, req)
		testza.AssertNoError(t, err)
		return res
	}
	run := func(id, action string) *kladosv1.PluginRunActionResponse {
		return send(id, action, func(*kladosv1.PluginRunActionRequest) {})
	}
	res := run("1", "0:name")
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_OK, res.GetStatus(), res.GetMessage())
	testza.AssertEqual(t, `{"kind":"copy","text":"`+name+`"}`, string(res.GetPerformJson()))
	testza.AssertEqual(t, `{"toast":"Copied"}`, string(res.GetSuccessJson()))

	res = run("2", "0:gone")
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_REFUSED, res.GetStatus())
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_REFUSAL_GONE, res.GetRefusal())

	res = run("6", "0:ask")
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_CONFIRM, res.GetStatus(), res.GetMessage())
	var question services.ActionConfirmation
	testza.AssertNoError(t, json.Unmarshal(res.GetConfirmationJson(), &question))
	testza.AssertEqual(t, "Copy "+name+"?", question.PluginTexts.Title)
	res = send("6", "0:ask", func(r *kladosv1.PluginRunActionRequest) { r.Confirms = question.ID })
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_OK, res.GetStatus(), res.GetMessage())

	// The row's version gets there: without one it is refused for that.
	for version, why := range map[uint64]string{0: "its version", 9: "for a row"} {
		res = send("7", "0:name", func(r *kladosv1.PluginRunActionRequest) {
			r.Row = &kladosv1.PluginActionRow{Name: "x", Uid: "y", Version: version}
		})
		testza.AssertContains(t, res.GetMessage(), why)
	}

	// A write: the question, what it would change, the write, its undo and what
	// is remembered of them.
	paused := func() any {
		t.Helper()
		got, err := p.c.resource.GetResource(ctx, &kladosv1.GetResourceRequest{Context: p.second, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
		testza.AssertNoError(t, err)
		var o map[string]any
		testza.AssertNoError(t, json.Unmarshal(got.GetResultJson(), &o))
		return o["spec"].(map[string]any)["paused"]
	}
	res = run("3", "0:pause")
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_CONFIRM, res.GetStatus(), res.GetMessage())
	testza.AssertNoError(t, json.Unmarshal(res.GetConfirmationJson(), &question))
	testza.AssertEqual(t, "offer", question.Preview)
	agree := &kladosv1.PluginRunActionRequest{
		InvocationId: "invocation-over-wire-3", Action: "0:pause", Confirms: question.ID,
		Panel: &kladosv1.PluginPanelState{PluginName: "action-test", Slot: "detailTab", TemplateId: "tab", Context: p.second, Revision: 7, TargetUid: uid},
	}
	res, err = p.c.plugin.PreviewAction(ctx, agree)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"outcome":"checked","changes":[{"path":"spec.paused","op":"add","after":"true"}]}`, string(res.GetPreviewJson()), res.GetMessage())
	testza.AssertEqual(t, 0, len(res.GetSuccessJson()))
	testza.AssertNil(t, paused())
	res, err = p.c.plugin.RunAction(ctx, agree)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_OK, res.GetStatus(), res.GetMessage())
	testza.AssertEqual(t, uint32(10), res.GetUndoSeconds())
	testza.AssertEqual(t, true, paused())
	res, err = p.c.plugin.RunAction(ctx, &kladosv1.PluginRunActionRequest{InvocationId: "invocation-over-wire-8", Undoes: "invocation-over-wire-3"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_OK, res.GetStatus(), res.GetMessage())
	testza.AssertNil(t, paused())

	_, err = p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":true}`)})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_REFUSAL_READ_ONLY, run("4", "0:touch").GetRefusal())
	testza.AssertEqual(t, kladosv1.PluginRunActionResponse_STATUS_OK, run("5", "0:name").GetStatus())
}
