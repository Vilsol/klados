package state

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// app is the client without a window: services, backend, state, and one screen
// that lists the pods of the context on screen, as the shell would.
type app struct {
	t    *testing.T
	m    *uitest.Machine
	loop *uitest.Loop
	svc  *boot.Services
	be   *inproc.Backend
	end  context.CancelFunc
	*Store

	// The screen: what it was opened for, and its list.
	scope context.Context
	shown cluster.ContextID
	pods  backend.List
}

func startApp(t *testing.T, m *uitest.Machine) *app {
	t.Helper()
	a := &app{t: t, m: m, loop: uitest.NewLoop(), svc: m.Boot(t)}
	a.be = inproc.New(a.svc, a.loop.Post)
	ctx, end := context.WithCancel(context.Background())
	a.end = end
	a.Store = New(ctx, a.be, a.loop.Post, a.frame)
	t.Cleanup(a.close)
	a.until("the contexts", func(s *Snapshot) bool { return s.Loaded })
	return a
}

func (a *app) close() {
	if a.svc == nil {
		return
	}
	a.end()
	a.be.Close()
	a.svc.Close()
	a.svc = nil
}

// size is what tells the clusters apart, by a context's id: how many pods and
// how many namespaces.
func (a *app) size(id cluster.ContextID) (pods, namespaces int) {
	for _, c := range a.m.Clusters {
		if c.ID == id {
			return c.API.Config().Count[synthetic.GVRPods], c.API.Config().Namespaces
		}
	}
	return 0, 0
}

// frame draws: the screen follows the active context, and all that is shown
// must be of that one.
func (a *app) frame() {
	now := a.Snapshot()
	if now.Scope != a.scope {
		a.scope, a.shown, a.pods = now.Scope, now.Active, nil
		if a.shown != "" {
			a.pods = a.be.OpenList(a.scope, a.shown, synthetic.GVRPods, backend.Query{}, a.frame)
		}
	}
	pods, namespaces := a.size(a.shown)
	if n := len(now.Namespaces.Names); n > namespaces || now.Namespaces.Status.State == realtime.StateLive && n != namespaces {
		a.t.Errorf("%d namespaces shown for a cluster with %d", n, namespaces)
	}
	if a.pods == nil {
		return
	}
	w := a.pods.Window(realtime.WindowRequest{Limit: 100})
	if w.Total > pods || a.pods.Status().State == realtime.StateLive && w.Total != pods {
		a.t.Errorf("%d pods shown for a cluster with %d", w.Total, pods)
	}
}

func (a *app) until(what string, done func(*Snapshot) bool) {
	a.t.Helper()
	a.loop.Until(a.t, what, func() bool { return done(a.Snapshot()) })
}

func (a *app) id(name string) cluster.ContextID { return a.m.Clusters[name].ID }

func (a *app) status(name string, want cluster.ConnectionStatus) {
	a.t.Helper()
	a.until(name+" to be "+want.String(), func(s *Snapshot) bool {
		kc, _ := s.Context(a.id(name))
		return kc.Status == want
	})
}

// complete waits until everything of the named context is on screen.
func (a *app) complete(name string) {
	a.t.Helper()
	pods, namespaces := a.size(a.id(name))
	a.until("all of "+name, func(s *Snapshot) bool {
		return s.Active == a.id(name) && s.KindsKnown && len(s.Namespaces.Names) == namespaces &&
			a.pods != nil && a.pods.Status().State == realtime.StateLive && a.pods.Window(realtime.WindowRequest{}).Total == pods
	})
}

func size(pods, namespaces int) synthetic.Config {
	cfg := uitest.Pods(pods)
	cfg.Namespaces = namespaces
	return cfg
}

func clusters() map[string]synthetic.Config {
	return map[string]synthetic.Config{"a": size(30, 3), "b": size(50, 5), "c": size(70, 7)}
}

func TestLive_RapidSwitching(t *testing.T) {
	a := startApp(t, uitest.New(t, clusters()))
	a.svc.App.ClusterManager().QuickMonitorForTest()
	for _, name := range []string{"a", "b", "c"} {
		a.Connect(a.id(name))
	}
	for i := range 60 {
		a.SetActive(a.id([]string{"a", "b", "c"}[i%3]))
		if i%4 == 0 {
			a.loop.Drain()
		}
	}
	a.complete("c")
	testza.AssertEqual(t, "Workloads", a.Snapshot().Groups[0].Name)
	testza.AssertTrue(t, a.Snapshot().Groups[0].Kinds[0].Available)
	testza.AssertFalse(t, a.Snapshot().Groups[0].Kinds[2].Available, "a cluster without StatefulSets")
	for _, name := range []string{"a", "b"} {
		a.SetActive(a.id(name))
		a.complete(name)
	}
}

// One cluster answers nothing, beside one that works: the first says so and
// holds up nothing, and is there once it answers.
func TestLive_DeadBesideLive(t *testing.T) {
	m := uitest.New(t, clusters())
	m.Clusters["a"].Net.Silence()
	a := startApp(t, m)
	a.svc.App.ClusterManager().QuickMonitorForTest()
	a.Connect(a.id("a"))
	a.SetActive(a.id("a"))
	a.status("a", cluster.StatusConnecting)
	a.Connect(a.id("b"))
	a.SetActive(a.id("b"))
	a.complete("b")
	a.status("a", cluster.StatusError)
	kc, _ := a.Snapshot().Context(a.id("a"))
	testza.AssertEqual(t, cluster.ProblemUnreachable, kc.Problem.Kind)

	a.SetActive(a.id("a"))
	a.loop.Drain()
	testza.AssertLen(t, a.Snapshot().Namespaces.Names, 0)
	m.Clusters["a"].Net.Restore()
	a.Connect(a.id("a"))
	a.complete("a")
}

func TestLive_DisconnectWhileLoading(t *testing.T) {
	m := uitest.New(t, clusters())
	a := startApp(t, m)
	held, release := m.Clusters["a"].Hold(func(r *http.Request) bool {
		return strings.HasSuffix(r.URL.Path, "/api/v1/pods") && r.URL.Query().Get("labelSelector") == ""
	})
	defer release()
	a.Connect(a.id("a"))
	a.SetActive(a.id("a"))
	a.status("a", cluster.StatusConnected)
	a.until("the namespaces", func(s *Snapshot) bool { return len(s.Namespaces.Names) > 0 })
	<-held
	a.Disconnect(a.id("a"))
	release()
	a.status("a", cluster.StatusDisconnected)
	testza.AssertEqual(t, cluster.ContextID(""), a.Snapshot().Active)
	testza.AssertLen(t, a.Snapshot().Namespaces.Names, 0)

	a.Connect(a.id("a"))
	a.SetActive(a.id("a"))
	a.complete("a")
}

func TestLive_ReloadRemovesTheActiveContext(t *testing.T) {
	m := uitest.New(t, clusters())
	a := startApp(t, m)
	a.Connect(a.id("a"))
	a.Connect(a.id("b"))
	a.SetActive(a.id("a"))
	a.complete("a")
	m.WriteKubeconfig(t, "b", "c")
	a.until("a to be gone", func(s *Snapshot) bool { return len(s.Contexts) == 2 })
	testza.AssertEqual(t, cluster.ContextID(""), a.Snapshot().Active, "and no other took its place")
	a.loop.Until(t, "the screen to notice", func() bool { return a.shown == "" })
	a.SetActive(a.id("b"))
	a.complete("b")
}

// Closing in the middle of a switch, and the next start: it has the context
// that was on screen, connected again, with its selection.
func TestLive_CloseWhileLoadingAndStartAgain(t *testing.T) {
	m := uitest.New(t, clusters())
	a := startApp(t, m)
	a.Connect(a.id("a"))
	a.Connect(a.id("b"))
	a.SetActive(a.id("a"))
	a.status("a", cluster.StatusConnected)
	a.status("b", cluster.StatusConnected)
	a.SelectNamespaces("ns-000", "ns-001")
	a.SetActive(a.id("b"))
	a.SelectNamespaces("ns-002")
	last := a.Snapshot()
	a.close()
	a.loop.Drain()
	testza.AssertTrue(t, last == a.Snapshot(), "nothing changes after the end")

	next := startApp(t, m)
	testza.AssertEqual(t, a.id("b"), next.Snapshot().Active)
	testza.AssertEqual(t, []string{"ns-002"}, next.Snapshot().Selected)
	next.complete("b")
	next.SetActive(next.id("a"))
	testza.AssertEqual(t, []string{"ns-000", "ns-001"}, next.Snapshot().Selected)
}
