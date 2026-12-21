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
)

// reviewAPI is node1 with one pod. at runs once, before the answer to the
// first request that phase names, after the request took effect.
type reviewAPI struct {
	mu          sync.Mutex
	phase       string
	at          func()
	evictions   int
	terminating bool
	gone        bool
	cordoned    bool
	// slow delays an eviction's effect.
	slow time.Duration
}

func (a *reviewAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	if phase == "evict" && a.slow > 0 {
		time.Sleep(a.slow)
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

func (a *reviewAPI) read(fn func()) { a.mu.Lock(); defer a.mu.Unlock(); fn() }

func reviewDrain(t *testing.T, api *reviewAPI) (*DrainService, *cluster.Manager, *clustertest.Outage, string) {
	t.Helper()
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	svc := NewDrainService(&AppService{clusterMgr: mgr, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	return svc, mgr, outage, id
}

// The connections break in the middle of one request of each phase, with the
// request done and its answer lost; the cluster is back seconds later. With
// the monitor's own timing.
func TestReview2_DrainMeetsAnOutageInEachPhase(t *testing.T) {
	for _, phase := range []string{"node", "cordon", "list", "evict", "wait"} {
		t.Run(phase, func(t *testing.T) {
			api := &reviewAPI{phase: phase}
			svc, mgr, outage, id := reviewDrain(t, api)
			hit := make(chan struct{})
			api.read(func() { api.at = func() { outage.Refuse(); close(hit) } })
			testza.AssertNoError(t, svc.StartDrain(id, "node1"))
			<-hit
			drainEventually(t, "the outage to be known", func() bool {
				s, _ := mgr.ConnectionState(id)
				return s == cluster.StatusError || !svc.IsActive(id, "node1")
			})
			time.Sleep(time.Second)
			outage.Restore()
			go func() { time.Sleep(3 * time.Second); api.read(func() { api.gone = api.terminating }) }()
			drainEventually(t, "the drain to end", func() bool {
				api.read(func() { api.gone = api.gone || api.terminating && api.evictions > 1 })
				return !svc.IsActive(id, "node1")
			})
			r, _ := svc.Report(id, "node1")
			api.read(func() {
				t.Logf("%s: %s %q, pods left %v; the server saw %d evictions, cordoned %v, pod gone %v", phase, r.Outcome, r.Message, r.PodsLeft, api.evictions, api.cordoned, api.gone)
			})
			switch phase {
			case "node":
				testza.AssertEqual(t, DrainFailed, r.Outcome, "%+v", r)
			case "cordon":
				// Giving up is fine; the node may be cordoned, which only the
				// user can undo.
				testza.AssertTrue(t, r.Outcome == DrainSucceeded || strings.Contains(r.Message, "may be cordoned"), "%+v", r)
			default:
				testza.AssertEqual(t, DrainSucceeded, r.Outcome, "%+v", r)
			}
		})
	}
}

// The server took the eviction and its answer was lost; the user cancels
// while the cluster is away.
func TestReview2_ALostEvictionIsNotCalledNotEvicted(t *testing.T) {
	api := &reviewAPI{phase: "evict"}
	svc, _, outage, id := reviewDrain(t, api)
	hit := make(chan struct{})
	api.at = func() { outage.Refuse(); close(hit) }
	testza.AssertNoError(t, svc.StartDrain(id, "node1"))
	<-hit
	drainEventually(t, "the drain to notice", func() bool {
		r, _ := svc.Report(id, "node1")
		return strings.Contains(strings.Join(r.Log, "\n"), "not evicted yet")
	})
	testza.AssertNoError(t, svc.CancelDrain(id, "node1"))
	drainEventually(t, "the drain to end", func() bool { return !svc.IsActive(id, "node1") })
	r, _ := svc.Report(id, "node1")
	t.Logf("%s: %v (the server evicted it: %v)", r.Outcome, r.PodsLeft, api.evictions == 1)
	testza.AssertLen(t, r.PodsLeft, 1)
	testza.AssertFalse(t, strings.HasPrefix(r.PodsLeft[0].Reason, "Not evicted"), r.PodsLeft[0].Reason)
}

// The user cancels while an eviction is with the server, which takes a
// moment (an admission webhook).
func TestReview2_AnEvictionUnderWayIsNotCalledNotEvicted(t *testing.T) {
	api := &reviewAPI{slow: time.Second}
	svc, _, _, id := reviewDrain(t, api)
	testza.AssertNoError(t, svc.StartDrain(id, "node1"))
	drainEventually(t, "the eviction to be sent", func() bool {
		r, _ := svc.Report(id, "node1")
		return strings.Contains(strings.Join(r.Log, "\n"), "evicting pod")
	})
	time.Sleep(300 * time.Millisecond)
	testza.AssertNoError(t, svc.CancelDrain(id, "node1"))
	drainEventually(t, "the drain to end", func() bool { return !svc.IsActive(id, "node1") })
	r, _ := svc.Report(id, "node1")
	time.Sleep(2 * time.Second)
	api.read(func() {
		t.Logf("%s: %v; the server evicted it: %v", r.Outcome, r.PodsLeft, api.evictions == 1)
		testza.AssertEqual(t, 1, api.evictions)
	})
	testza.AssertLen(t, r.PodsLeft, 1)
	testza.AssertFalse(t, strings.HasPrefix(r.PodsLeft[0].Reason, "Not evicted"), r.PodsLeft[0].Reason)
}

// Cancelling during an outage is answered soon.
func TestReview2_CancelDuringAnOutageIsQuick(t *testing.T) {
	f := drainInOutage(t)
	start := time.Now()
	testza.AssertNoError(t, f.svc.CancelDrain(f.id, "node1"))
	f.awaitEnd(t)
	t.Logf("the drain ended %s after the cancel", time.Since(start))
	testza.AssertTrue(t, time.Since(start) < 2*time.Second)
}
