package yamlview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  annotations:
    deployment.kubernetes.io/revision: "4"
    kubectl.kubernetes.io/last-applied-configuration: |
      {"apiVersion":"apps/v1","kind":"Deployment","metadata":{"annotations":{},"labels":{"app":"checkout"},"name":"checkout","namespace":"shop"},"spec":{"replicas":3,"selector":{"matchLabels":{"app":"checkout"}}}}
  creationTimestamp: "2026-11-02T08:14:51Z"
  generation: 9
  labels:
    app: checkout
    app.kubernetes.io/managed-by: Helm
  name: checkout
  namespace: shop
  resourceVersion: "1048213"
  uid: 5d0f3c1e-7f35-4f5e-9a57-3c0a1f0c2b11
spec:
  progressDeadlineSeconds: 600
  replicas: 3
  selector:
    matchLabels:
      app: checkout
  strategy:
    rollingUpdate:
      maxSurge: 25%
      maxUnavailable: 0
    type: RollingUpdate
  template:
    metadata:
      labels:
        app: checkout
    spec:
      containers:
        - args:
            - --port=8080
            - --log-level=info
          env:
            - name: GREETING
              value: "yes"
            - name: DATABASE_URL
              valueFrom:
                secretKeyRef:
                  key: url
                  name: checkout-db
          image: registry.example.com/shop/checkout:2.14.0
          imagePullPolicy: IfNotPresent
          name: app
          ports:
            - containerPort: 8080
              name: http
              protocol: TCP
          readinessProbe:
            failureThreshold: 3
            httpGet:
              path: /healthz
              port: http
            periodSeconds: 10
          resources:
            limits:
              memory: 512Mi
            requests:
              cpu: 100m
              memory: 256Mi
          securityContext:
            runAsNonRoot: true
      restartPolicy: Always
      terminationGracePeriodSeconds: 30
status:
  availableReplicas: 3
  conditions:
    - lastTransitionTime: "2026-11-02T08:15:20Z"
      message: Deployment has minimum availability.
      status: "True"
      type: Available
  observedGeneration: 9
  readyReplicas: 3
`

// script is a Backend that answers when the test says so.
type script struct {
	backend.Backend
	reads   []func(backend.YAML, error)
	managed []bool
	saves   []save
	follow  func(backend.Object)
	status  func(cluster.ConnectionStatus)
}

func (s *script) ReadYAML(ctx context.Context, _ realtime.ObjectRef, managed bool, fn func(backend.YAML, error)) {
	s.managed = append(s.managed, managed)
	s.reads = append(s.reads, func(y backend.YAML, err error) {
		if ctx.Err() == nil {
			fn(y, err)
		}
	})
}

func (s *script) SaveYAML(_ context.Context, _ realtime.ObjectRef, base backend.YAML, text string, _ bool, fn func(backend.YAML, error)) {
	s.saves = append(s.saves, save{base, text, fn})
}

type save struct {
	base   backend.YAML
	text   string
	answer func(backend.YAML, error)
}

func (s *script) WatchObject(_ context.Context, _ realtime.ObjectRef, fn func(backend.Object)) {
	s.follow = fn
}

func (s *script) Schema(context.Context, cluster.ContextID, backend.Kind, func(map[string]any, error)) {
}

func (s *script) WatchContexts(_ context.Context, fn func([]cluster.KubeContext)) {
	s.status = func(status cluster.ConnectionStatus) { fn([]cluster.KubeContext{{ID: "k1", Status: status}}) }
	s.status(cluster.StatusConnected)
}

func (s *script) sees(version string) {
	s.follow(backend.Object{Record: &realtime.Record{UID: "u", ResourceVersion: version}, Status: realtime.Status{State: realtime.StateLive}})
}

// answer gives the last read.
func (s *script) answer(text, version string, err error) {
	s.reads[len(s.reads)-1](backend.YAML{Text: text, UID: "u", ResourceVersion: version}, err)
}

type rig struct {
	testing.TB
	w    *gui.Window
	v    *View
	b    *script
	clip string
	// locked is what Options.Locked says; discard has what a yes to the
	// question runs.
	locked  string
	discard func()
}

func newRig(t testing.TB, width, height int) *rig {
	r := &rig{TB: t, b: &script{}}
	ctx, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, Timings: true, OnInit: func(w *gui.Window) {
		r.v = Open(ctx, w, r.b, realtime.ObjectRef{Context: "k1", GVR: "apps.v1.deployments", Namespace: "shop", Name: "checkout"}, Options{
			ID: "yaml:", Kind: "Deployment", Window: ctx, Locked: func() string { return r.locked },
			Discard: func(_ *gui.Window, then func()) { r.discard = then },
		})
		w.SetView(r.v.View)
	}})
	r.w.SetClipboardFn(func(s string) { r.clip = s })
	r.w.TestRender(nil)
	return r
}

func (r *rig) shows(text string) bool {
	r.w.FrameFn()
	r.w.TestRender(nil)
	for _, c := range r.w.Renderers() {
		if strings.Contains(c.Text, text) {
			return true
		}
	}
	return false
}

func (r *rig) click(id string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestClick(id))
	r.w.TestRender(nil)
}

func TestStates(t *testing.T) {
	r := newRig(t, 1000, 600)
	testza.AssertTrue(t, r.shows("Reading checkout from the cluster"))
	r.v.Focus(r.w)
	r.b.answer("", "", &cluster.UnavailableError{Cluster: "prod", Problem: cluster.Problem{Message: "timeout"}})
	testza.AssertTrue(t, r.shows("Cluster unreachable"))
	r.click("yaml::retry")
	testza.AssertTrue(t, r.shows("Reading checkout from the cluster"))
	r.b.answer("", "", apierrors.NewNotFound(schema.GroupResource{}, "checkout"))
	testza.AssertTrue(t, r.shows("checkout is not in the cluster."))
	r.click("yaml::retry")
	r.b.answer(deployment, "10", nil)
	testza.AssertTrue(t, r.shows("Deployment"))
	testza.AssertTrue(t, r.w.IsFocus("yaml::text"), "asked for before it was there")

	r.b.sees("11")
	testza.AssertTrue(t, r.shows("Changed since it was read at "))
	r.click("yaml::refresh")
	testza.AssertTrue(t, r.shows("Reading…"))
	r.b.answer(strings.Replace(deployment, "replicas: 3", "replicas: 5", 1), "11", nil)
	testza.AssertFalse(t, r.shows("Changed since"))
	testza.AssertTrue(t, r.shows("5"))

	r.b.follow(backend.Object{Status: realtime.Status{State: realtime.StateLive}})
	testza.AssertTrue(t, r.shows("Deleted from the cluster."))
	r.b.sees("11")
	r.b.status(cluster.StatusError)
	testza.AssertTrue(t, r.shows("Cluster unreachable. Read at "))
	r.b.status(cluster.StatusConnected)
	testza.AssertTrue(t, r.v.Shortcut(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyF5}, r.w))
	r.b.answer("", "", errors.New("forbidden"))
	testza.AssertTrue(t, r.shows("Could not read it again: forbidden"))
}

func TestToolbar(t *testing.T) {
	r := newRig(t, 1000, 600)
	r.b.answer(deployment, "10", nil)
	r.w.TestRender(nil)
	r.click("yaml::copy")
	testza.AssertEqual(t, deployment, r.clip)
	testza.AssertTrue(t, r.shows("Copied"))
	r.click("yaml::managed")
	testza.AssertEqual(t, []bool{false, true}, r.b.managed)
	r.b.answer(deployment, "10", nil)
	r.w.TestRender(nil)
	r.click("yaml::guides")
	testza.AssertFalse(t, r.v.text.Guides())
	r.click("yaml::wrap")
	testza.AssertTrue(t, r.v.text.Wrap())
}

// A search goes on in the text that comes with a refresh.
func TestRefresh_KeepsTheSearch(t *testing.T) {
	r := newRig(t, 1000, 600)
	r.b.answer(deployment, "10", nil)
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.v.Shortcut(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyF, Modifiers: gui.ModCtrl}, r.w))
	r.w.FrameFn()
	testza.AssertNoError(t, r.w.TestType("yaml::text:find", "replicas:"))
	s := r.v.Model.Session
	ready := func(n int) {
		t.Helper()
		for range 5000 {
			r.w.FrameFn()
			if s.Search.Ready(s.Doc.TextVersion()) && len(s.Search.Matches) == n {
				return
			}
			r.w.TestRender(nil)
		}
		t.Fatalf("%d matches, want %d", len(s.Search.Matches), n)
	}
	ready(3)
	r.v.Model.Refresh()
	r.b.answer(strings.Replace(deployment, "  readyReplicas: 3\n", "", 1), "11", nil)
	ready(2)
}

// The gallery: every state in both themes, once at the size of a pane and once
// for a screen of twice the density.
func TestScreenshots(t *testing.T) {
	dir := os.Getenv("NATIVE_SCREENSHOTS")
	if dir == "" {
		t.Skip("NATIVE_SCREENSHOTS is not set")
	}
	t.Cleanup(func() { gui.SetTheme(gui.ThemeDark) })
	for name, theme := range map[string]gui.Theme{"dark": gui.ThemeDark, "light": gui.ThemeLight} {
		gui.SetTheme(theme)
		for _, scale := range []float32{1, 2} {
			shoot := func(what string, height int, prepare func(r *rig)) {
				r := newRig(t, 1100, height)
				_, err := soft.NewRenderer(r.w, scale)
				testza.AssertNoError(t, err)
				if prepare != nil {
					prepare(r)
				}
				for range 5 {
					r.w.FrameFn()
					r.w.TestRender(nil)
				}
				file := "yaml-" + what + "-" + name + map[float32]string{1: "", 2: "@2x"}[scale] + ".png"
				testza.AssertNoError(t, soft.RenderToPNG(r.w, scale, filepath.Join(dir, file)))
				soft.Release(r.w)
			}
			read := func(r *rig) {
				r.b.answer(deployment, "10", nil)
				r.b.sees("10")
				r.w.FrameFn()
				r.w.TestRender(nil)
				testza.AssertNoError(t, r.w.TestFocus("yaml::text"))
				r.w.TestRender(nil)
			}
			s := func(r *rig) string { return r.v.Model.Session.Doc.Text().String() }
			shoot("loading", 320, nil)
			shoot("unreachable", 320, func(r *rig) {
				r.b.answer("", "", &cluster.UnavailableError{Cluster: "prod-eu-1", Problem: cluster.Problem{Message: "10.0.4.17:6443: connection refused"}})
			})
			shoot("gone", 320, func(r *rig) {
				r.b.answer("", "", apierrors.NewNotFound(schema.GroupResource{Resource: "deployments"}, "checkout"))
			})
			shoot("error", 320, func(r *rig) {
				r.b.answer("", "", errors.New(`deployments.apps "checkout" is forbidden: User "jane" cannot get resource "deployments" in API group "apps" in the namespace "shop"`))
			})
			shoot("text", 900, func(r *rig) {
				read(r)
				i := strings.Index(s(r), "replicas: 3")
				r.v.Model.Session.Doc.SetCursor(i, false)
			})
			shoot("changed-selected-folded", 900, func(r *rig) {
				read(r)
				m := r.v.Model.Session
				m.Fold(3, true)
				m.Doc.SelectRange(strings.Index(s(r), "matchLabels"), strings.Index(s(r), "maxUnavail"))
				r.b.sees("11")
			})
			shoot("deleted-wrapped", 900, func(r *rig) {
				read(r)
				r.v.text.SetWrap(r.w, true)
				r.b.follow(backend.Object{Status: realtime.Status{State: realtime.StateLive}})
			})
			edit := func(r *rig) {
				read(r)
				r.click("yaml::edit")
				m := r.v.Model.Session
				i := strings.Index(s(r), "replicas: 3")
				m.Doc.SelectRange(i+10, i+11)
				testza.AssertNoError(t, r.w.TestType("yaml::text", "5"))
			}
			newer := strings.NewReplacer("readyReplicas: 3", "readyReplicas: 2", "maxSurge: 25%", "maxSurge: 50%").Replace(deployment)
			changed := func(r *rig) {
				edit(r)
				r.b.sees("11")
				r.b.answer(newer, "11", nil)
				r.w.TestRender(nil)
			}
			shoot("edit", 700, func(r *rig) {
				edit(r)
				testza.AssertNoError(t, r.w.TestType("yaml::text", "\n  bad: x: y"))
				for r.v.Model.Session.Diags == nil {
					r.w.FrameFn()
				}
			})
			shoot("edit-menu", 500, func(r *rig) {
				edit(r)
				testza.AssertNoError(t, r.w.TestKey("yaml::text", gui.KeyF10, gui.ModShift))
			})
			shoot("edit-changed", 700, func(r *rig) {
				changed(r)
			})
			shoot("edit-theirs", 700, func(r *rig) {
				changed(r)
				r.click("yaml::theirs")
			})
			shoot("edit-rebased", 700, func(r *rig) {
				changed(r)
				r.click("yaml::rebase")
			})
			shoot("edit-refused", 700, func(r *rig) {
				edit(r)
				r.v.Model.Save()
				r.b.saves[0].answer(backend.YAML{}, &yamledit.Refused{Err: errors.New("invalid"), At: []yamledit.Error{{Line: 1 + strings.Count(s(r)[:strings.Index(s(r), "replicas: 5")], "\n"), Text: "spec.replicas: Invalid value: 5: at most 4 in this namespace, says the policy of the platform team (see the handbook), and it is a long story why"}}})
			})
			shoot("edit-deleted", 700, func(r *rig) {
				edit(r)
				r.b.follow(backend.Object{Status: realtime.Status{State: realtime.StateLive}})
			})
			shoot("edit-uncertain", 700, func(r *rig) {
				edit(r)
				r.v.Model.Save()
				r.b.saves[0].answer(backend.YAML{}, &cluster.UncertainWriteError{Action: "saving YAML", Sent: true, Err: &cluster.UnavailableError{Cluster: "prod-eu-1", Problem: cluster.Problem{Message: "10.0.4.17:6443: connection refused"}}})
			})
			shoot("search", 900, func(r *rig) {
				read(r)
				r.b.status(cluster.StatusError)
				testza.AssertNoError(t, r.w.TestKey("yaml::text", gui.KeyF, gui.ModCtrl))
				r.w.TestRender(nil)
				testza.AssertNoError(t, r.w.TestType("yaml::text:find", "name"))
				testza.AssertNoError(t, r.w.TestKey("yaml::text:find", gui.KeyEnter, gui.ModNone))
				for !r.v.Model.Session.Search.Ready(r.v.Model.Session.Doc.TextVersion()) {
					r.w.FrameFn()
				}
				testza.AssertNoError(t, r.w.TestKey("yaml::text:find", gui.KeyEnter, gui.ModNone))
			})
		}
	}
}
