package inproc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	marker = `{"schemaVersion":1,"name":"marker","version":"0.1.0","displayName":"Marker","minHostVersion":"0.1.0",
	"permissions":{"resources":[{"group":"","version":"v1","resource":"pods","verbs":["get","list","watch","patch"]}]},"extensions":{"ui":["ui/"]}}`
	markerTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - text: "mark: ${metadata.?labels[?'mark'].orValue('none')}"
  - actions:
      - id: mark
        label: Mark
        patch: {body: "{'metadata': {'labels': {'mark': 'yes'}}}", undo: {body: "{'metadata': {'labels': {'mark': null}}}"}}
        confirm: {title: "Mark it?", preview: true}
`
)

// marked is a window with the plugin's panel on a pod. boot.Start loads no
// plugins yet, so the services are started as it does, but for that.
type marked struct {
	*panelview.Actions
	host   panelview.ActionHost
	b      *Backend
	loop   *uitest.Loop
	pod    realtime.ObjectRef
	state  realtime.PanelState
	model  *panelview.Model
	toasts []panelview.Toast
}

func openMarker(t *testing.T, readOnly bool) *marked {
	t.Helper()
	ctx := t.Context()
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "marker")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(marker), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(markerTab), 0o600))
	cfg, err := config.LoadDetached()
	testza.AssertNoError(t, err)
	sess, err := session.LoadNative()
	testza.AssertNoError(t, err)
	hub := server.NewHub(ctx)
	deps, err := server.Bootstrap(ctx, hub, cfg, sess, server.Capabilities{Mode: "desktop", ReadOnly: readOnly, NoOrphanScan: true})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	mgr := deps.App.ClusterManager()
	mgr.QuickMonitorForTest()

	api := m.Clusters["a"].API
	w := &marked{loop: uitest.NewLoop(), pod: realtime.ObjectRef{GVR: synthetic.GVRPods, Namespace: api.Namespace(synthetic.GVRPods, 0), Name: api.Name(synthetic.GVRPods, 0)}}
	w.b = New(&boot.Services{Deps: deps, Hub: hub, Settings: cfg, Session: sess, AllowsWrites: !readOnly}, w.loop.Post)
	t.Cleanup(w.b.Close)
	id := mgr.ListContexts()[0].ID
	w.pod.Context = string(id)
	up := false
	w.b.WatchContexts(ctx, func(list []cluster.KubeContext) { up = list[0].Status == cluster.StatusConnected })
	w.b.Connect(id)
	w.loop.Until(t, "the cluster", func() bool { return up })

	req := realtime.PanelRequest{
		Plugin: "marker", Slot: "detailTab", TemplateID: "mark", Context: string(id),
		Target: &realtime.PanelTarget{GVR: w.pod.GVR, Namespace: w.pod.Namespace, Name: w.pod.Name}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	local := panel.NewLocal(ctx, deps.Panels, w.loop.Post)
	t.Cleanup(local.Close)
	local.Open(ctx, req, func(st realtime.PanelState) {
		testza.AssertNoError(t, st.Ended)
		if w.state = st; len(st.Model) > 0 {
			m, err := panelview.Decode(st.Model)
			testza.AssertNoError(t, err)
			w.model = panelview.Share(w.model, m)
		}
	})
	w.host = panelview.NewHost(ctx, w.b, func() string {
		if w.b.ReadOnly(id) {
			return "read-only"
		}
		return ""
	}, func() (services.ActionRequest, bool) {
		return services.ActionRequest{
			Plugin: req.Plugin, Slot: req.Slot, Template: req.TemplateID, Context: req.Context, Revision: w.state.Revision, TargetUID: w.state.TargetUID,
		}, w.state.Revision != 0
	})
	w.Actions = panelview.NewActions(panelview.Window{
		Host: w.host, Tell: func(n panelview.Toast) { w.toasts = append(w.toasts, n) }, Changed: func() {},
		After: func(time.Duration, func()) func() { return func() {} },
	})
	w.reads(t, "mark: none")
	return w
}

// reads waits for a text of the panel.
func (w *marked) reads(t *testing.T, text string) {
	t.Helper()
	w.loop.Until(t, text, func() bool {
		if w.model == nil || len(w.model.Blocks) == 0 {
			return false
		}
		b, ok := w.model.Blocks[0].(*panelview.Block).V.(*model.BlockText)
		return ok && panelview.Or(b.Text, "") == text
	})
}

// yaml is the pod as its cluster has it; the synthetic one tells its watches
// nothing of what was written.
func (w *marked) yaml(t *testing.T) (text string) {
	t.Helper()
	w.b.ReadYAML(t.Context(), w.pod, false, func(y backend.YAML, err error) {
		testza.AssertNoError(t, err)
		text = y.Text
	})
	w.loop.Until(t, "the pod", func() bool { return text != "" })
	return text
}

func (w *marked) action() *model.Action {
	return &w.model.Blocks[1].(*panelview.Block).V.(*model.BlockActions).Actions[0]
}

// A click, the question, its preview, the write, and back again: over the services of klados and a synthetic cluster.
func TestRunAction_EndToEnd(t *testing.T) {
	w := openMarker(t, false)
	testza.AssertEqual(t, "", w.Off(w.action()))
	w.Run(w.action())
	w.loop.Until(t, "the question", func() bool { return w.Asking() != nil })
	q := w.Asking()
	testza.AssertEqual(t, "marker (Marker)", q.Plugin)
	testza.AssertContains(t, q.Facts()[1].Text, w.pod.Namespace+"/"+w.pod.Name)
	w.Opened(q)
	w.loop.Until(t, "the preview", func() bool { return !q.Asking })
	testza.AssertEqual(t, "", q.NoPreview)
	testza.AssertEqual(t, services.PreviewChecked, q.Changes.Outcome)
	testza.AssertEqual(t, "add", q.Changes.Changes[0].Op)
	w.Answer(q, true)
	w.loop.Until(t, "the outcome", func() bool { return len(w.toasts) > 0 })
	testza.AssertEqual(t, "ok", w.toasts[0].Tone, w.toasts[0].Text)
	testza.AssertEqual(t, "Undo", w.toasts[0].Button)
	testza.AssertContains(t, w.yaml(t), "mark: \"yes\"")

	w.toasts[0].Do()
	w.loop.Until(t, "the undo", func() bool { return len(w.toasts) > 1 })
	testza.AssertEqual(t, "ok", w.toasts[1].Tone, w.toasts[1].Text)
	testza.AssertNotContains(t, w.yaml(t), "mark:")
}

// The client was started without --allow-writes: nobody can click, and what
// asks all the same is refused.
func TestRunAction_ReadOnly(t *testing.T) {
	w := openMarker(t, true)
	testza.AssertNotEqual(t, "", w.Off(w.action()))
	w.Run(w.action())
	testza.AssertNil(t, w.Asking())
	req, _ := w.host.Shown()
	req.Invocation, req.Action = "0123456789abcdef", string(w.action().K)
	var got services.ActionResult
	w.host.Run(req, func(res services.ActionResult, _ error) { got = res })
	w.loop.Until(t, "the answer", func() bool { return got.Status != "" })
	testza.AssertEqual(t, services.RefusedReadOnly, got.Refusal, got.Message)
}
