package services

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/testenv"
)

// drainAPI is the part of an API server a drain of node1 with two pods uses.
// An evicted pod stays until the test lets it go.
type drainAPI struct {
	mu        sync.Mutex
	evictions map[string]int
	polls     int
	gone      bool
	// emptyDir is the pod that has such a volume.
	emptyDir string
	// bare is the pod that has no controller.
	bare string
}

func (a *drainAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := func(code int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	status := func(code int, reason string) map[string]any {
		return map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "code": code}
	}
	pod := func(name string) map[string]any {
		volumes := []any{}
		if name == a.emptyDir {
			volumes = []any{map[string]any{"name": "scratch", "emptyDir": map[string]any{}}}
		}
		owners := []any{map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "rs", "uid": "rs", "controller": true}}
		if name == a.bare {
			owners = nil
		}
		return map[string]any{"kind": "Pod", "apiVersion": "v1", "metadata": map[string]any{"name": name, "namespace": "default", "uid": "uid-" + name, "ownerReferences": owners},
			"spec": map[string]any{"nodeName": "node1", "volumes": volumes}}
	}
	name, isPod := strings.CutPrefix(r.URL.Path, "/api/v1/namespaces/default/pods/")
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case r.URL.Path == "/api/v1":
		reply(200, map[string]any{"kind": "APIResourceList", "groupVersion": "v1", "resources": []any{
			map[string]any{"name": "pods/eviction", "kind": "Eviction", "group": "policy", "version": "v1", "namespaced": true, "verbs": []string{"create"}}}})
	case r.URL.Path == "/api/v1/nodes/node1":
		reply(200, map[string]any{"kind": "Node", "apiVersion": "v1", "metadata": map[string]any{"name": "node1", "uid": "uid-node1"}})
	case r.URL.Path == "/api/v1/pods":
		reply(200, map[string]any{"kind": "PodList", "apiVersion": "v1", "metadata": map[string]any{}, "items": []any{pod("a"), pod("b")}})
	case isPod && r.Method == http.MethodPost:
		a.evictions[strings.TrimSuffix(name, "/eviction")]++
		reply(201, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
	case isPod && a.gone:
		reply(404, status(404, "NotFound"))
	case isPod:
		a.polls++
		reply(200, pod(name))
	default:
		reply(404, status(404, "NotFound"))
	}
}

func (a *drainAPI) read(fn func() bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return fn()
}

type drainFixture struct {
	svc    *DrainService
	mgr    *cluster.Manager
	cfg    *config.Config
	api    *drainAPI
	outage *clustertest.Outage
	id     string
}

func drainEventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	testenv.Eventually(t, what, cond)
}

// drainInOutage starts a drain, lets it evict both pods, and takes the
// cluster away while the drain waits for them to go.
func drainInOutage(t *testing.T) drainFixture {
	t.Helper()
	api := &drainAPI{evictions: map[string]int{}}
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })

	svc := NewDrainService(&AppService{clusterMgr: mgr, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	testza.AssertNoError(t, svc.StartDrain(id, "node1"))
	drainEventually(t, "both evictions and a poll", func() bool {
		return api.read(func() bool { return len(api.evictions) == 2 && api.polls > 2 })
	})
	outage.Silence()
	drainEventually(t, "the outage to be known", func() bool {
		s, _ := mgr.ConnectionState(id)
		return s == cluster.StatusError
	})
	return drainFixture{svc: svc, mgr: mgr, cfg: cfg, api: api, outage: outage, id: id}
}

func (f drainFixture) log() string {
	r, _ := f.svc.Report(f.id, "node1")
	return strings.Join(r.Log, "\n")
}

func (f drainFixture) awaitEnd(t *testing.T) DrainReport {
	t.Helper()
	drainEventually(t, "the drain to end", func() bool { return !f.svc.IsActive(f.id, "node1") })
	r, ok := f.svc.Report(f.id, "node1")
	testza.AssertTrue(t, ok)
	return r
}

// A drain goes on where it was when its cluster comes back, and sends no
// eviction again.
func TestDrain_ContinuesAfterAnOutage(t *testing.T) {
	f := drainInOutage(t)
	// Longer than kubectl's pause between two polls, so that new calls meet
	// the outage, not only the ones it caught under way.
	time.Sleep(1500 * time.Millisecond)
	testza.AssertTrue(t, f.svc.IsActive(f.id, "node1"), "the outage ended the drain: %s", f.log())
	testza.AssertContains(t, f.log(), `Waiting. Cluster "prod" is unreachable: `)
	f.outage.Restore()
	polls := 0
	f.api.read(func() bool { polls = f.api.polls; return true })
	drainEventually(t, "the drain to poll again", func() bool { return f.api.read(func() bool { return f.api.polls > polls+2 }) })
	// The drain looks at the cluster by its own clock, not with its polls.
	drainEventually(t, "the drain to say so", func() bool { return strings.Contains(f.log(), "The cluster answers again") })
	f.api.read(func() bool { f.api.gone = true; return true })

	report := f.awaitEnd(t)
	testza.AssertEqual(t, DrainSucceeded, report.Outcome, "%+v", report)
	testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, f.api.evictions)
}

// Whatever else ends a drain ends one that waits for its cluster, without
// the cluster coming back.
func TestDrain_StopsDuringAnOutage(t *testing.T) {
	for name, c := range map[string]struct {
		stop func(f drainFixture) error
		want DrainOutcome
		text string
		// unread is why the node's pods could not be read at the end.
		unread string
	}{
		"cancel":     {func(f drainFixture) error { return f.svc.CancelDrain(f.id, "node1") }, DrainCancelled, "The drain was cancelled.", `cluster "prod" is unreachable`},
		"disconnect": {func(f drainFixture) error { return f.mgr.Disconnect(f.id) }, DrainDisconnected, `The connection to "prod" was closed.`, `not connected to "prod"`},
		"read-only": {func(f drainFixture) error {
			f.cfg.Read(func(c *config.Config) { c.ReadOnly = true })
			return nil
		}, DrainReadOnly, `Draining refused: cluster "prod" is read-only`, `cluster "prod" is unreachable`},
	} {
		t.Run(name, func(t *testing.T) {
			f := drainInOutage(t)
			testza.AssertNoError(t, c.stop(f))
			report := f.awaitEnd(t)
			testza.AssertEqual(t, c.want, report.Outcome)
			testza.AssertContains(t, report.Message, c.text)
			testza.AssertEqual(t, []DrainPodLeft{
				{"default", "a", "Evicted, still terminating"},
				{"default", "b", "Evicted, still terminating"},
			}, report.PodsLeft)
			// The last look at the node did not wait for the cluster.
			testza.AssertContains(t, report.Message, c.unread)
			testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, f.api.evictions)
			s, _ := f.mgr.ConnectionState(f.id)
			testza.AssertNotEqual(t, cluster.StatusConnected, s)
		})
	}
}

// phaseAPI is node1 with one pod. at runs once, before the answer to the
// first request that phase names, after the request took effect.
type phaseAPI struct {
	mu          sync.Mutex
	phase       string
	at          func()
	evictions   int
	terminating bool
	// looked: somebody read the pod while it was terminating.
	looked   bool
	gone     bool
	cordoned bool
	// hold, when set, keeps an eviction from its effect until it is closed,
	// like an admission webhook; arrived says that it is there.
	arrived, hold chan struct{}
}

func (a *phaseAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(code int, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	const podPath = "/api/v1/namespaces/default/pods/a"
	phase := ""
	switch {
	case r.URL.Path == "/api/v1/nodes/node1" && r.Method == http.MethodGet:
		phase = "node"
	case r.URL.Path == "/api/v1/nodes/node1":
		phase = "cordon"
	case r.URL.Path == "/api/v1/pods":
		phase = "list"
	case r.URL.Path == podPath+"/eviction":
		phase = "evict"
	case r.URL.Path == podPath:
		phase = "wait"
	}
	if phase == "evict" && a.hold != nil {
		close(a.arrived)
		<-a.hold
	}
	a.mu.Lock()
	switch phase {
	case "cordon":
		a.cordoned = true
	case "evict":
		a.evictions++
		a.terminating = true
	}
	var at func()
	if phase == a.phase && phase != "" {
		at, a.at = a.at, nil
	}
	pod := map[string]any{"kind": "Pod", "apiVersion": "v1", "metadata": map[string]any{"name": "a", "namespace": "default", "uid": "uid-a",
		"ownerReferences": []any{map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "rs", "uid": "rs", "controller": true}}},
		"spec": map[string]any{"nodeName": "node1"}}
	if a.terminating {
		pod["metadata"].(map[string]any)["deletionTimestamp"] = "2026-01-01T00:00:00Z"
	}
	a.looked = a.looked || phase == "wait" && a.terminating
	gone := a.gone
	a.mu.Unlock()
	if at != nil {
		at()
	}
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case r.URL.Path == "/api/v1":
		reply(200, map[string]any{"kind": "APIResourceList", "groupVersion": "v1", "resources": []any{
			map[string]any{"name": "pods/eviction", "kind": "Eviction", "group": "policy", "version": "v1", "namespaced": true, "verbs": []string{"create"}}}})
	case phase == "node" || phase == "cordon":
		reply(200, map[string]any{"kind": "Node", "apiVersion": "v1", "metadata": map[string]any{"name": "node1"}})
	case phase == "list" && gone:
		reply(200, map[string]any{"kind": "PodList", "apiVersion": "v1", "metadata": map[string]any{}, "items": []any{}})
	case phase == "list":
		reply(200, map[string]any{"kind": "PodList", "apiVersion": "v1", "metadata": map[string]any{}, "items": []any{pod}})
	case phase == "evict":
		reply(201, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
	case phase == "wait" && !gone:
		reply(200, pod)
	default:
		reply(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
	}
}

func (a *phaseAPI) read(fn func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fn()
}

type phaseFixture struct {
	svc    *DrainService
	mgr    *cluster.Manager
	outage *clustertest.Outage
	id     string
}

func phaseDrain(t *testing.T, api *phaseAPI) phaseFixture {
	t.Helper()
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	svc := NewDrainService(&AppService{clusterMgr: mgr, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	return phaseFixture{svc, mgr, outage, id}
}

// The connections break in the middle of one request of each phase of a
// drain, with the request done and its answer lost. Once pods are evicted the
// drain goes on when the cluster is back; before that it may fail, and says
// what it may have done.
func TestDrain_MeetsAnOutageInEachPhase(t *testing.T) {
	for phase, want := range map[string]struct {
		outcome DrainOutcome
		message string
	}{
		"node":   {DrainFailed, "unreachable: "},
		"cordon": {DrainFailed, "Nothing was evicted. The node may be cordoned."},
		"list":   {DrainSucceeded, "Every pod to evict left the node (1)."},
		"evict":  {DrainSucceeded, "Every pod to evict left the node (1)."},
		"wait":   {DrainSucceeded, "Every pod to evict left the node (1)."},
	} {
		t.Run(phase, func(t *testing.T) {
			api := &phaseAPI{phase: phase}
			f := phaseDrain(t, api)
			hit := make(chan struct{})
			api.at = func() { f.outage.Refuse(); close(hit) }
			testza.AssertNoError(t, f.svc.StartDrain(f.id, "node1"))
			<-hit
			drainEventually(t, "the outage to be known", func() bool {
				s, _ := f.mgr.ConnectionState(f.id)
				return s == cluster.StatusError
			})
			f.outage.Restore()
			drainEventually(t, "the drain to end", func() bool {
				api.read(func() { api.gone = api.terminating && api.looked })
				return !f.svc.IsActive(f.id, "node1")
			})
			r, _ := f.svc.Report(f.id, "node1")
			testza.AssertEqual(t, want.outcome, r.Outcome, "%+v", r)
			testza.AssertContains(t, r.Message, want.message)
			// A pod that is terminating is not evicted again.
			testza.AssertTrue(t, api.evictions <= 1, "%d evictions", api.evictions)
		})
	}
}

// The user cancels a drain that has sent an eviction and has no answer:
// because it was lost in an outage, or because the server takes its time. The
// pod may go, and the report says so.
func TestDrain_UnansweredEvictionMayHaveHappened(t *testing.T) {
	const reason = "May have been evicted: the eviction was sent, and its answer did not arrive"
	t.Run("lost", func(t *testing.T) {
		api := &phaseAPI{phase: "evict"}
		f := phaseDrain(t, api)
		hit := make(chan struct{})
		api.at = func() { f.outage.Refuse(); close(hit) }
		testza.AssertNoError(t, f.svc.StartDrain(f.id, "node1"))
		<-hit
		drainEventually(t, "the drain to wait for the cluster", func() bool {
			r, _ := f.svc.Report(f.id, "node1")
			return strings.Contains(strings.Join(r.Log, "\n"), "Waiting.")
		})
		testza.AssertEqual(t, []DrainPodLeft{{"default", "a", reason}}, f.cancelled(t))
	})
	t.Run("under way", func(t *testing.T) {
		api := &phaseAPI{arrived: make(chan struct{}), hold: make(chan struct{})}
		f := phaseDrain(t, api)
		defer close(api.hold)
		testza.AssertNoError(t, f.svc.StartDrain(f.id, "node1"))
		<-api.arrived
		testza.AssertEqual(t, []DrainPodLeft{{"default", "a", reason}}, f.cancelled(t))
	})
}

// cancelled cancels the drain and returns the pods it leaves.
func (f phaseFixture) cancelled(t *testing.T) []DrainPodLeft {
	t.Helper()
	testza.AssertNoError(t, f.svc.CancelDrain(f.id, "node1"))
	drainEventually(t, "the drain to end", func() bool { return !f.svc.IsActive(f.id, "node1") })
	r, _ := f.svc.Report(f.id, "node1")
	testza.AssertEqual(t, DrainCancelled, r.Outcome)
	return r.PodsLeft
}
