package services

import (
	"context"
	"encoding/json"
	"fmt"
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

// drainAPI is the part of an API server a drain of node1 with two pods uses.
// An evicted pod stays until the test lets it go.
type drainAPI struct {
	mu        sync.Mutex
	evictions map[string]int
	polls     int
	gone      bool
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
		return map[string]any{"kind": "Pod", "apiVersion": "v1", "metadata": map[string]any{"name": name, "namespace": "default", "uid": "uid-" + name,
			"ownerReferences": []any{map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "rs", "uid": "rs", "controller": true}}},
			"spec": map[string]any{"nodeName": "node1"}}
	}
	name, isPod := strings.CutPrefix(r.URL.Path, "/api/v1/namespaces/default/pods/")
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case r.URL.Path == "/api/v1":
		reply(200, map[string]any{"kind": "APIResourceList", "groupVersion": "v1", "resources": []any{
			map[string]any{"name": "pods/eviction", "kind": "Eviction", "group": "policy", "version": "v1", "namespaced": true, "verbs": []string{"create"}}}})
	case r.URL.Path == "/api/v1/nodes/node1":
		reply(200, map[string]any{"kind": "Node", "apiVersion": "v1", "metadata": map[string]any{"name": "node1"}})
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
	events func() []map[string]string
}

func drainEventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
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

	var mu sync.Mutex
	var events []map[string]string
	svc := NewDrainService(&AppService{clusterMgr: mgr, config: cfg, emit: func(name string, data any) {
		if name == fmt.Sprintf("drain:%s:node1", id) {
			mu.Lock()
			events = append(events, data.(map[string]string))
			mu.Unlock()
		}
	}})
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
	return drainFixture{svc: svc, mgr: mgr, cfg: cfg, api: api, outage: outage, id: id, events: func() []map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]string(nil), events...)
	}}
}

func (f drainFixture) awaitEnd(t *testing.T) (last map[string]string, errs string) {
	t.Helper()
	drainEventually(t, "the drain to end", func() bool { return !f.svc.IsActive(f.id, "node1") })
	for _, e := range f.events() {
		if e["type"] == "error" {
			errs += e["message"]
		}
		last = e
	}
	return last, errs
}

// A drain goes on where it was when its cluster comes back, and sends no
// eviction again.
func TestDrain_ContinuesAfterAnOutage(t *testing.T) {
	f := drainInOutage(t)
	// Longer than kubectl's pause between two polls, so that new calls meet
	// the outage, not only the ones it caught under way.
	time.Sleep(1500 * time.Millisecond)
	testza.AssertTrue(t, f.svc.IsActive(f.id, "node1"), "the outage ended the drain: %v", f.events())
	f.outage.Restore()
	polls := 0
	f.api.read(func() bool { polls = f.api.polls; return true })
	drainEventually(t, "the drain to poll again", func() bool { return f.api.read(func() bool { return f.api.polls > polls+2 }) })
	f.api.read(func() bool { f.api.gone = true; return true })

	last, errs := f.awaitEnd(t)
	testza.AssertEqual(t, "complete", last["type"])
	testza.AssertEqual(t, "", errs)
	testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, f.api.evictions)
}

// Whatever else ends a drain ends one that waits for its cluster, without
// the cluster coming back.
func TestDrain_StopsDuringAnOutage(t *testing.T) {
	for name, c := range map[string]struct {
		stop func(f drainFixture) error
		last string
		errs string
	}{
		"cancel":     {func(f drainFixture) error { return f.svc.CancelDrain(f.id, "node1") }, "cancelled", ""},
		"disconnect": {func(f drainFixture) error { return f.mgr.Disconnect(f.id) }, "complete", "error when waiting for pod"},
		"read-only": {func(f drainFixture) error {
			f.cfg.Read(func(c *config.Config) { c.ReadOnly = true })
			return nil
		}, "complete", `draining refused: cluster "prod" is read-only`},
	} {
		t.Run(name, func(t *testing.T) {
			f := drainInOutage(t)
			testza.AssertNoError(t, c.stop(f))
			last, errs := f.awaitEnd(t)
			testza.AssertEqual(t, c.last, last["type"])
			testza.AssertContains(t, errs, c.errs)
			testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, f.api.evictions)
			s, _ := f.mgr.ConnectionState(f.id)
			testza.AssertNotEqual(t, cluster.StatusConnected, s)
		})
	}
}
