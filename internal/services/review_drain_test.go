package services

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
)

// Review: a drain whose cluster refuses connections (its API server or load
// balancer restarts) rather than going silent. The first calls that meet the
// outage come before the monitor's verdict.
func TestReview_DrainContinuesAfterARefusingOutage(t *testing.T) {
	f := drainWaiting(t)
	f.outage.Refuse()
	drainEventually(t, "the outage to be known", func() bool {
		s, _ := f.mgr.ConnectionState(f.id)
		return s == cluster.StatusError
	})
	time.Sleep(1500 * time.Millisecond)
	f.outage.Restore()
	drainEventually(t, "recovery", func() bool {
		s, _ := f.mgr.ConnectionState(f.id)
		return s == cluster.StatusConnected
	})
	testza.AssertTrue(t, f.svc.IsActive(f.id, "node1"), "the outage ended the drain: %v", f.events())
	f.api.read(func() bool { f.api.gone = true; return true })
	last, errs := f.awaitEnd(t)
	testza.AssertEqual(t, "complete", last["type"])
	testza.AssertEqual(t, "", errs)
}

// drainWaiting is drainInOutage before its outage.
func drainWaiting(t *testing.T) drainFixture {
	t.Helper()
	api := &drainAPI{evictions: map[string]int{}}
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	// The real timing: a drain polls each pod every second, the monitor asks
	// every 15 s, so in practice it is the drain's own poll that meets the outage
	// first. (With QuickMonitorForTest the monitor asks every 100 ms.)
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
	return drainFixture{svc: svc, mgr: mgr, cfg: cfg, api: api, outage: outage, id: id, events: func() []map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]string(nil), events...)
	}}
}
