package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const annotatorTab = `schema: ui/1.0
slot: detailTab
id: taints
label: Taints
gvr: core.v1.nodes
blocks:
  - text: "${metadata.name}: ${size(spec.?taints.orValue([]))} taints, the plugin counts ${plugins.nodeAnnotator.taintCount}"
  - text: "unit ${host.settings.?unit.orValue('none')} on ${host.cluster.version}"
  - actions:
      - {id: summary, label: Copy, copy: "metadata.name + ' ' + string(plugins.nodeAnnotator.taintCount)"}
`

// installAnnotator builds the node-annotator example and puts it, with a
// template and a command report, into a fresh plugins directory.
func installAnnotator(t *testing.T, template string) {
	t.Helper()
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	example := filepath.Join("..", "..", "examples", "plugin-node-annotator")
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "node-annotator")
	testza.AssertNoError(t, os.CopyFS(filepath.Join(dir, "descriptors"), os.DirFS(filepath.Join(example, "descriptors"))))
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(template), 0o600))
	manifest, err := os.ReadFile(filepath.Join(example, "manifest.json"))
	testza.AssertNoError(t, err)
	var m map[string]any
	testza.AssertNoError(t, json.Unmarshal(manifest, &m))
	extensions := m["extensions"].(map[string]any)
	m["extensions"] = map[string]any{"ui": []string{"ui/"}, "enrichers": extensions["enrichers"], "descriptors": extensions["descriptors"],
		"commands": []any{map[string]any{"id": "report", "label": "Report"}}}
	resources := m["permissions"].(map[string]any)["resources"].([]any)
	m["permissions"].(map[string]any)["resources"] = append(resources, map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []string{"get", "list", "watch"}})
	manifest, err = json.Marshal(m)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o600))

	module := extensions["enrichers"].(map[string]any)["wasm"].(string)
	build := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dir, module), ".")
	build.Dir = example
	build.Env = append(slices.Clone(userEnv), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	out, err := build.CombinedOutput()
	testza.AssertNoError(t, err, string(out))
}

const podTab = `schema: ui/1.0
slot: detailTab
id: pod
label: Pod
gvr: core.v1.pods
blocks:
  - text: "${metadata.uid}"
  - actions:
      - {id: name, label: Copy, copy: metadata.name}
      - {id: ask, label: Copy, copy: metadata.name, confirm: "Copy it?"}
  - table:
      view: {gvr: core.v1.pods}
      columns: [{label: Name, value: {text: metadata.name}}]
      rowActions:
        - {id: name, label: Copy, copy: row.metadata.name}
        - {id: report, label: Report, command: report, mutates: false, args: {phase: row.status.phase}}
`

// tainter serves a synthetic cluster whose nodes, once taint is set, have two
// taints: the synthetic nodes never change but for their version.
type tainter struct {
	http.Handler
	taint atomic.Bool
}

func (h *tainter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Header.Del("Accept-Encoding")
	h.Handler.ServeHTTP(taintingWriter{w, h}, r)
}

type taintingWriter struct {
	http.ResponseWriter
	h *tainter
}

func (w taintingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w taintingWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w taintingWriter) Write(b []byte) (int, error) {
	out := b
	if w.h.taint.Load() {
		out = bytes.ReplaceAll(b, []byte(`"spec":{"podCIDR"`), []byte(`"spec":{"taints":[{"key":"a","effect":"NoSchedule"},{"key":"b","effect":"NoSchedule"}],"podCIDR"`))
	}
	_, err := w.ResponseWriter.Write(out)
	return len(b), err
}

// panelView is what one consumer is shown of a panel.
type panelView struct {
	t    *testing.T
	name string
	next func() realtime.PanelState
	last realtime.PanelState
	// input puts values into a form in this window.
	input func(in realtime.PanelInput)
}

// until takes states until one is as wanted: its status, and its model holds
// text.
func (v *panelView) until(status realtime.PanelStatus, text string) realtime.PanelState {
	v.t.Helper()
	defer func() {
		if v.t.Failed() {
			v.t.Logf("%s: waited for %q, last had status %d %q and model %s", v.name, text, v.last.Status, v.last.Message, v.last.Model)
		}
	}()
	for v.last.Status != status || !strings.Contains(string(v.last.Model), text) {
		v.last = v.next()
		if v.last.Ended != nil {
			v.t.Fatalf("%s: the panel ended: %v", v.name, v.last.Ended)
		}
	}
	return v.last
}

// sessionPanel opens req over the server's WebSocket, as a browser does.
func sessionPanel(ctx context.Context, t *testing.T, srv *Server, req realtime.PanelRequest) *panelView {
	t.Helper()
	tr := transport.NewClientTransport(fmt.Sprintf("ws://127.0.0.1:%d%s", srv.Port(), transport.Path), nil,
		http.Header{"Cookie": {tokenCookie(srv)}, "Origin": {devOrigin}})
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr)).Session(ctx)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	for _, m := range []*kladosv1.ClientMessage{
		{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}},
		{Msg: &kladosv1.ClientMessage_OpenPanel{OpenPanel: &kladosv1.OpenPanel{
			PanelId: 1, Plugin: req.Plugin, Slot: req.Slot, TemplateId: req.TemplateID, Context: req.Context,
			Target: &kladosv1.PanelTarget{Gvr: req.Target.GVR, Namespace: req.Target.Namespace, Name: req.Target.Name}, Caps: &kladosv1.RendererCaps{Model: req.Caps.Model},
		}}},
	} {
		testza.AssertNoError(t, stream.Send(m))
	}
	input := func(in realtime.PanelInput) {
		var values []byte
		if in.Values != nil {
			var err error
			values, err = json.Marshal(in.Values)
			testza.AssertNoError(t, err)
		}
		for more := true; more; {
			part := values[:min(len(values), 1<<19)]
			values = values[len(part):]
			more = len(values) > 0
			testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdatePanelInput{UpdatePanelInput: &kladosv1.UpdatePanelInput{
				PanelId: 1, Form: in.Form, InputRev: in.Rev, ValuesJson: part, More: more,
			}}}))
		}
	}
	return &panelView{t: t, name: "session", input: input, next: func() realtime.PanelState {
		for {
			msg, err := stream.Receive()
			if err != nil {
				t.Fatalf("session: %v", err)
			}
			if msg.GetPing() != nil {
				testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Pong{Pong: &kladosv1.Pong{PingSeq: msg.GetSeq()}}}))
			}
			if e := msg.GetSubError(); e != nil {
				return realtime.PanelState{Ended: realtime.Errorf(realtime.ErrorCode(e.GetCode()), "%s", e.GetMessage())}
			}
			if s := msg.GetPanelState(); s != nil {
				testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: msg.GetSeq()}}}))
				return realtime.PanelState{Revision: s.GetRevision(), Status: realtime.PanelStatus(s.GetStatus()), Message: s.GetMessage(), Model: s.GetModelJson(), TargetUID: s.GetTargetUid()}
			}
		}
	}}
}

// localPanel opens req in process, as the native client does; the test's
// goroutine is the UI's.
func localPanel(ctx context.Context, t *testing.T, panels realtime.Panels, req realtime.PanelRequest) *panelView {
	t.Helper()
	ui := make(chan func(), 100)
	local := panel.NewLocal(ctx, panels, func(fn func()) { ui <- fn })
	t.Cleanup(local.Close)
	var got []realtime.PanelState
	p := local.Open(ctx, req, func(st realtime.PanelState) { got = append(got, st) })
	return &panelView{t: t, name: "in process", input: p.SetInput, next: func() realtime.PanelState {
		for len(got) == 0 {
			select {
			case fn := <-ui:
				fn()
			case <-ctx.Done():
				t.Fatal("in process: waited in vain")
			}
		}
		st := got[0]
		got = got[1:]
		return st
	}}
}

// A plugin's template on a detail tab follows its object and its plugin's
// output, for a browser and for a client in this process at the same time, and
// lives through an outage of the cluster.
func TestPanelEndToEnd(t *testing.T) {
	// It turns read-only on, which no other test should find.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	installAnnotator(t, annotatorTab)
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRNodes: 3, synthetic.GVRPods: 3}, Namespaces: 1, History: 1024})
	served := &tainter{Handler: api.Handler()}
	net := clustertest.Serve(t, served)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": net.URL()}))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	// Compiling the module may take longer than klados waits for it.
	realtimetest.Eventually(t, "the plugin runs", func() bool {
		return deps.Plugin.ListPlugins()[0].Status == string(plugin.StatusActive)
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

	node := api.Name(synthetic.GVRNodes, 1)
	req := realtime.PanelRequest{
		Plugin: "node-annotator", Slot: "detailTab", TemplateID: "taints", Context: id,
		Target: &realtime.PanelTarget{GVR: synthetic.GVRNodes, Name: node}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	views := []*panelView{sessionPanel(ctx, t, srv, req), localPanel(ctx, t, deps.Panels, req)}
	both := func(status realtime.PanelStatus, text string) realtime.PanelState {
		t.Helper()
		a, b := views[0].until(status, text), views[1].until(status, text)
		testza.AssertEqual(t, string(a.Model), string(b.Model))
		testza.AssertEqual(t, a.TargetUID, b.TargetUID)
		return a
	}
	st := both(realtime.PanelLive, node+": 0 taints, the plugin counts 0")
	testza.AssertEqual(t, api.UID(synthetic.GVRNodes, 1), st.TargetUID)
	testza.AssertEqual(t, uint64(1), deps.panels.Stats().Panels, "one evaluation for both")
	// An action chosen from this state, and later from one that is out of date.
	click := func(invocation string) services.ActionResult {
		return deps.Plugin.RunAction(ctx, services.ActionRequest{
			Invocation: invocation, Plugin: req.Plugin, Slot: req.Slot, Template: req.TemplateID, Context: id,
			Revision: st.Revision, TargetUID: st.TargetUID, Action: "2:summary",
		})
	}
	res := click("invocation-number-1")
	if res.Status != services.ActionDone {
		t.Fatalf("the action: %+v", res)
	}
	testza.AssertEqual(t, node+" 0", res.Perform.Text)

	// The object, and what the plugin's module makes of it.
	served.taint.Store(true)
	testza.AssertNoError(t, api.Update(synthetic.GVRNodes, 1))
	both(realtime.PanelLive, node+": 2 taints, the plugin counts 2")
	res = click("invocation-number-2")
	testza.AssertEqual(t, services.RefusedChanged, res.Refusal, res.Message)

	testza.AssertNoError(t, deps.Plugin.SetPluginStorageKey("node-annotator", "settings", `{"unit":"GiB"}`))
	both(realtime.PanelLive, "unit GiB on v1.")

	testza.AssertNoError(t, cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	both(realtime.PanelLive, `"readOnly":{"cluster":"prod"`)

	net.Refuse()
	testza.AssertContains(t, both(realtime.PanelStale, "2 taints").Message, `cluster "prod" is unreachable`)
	net.Restore()
	both(realtime.PanelLive, "2 taints")

	// The plugin loaded anew: its panels go on.
	testza.AssertNoError(t, deps.Plugin.ReloadPlugin("node-annotator"))
	views[0].last, views[1].last = realtime.PanelState{}, realtime.PanelState{}
	both(realtime.PanelLive, "the plugin counts 2")

	testza.AssertNoError(t, api.Delete(synthetic.GVRNodes, 1))
	testza.AssertContains(t, both(realtime.PanelError, "").Message, node+" does not exist")

	testza.AssertNoError(t, mgr.Disconnect(id))
	for _, v := range views {
		for v.last.Ended == nil {
			v.last = v.next()
		}
		testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(v.last.Ended), v.name)
	}
}

// What a click names is the object it was drawn for: a pod that was deleted and
// created anew under the same name, between the state shown and the click or
// between a question and its answer, is another one. So is a row.
func TestActionOnAnObjectThatWasReplaced(t *testing.T) {
	installAnnotator(t, podTab)
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1, History: 1024})
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": clustertest.Serve(t, api.Handler()).URL()}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := Bootstrap(ctx, NewHub(ctx), cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	realtimetest.Eventually(t, "the plugin runs", func() bool {
		return deps.Plugin.ListPlugins()[0].Status == string(plugin.StatusActive)
	})
	mgr := deps.App.ClusterManager()
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	_, err = mgr.DiscoverResources(id)
	testza.AssertNoError(t, err)

	name, ns := api.Name(synthetic.GVRPods, 1), api.Namespace(synthetic.GVRPods, 1)
	req := realtime.PanelRequest{
		Plugin: "node-annotator", Slot: "detailTab", TemplateID: "pod", Context: id,
		Target: &realtime.PanelTarget{GVR: synthetic.GVRPods, Namespace: ns, Name: name}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	win := localPanel(ctx, t, deps.Panels, req)
	view, release, err := deps.Realtime.Views.Acquire(ctx, realtime.Query{Scope: realtime.Scope{Context: id, GVR: synthetic.GVRPods}})
	testza.AssertNoError(t, err)
	defer release()
	shown := func() (realtime.PanelState, services.ActionRow) {
		uid := api.UID(synthetic.GVRPods, 1)
		st := win.until(realtime.PanelLive, uid)
		testza.AssertEqual(t, uid, st.TargetUID)
		realtimetest.Eventually(t, "the table has the pod", func() bool { return view.Get(uid) != nil })
		return st, services.ActionRow{Namespace: ns, Name: name, UID: uid, Version: view.Get(uid).Version}
	}
	clicks := 0
	click := func(st realtime.PanelState, action string, row *services.ActionRow) services.ActionRequest {
		clicks++
		return services.ActionRequest{
			Invocation: fmt.Sprintf("invocation-number-%d", clicks), Plugin: req.Plugin, Slot: req.Slot, Template: req.TemplateID, Context: id,
			Revision: st.Revision, TargetUID: st.TargetUID, Action: action, Row: row,
		}
	}
	answer := func(r services.ActionRequest) services.ActionResult { return deps.Plugin.RunAction(ctx, r) }

	st, row := shown()
	testza.AssertEqual(t, services.ActionDone, answer(click(st, "1:name", nil)).Status)
	testza.AssertEqual(t, services.ActionDone, answer(click(st, "2:row:name", &row)).Status)
	question := click(st, "1:ask", nil)
	asked := answer(question)
	testza.AssertEqual(t, services.ActionConfirm, asked.Status, asked.Message)
	question.Confirms = asked.Confirmation.ID

	// The row changed, and the click is on what it was.
	report := click(st, "2:row:report", &row)
	testza.AssertNoError(t, api.Update(synthetic.GVRPods, 1))
	realtimetest.Eventually(t, "the table has the change", func() bool { return view.Get(row.UID).Version != row.Version })
	res := answer(report)
	testza.AssertEqual(t, services.RefusedChanged, res.Refusal, res.Message)

	testza.AssertNoError(t, api.Delete(synthetic.GVRPods, 1))
	testza.AssertNoError(t, api.Create(synthetic.GVRPods, 1))
	again, next := shown()
	testza.AssertNotEqual(t, st.TargetUID, again.TargetUID)
	for what, r := range map[string]services.ActionRequest{
		"the state it was drawn in":     click(st, "1:name", nil),
		"the old object, the new state": func() services.ActionRequest { r := click(again, "1:name", nil); r.TargetUID = st.TargetUID; return r }(),
		"its row":                       click(again, "2:row:name", &row),
		"the answer to a question":      question,
	} {
		res := answer(r)
		testza.AssertEqual(t, services.RefusedObject, res.Refusal, what+": "+res.Message)
	}
	testza.AssertEqual(t, services.ActionDone, answer(click(again, "1:name", nil)).Status)
	testza.AssertEqual(t, services.ActionDone, answer(click(again, "2:row:name", &next)).Status)
}
