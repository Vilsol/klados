package services

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/podforward"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/testenv"
)

// tunnelCluster is a synthetic cluster whose pods take port-forwards.
type tunnelCluster struct {
	*synthetic.Cluster
	net *clustertest.Outage

	mu    sync.Mutex
	asked []string
}

func newTunnelCluster(t *testing.T) *tunnelCluster {
	t.Helper()
	c := &tunnelCluster{Cluster: synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 20}, Namespaces: 1, History: 64})}
	api := podforward.Handler(c.Handler())
	c.net = clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.asked = append(c.asked, r.Method+" "+r.URL.Path)
		c.mu.Unlock()
		api.ServeHTTP(w, r)
	}))
	return c
}

// pod is a saved forward of pod i, to a free local port or the one given.
func (c *tunnelCluster) pod(i, port int) config.SavedPortForward {
	name := c.Name(synthetic.GVRPods, i)
	return config.SavedPortForward{ID: name, Namespace: c.Namespace(synthetic.GVRPods, i), TargetKind: "pod", TargetName: name, LocalPort: port, RemotePort: 8080, Enabled: true}
}

// savedState writes the kubeconfigs, one for each user, and a config.json and
// session.json with those forwards. Contexts are given by name; it returns
// their ids.
func savedState(t *testing.T, users map[string]map[string]string, settings, last string, forwards map[string][]config.SavedPortForward) map[string]string {
	t.Helper()
	var files []string
	for user, urls := range users {
		files = append(files, clustertest.Kubeconfig(t, user, urls))
	}
	t.Setenv("KUBECONFIG", strings.Join(files, string(os.PathListSeparator)))
	mgr := cluster.NewManager(func(string, any) {}, config.DefaultConfig(), context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	ids := map[string]string{}
	for _, kc := range mgr.ListContexts() {
		ids[kc.Name] = string(kc.ID)
	}
	byID := map[string][]config.SavedPortForward{}
	for name, of := range forwards {
		byID[cmp.Or(ids[name], name)] = of
	}
	saved, err := json.Marshal(byID)
	testza.AssertNoError(t, err)
	writeStateFiles(t, `{"schemaVersion":1,`+settings+`"portForwards":`+string(saved)+`}`,
		`{"schemaVersion":1,"connectedClusters":["`+ids[last]+`"],"lastActiveContext":"`+ids[last]+`"}`)
	return ids
}

type wholeApp struct {
	*AppService
	clusters *ClusterService
	forwards *PortForwardService
	quit     func()
}

func startWhole(t *testing.T, before func(*AppService)) wholeApp {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cfg, sess, release, err := LoadState(ctx)
	testza.AssertNoError(t, err)
	app := NewAppService(cfg, sess, ctx, nil, nil)
	if before != nil {
		before(app)
	}
	w := wholeApp{AppService: app, clusters: NewClusterService(app, sess), forwards: NewPortForwardService(app)}
	testza.AssertNoError(t, app.Startup(ctx))
	testza.AssertNoError(t, w.clusters.Startup(ctx))
	testza.AssertNoError(t, w.forwards.Startup(ctx))
	w.quit = sync.OnceFunc(func() {
		testza.AssertNoError(t, w.forwards.Shutdown())
		testza.AssertNoError(t, app.Shutdown())
		cancel()
		release()
	})
	t.Cleanup(w.quit)
	return w
}

func (w wholeApp) context(id string) cluster.KubeContext {
	contexts := w.clusters.ListContexts()
	return contexts[slices.IndexFunc(contexts, func(kc cluster.KubeContext) bool { return string(kc.ID) == id })]
}

func (w wholeApp) isConnected(id string) bool {
	_, err := w.clusterMgr.GetConnection(id)
	return err == nil
}

func (w wholeApp) forward(ctxID, id string) portforward.ForwardSpec {
	for _, f := range w.forwards.ListForwards(ctxID) {
		if f.ID == id {
			return f
		}
	}
	return portforward.ForwardSpec{}
}

func (w wholeApp) awaitForward(t *testing.T, ctxID, id string, status portforward.ForwardStatus) portforward.ForwardSpec {
	t.Helper()
	testenv.Eventually(t, fmt.Sprintf("%s to be %s", id, status), func() bool { return w.forward(ctxID, id).Status == status })
	return w.forward(ctxID, id)
}

func fetchLocal(t *testing.T, port int) string {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	testza.AssertNoError(t, err)
	return string(body)
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// The forwards that were left running run after a start, on every cluster. One
// that never answers, and one that waits for a login, hold up nobody.
func TestStartup_RunsTheForwardsOfEveryCluster(t *testing.T) {
	last, other, silent, stopped, login := newTunnelCluster(t), newTunnelCluster(t), newTunnelCluster(t), newTunnelCluster(t), newTunnelCluster(t)
	silent.net.Silence()
	waits := filepath.Join(t.TempDir(), "sso-login")
	testza.AssertNoError(t, os.WriteFile(waits, []byte("#!/bin/sh\nwhile [ -e \"$0\" ]; do sleep 0.1; done\nexit 1\n"), 0o755))
	off := stopped.pod(0, 0)
	off.Enabled = false
	ids := savedState(t, map[string]map[string]string{
		"{}": {"last": last.net.URL(), "other": other.net.URL(), "silent": silent.net.URL(), "stopped": stopped.net.URL()},
		"{exec: {apiVersion: client.authentication.k8s.io/v1, command: " + waits + ", interactiveMode: Never}}": {"login": login.net.URL()},
	}, "", "last", map[string][]config.SavedPortForward{
		"last": {last.pod(1, 0)}, "other": {other.pod(2, 0)}, "silent": {silent.pod(3, 0)}, "stopped": {off}, "login": {login.pod(4, 0)},
		"k0123456789": {other.pod(5, 0)}, // of a kubeconfig that is not there
	})
	app := startWhole(t, nil)

	pod := other.Name(synthetic.GVRPods, 2)
	f := app.awaitForward(t, ids["other"], pod, portforward.StatusActive)
	testza.AssertEqual(t, "Hello from "+pod+", port 8080: /\n", fetchLocal(t, f.LocalPort))
	app.awaitForward(t, ids["last"], last.Name(synthetic.GVRPods, 1), portforward.StatusActive)
	testenv.Eventually(t, "the last cluster to be opened", func() bool { return app.clusterMgr.IsActivated(ids["last"]) })
	testza.AssertFalse(t, app.context(ids["last"]).ForForwards)
	testza.AssertFalse(t, app.isConnected(ids["stopped"]))
	testza.AssertFalse(t, app.isConnected("k0123456789"))
	for _, name := range []string{"other", "silent", "login"} {
		testza.AssertTrue(t, app.context(ids[name]).ForForwards, name)
		testza.AssertFalse(t, app.clusterMgr.IsActivated(ids[name]), name)
	}

	// It is seen which cluster waits, and for what.
	testenv.Eventually(t, "the login to be told of", func() bool {
		p := app.context(ids["login"]).Problem
		return p != nil && p.Kind == cluster.ProblemCredentials && strings.Contains(p.Message, `waiting for the credential plugin "sso-login"`)
	})
	testenv.Eventually(t, "the silence to be told of", func() bool {
		p := app.context(ids["silent"]).Problem
		return p != nil && p.Kind == cluster.ProblemUnreachable
	})

	// A cluster that is there for its forwards is asked for nothing else.
	path := "/api/v1/namespaces/" + f.Namespace + "/pods/" + pod
	other.mu.Lock()
	asked := slices.DeleteFunc(slices.Clone(other.asked), func(a string) bool { return a == "GET /version" })
	other.mu.Unlock()
	testza.AssertEqual(t, []string{"GET " + path, "POST " + path + "/portforward"}, asked)

	// Until somebody opens it.
	testza.AssertNoError(t, app.clusters.Activate(ids["other"]))
	testza.AssertFalse(t, app.context(ids["other"]).ForForwards)
	app.session.Read(func(s *session.Session) { testza.AssertContains(t, s.ConnectedClusters, ids["other"]) })
	testza.AssertNoError(t, app.clusters.Disconnect(ids["silent"]))
	testza.AssertFalse(t, app.context(ids["silent"]).ForForwards)

	silent.net.Restore()
	app.quit()
	app = startWhole(t, nil)
	app.awaitForward(t, ids["silent"], silent.Name(synthetic.GVRPods, 3), portforward.StatusActive)
}

// The startup behavior says what is on screen; a frontend that starts no
// forwards by itself connects no cluster for them.
func TestStartup_ConnectsForForwards(t *testing.T) {
	forward := []config.SavedPortForward{{ID: "f", Namespace: "a", TargetKind: "pod", TargetName: "p", RemotePort: 80, Enabled: true}}
	for name, tc := range map[string]struct {
		settings string
		before   func(*AppService)
		want     []string
	}{
		"last":           {"", nil, []string{"one", "two"}},
		"chooser":        {`"startupBehavior":"chooser",`, nil, []string{"two"}},
		"serve":          {"", (*AppService).DisablePortForwarding, []string{"one"}},
		"native client":  {"", (*AppService).ForwardOnlyWhenAsked, []string{"one"}},
		"read-only":      {`"readOnly":true,`, nil, []string{"one", "two"}},
		"native chooser": {`"startupBehavior":"chooser",`, (*AppService).ForwardOnlyWhenAsked, nil},
	} {
		t.Run(name, func(t *testing.T) {
			ids := savedState(t, map[string]map[string]string{"{}": {"one": "https://one.invalid:6443", "two": "https://two.invalid:6443"}},
				tc.settings, "one", map[string][]config.SavedPortForward{"two": forward})
			app := startWhole(t, tc.before)
			for _, name := range tc.want {
				testenv.Eventually(t, name+" to be connected", func() bool { return app.isConnected(ids[name]) })
			}
			for name, id := range ids {
				testza.AssertEqual(t, slices.Contains(tc.want, name), app.isConnected(id), name)
			}
			testza.AssertEqual(t, slices.Contains(tc.want, "two"), app.context(ids["two"]).ForForwards)
			testza.AssertFalse(t, app.clusterMgr.IsActivated(ids["two"]))
		})
	}
}

// Forwards that are parked under a name connect nothing.
func TestStartup_ParkedForwardsConnectNothing(t *testing.T) {
	dir := heldState(t, "missing.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app := startWhole(t, nil)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	parked := 0
	app.config.Read(func(c *config.Config) { parked = len(c.LegacyContexts["prod"].PortForwards) })
	testza.AssertNotEqual(t, 0, parked)
	id := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertLen(t, app.forwardContexts(""), 0)
	testza.AssertFalse(t, app.context(id).ForForwards)
	testza.AssertFalse(t, app.isConnected(id))
}

// The cluster on screen gets a local port that another cluster's forward wants
// too, however late it answers.
func TestStartup_SameLocalPortOnTwoClusters(t *testing.T) {
	last, other := newTunnelCluster(t), newTunnelCluster(t)
	last.net.Silence()
	port := freePort(t)
	ids := savedState(t, map[string]map[string]string{"{}": {"z-last": last.net.URL(), "a-other": other.net.URL()}}, "", "z-last",
		map[string][]config.SavedPortForward{"z-last": {last.pod(1, port)}, "a-other": {other.pod(2, port), other.pod(3, 0)}})
	app := startWhole(t, nil)
	mine, theirs := last.Name(synthetic.GVRPods, 1), other.Name(synthetic.GVRPods, 2)

	app.awaitForward(t, ids["a-other"], other.Name(synthetic.GVRPods, 3), portforward.StatusActive)
	f := app.awaitForward(t, ids["a-other"], theirs, portforward.StatusFailed)
	testza.AssertEqual(t, fmt.Sprintf("local port %d is not available: it is kept for the port-forward of %s on z-last, which does not run now (stop that one to use the port here); waiting for it to be free", port, mine), f.Error)
	last.net.Restore()
	app.awaitForward(t, ids["z-last"], mine, portforward.StatusActive)
	testza.AssertEqual(t, "Hello from "+mine+", port 8080: /\n", fetchLocal(t, port))
}

// Quitting forgets the forwards of single pods that are gone, and no other.
func TestShutdown_ForgetsForwardsWhosePodIsGone(t *testing.T) {
	here, away := newTunnelCluster(t), newTunnelCluster(t)
	for _, i := range []int{1, 2} {
		testza.AssertNoError(t, here.Delete(synthetic.GVRPods, i))
	}
	testza.AssertNoError(t, away.Delete(synthetic.GVRPods, 4))
	gone, replaced, runs, unknown := here.pod(1, 0), here.pod(2, 0), here.pod(3, 0), away.pod(4, 0)
	workload := config.SavedPortForward{ID: "workload", Namespace: gone.Namespace, TargetKind: "selector", TargetGVR: "apps.v1.deployments", TargetName: "no-such", RemotePort: 80, Enabled: true}
	ids := savedState(t, map[string]map[string]string{"{}": {"here": here.net.URL(), "away": away.net.URL()}}, "", "here",
		map[string][]config.SavedPortForward{"here": {gone, replaced, runs, workload}, "away": {unknown}})
	app := startWhole(t, nil)
	app.awaitForward(t, ids["here"], gone.ID, portforward.StatusTargetGone)
	app.awaitForward(t, ids["here"], replaced.ID, portforward.StatusTargetGone)
	app.awaitForward(t, ids["here"], runs.ID, portforward.StatusActive)
	app.awaitForward(t, ids["away"], unknown.ID, portforward.StatusTargetGone)

	testza.AssertNoError(t, here.Create(synthetic.GVRPods, 2))
	away.net.Silence()
	app.quit()

	testza.AssertEqual(t, map[string][]string{ids["here"]: {replaced.ID, runs.ID, "workload"}, ids["away"]: {unknown.ID}}, forwardsOnFile(t))

	// The pod that came back is forwarded to again.
	away.net.Restore()
	app = startWhole(t, nil)
	app.awaitForward(t, ids["here"], replaced.ID, portforward.StatusActive)
	app.awaitForward(t, ids["away"], unknown.ID, portforward.StatusTargetGone)
	app.quit()
	testza.AssertEqual(t, map[string][]string{ids["here"]: {replaced.ID, runs.ID, "workload"}}, forwardsOnFile(t))
}

func forwardsOnFile(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for id, forwards := range onFile(t).PortForwards {
		for _, f := range forwards {
			testza.AssertTrue(t, f.Enabled)
			out[id] = append(out[id], f.ID)
		}
	}
	return out
}

// A second klados leaves the saved forwards to the first one, when it starts and
// when it quits. Once the first has ended it does what a start does.
func TestSecondKlados_LeavesTheForwardsToTheFirst(t *testing.T) {
	here := newTunnelCluster(t)
	testza.AssertNoError(t, here.Delete(synthetic.GVRPods, 1))
	gone, runs := here.pod(1, 0), here.pod(2, 0)
	ids := savedState(t, map[string]map[string]string{"{}": {"one": here.net.URL(), "two": here.net.URL()}}, "", "one",
		map[string][]config.SavedPortForward{"one": {gone}, "two": {runs}})
	poll := statePoll
	statePoll = 5 * time.Millisecond
	t.Cleanup(func() { statePoll = poll })
	all := map[string][]string{ids["one"]: {gone.ID}, ids["two"]: {runs.ID}}
	_, kill := startFirst(t)

	var mu sync.Mutex
	var told []any
	app := startWhole(t, func(a *AppService) {
		a.emit = func(topic string, data any) {
			mu.Lock()
			defer mu.Unlock()
			if topic == "app:forwards" {
				told = append(told, data)
			}
		}
	})
	testza.AssertTrue(t, app.Second())
	testenv.Eventually(t, "the last cluster to be opened", func() bool { return app.clusterMgr.IsActivated(ids["one"]) })
	testza.AssertFalse(t, app.isConnected(ids["two"]))
	testza.AssertFalse(t, app.context(ids["two"]).ForForwards)

	// Also one that the user starts here is not this klados' to remove.
	_, err := app.forwards.ConnectSavedForward(ids["one"], gone.ID)
	testza.AssertNoError(t, err)
	f := app.awaitForward(t, ids["one"], gone.ID, portforward.StatusTargetGone)
	testza.AssertEqual(t, "pod "+gone.ID+" no longer exists", f.Error)
	app.portForwardManager.DropGone()
	testza.AssertLen(t, app.forwards.ListSavedPortForwards(ids["one"]), 1)
	testza.AssertEqual(t, all, forwardsOnFile(t))
	testza.AssertFalse(t, app.isConnected(ids["two"]))

	kill()
	app.awaitForward(t, ids["two"], runs.ID, portforward.StatusActive)
	testza.AssertFalse(t, app.Second())
	testenv.Eventually(t, "the other forward to be this klados' to remove", func() bool {
		return strings.HasSuffix(app.forward(ids["one"], gone.ID).Error, "removed when klados quits")
	})
	testza.AssertTrue(t, app.context(ids["two"]).ForForwards)
	testza.AssertFalse(t, app.context(ids["one"]).ForForwards)
	testza.AssertFalse(t, app.clusterMgr.IsActivated(ids["two"]))
	mu.Lock()
	testza.AssertEqual(t, []any{[]string{ids["two"]}}, told)
	mu.Unlock()
	testza.AssertEqual(t, all, forwardsOnFile(t))

	app.quit()
	testza.AssertEqual(t, map[string][]string{ids["two"]: {runs.ID}}, forwardsOnFile(t))
}
