package cluster

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// Two detections overlap: one started before an outage and saw it, one
// started by the recovery and saw a healthy cluster. Which one stays?
func TestReview_NewestMetricsDetectionWins(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	oldHeld, releaseOld := make(chan struct{}, 1), make(chan struct{})
	newHeld, releaseNew := make(chan struct{}, 1), make(chan struct{})
	var groups atomic.Int32
	base := syntheticAPI()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
		}
		switch {
		case r.URL.Path == "/api/v1/namespaces/monitoring/services" && !broken.Load():
			reply(map[string]any{"kind": "ServiceList", "apiVersion": "v1", "metadata": map[string]any{}, "items": []any{
				map[string]any{"metadata": map[string]any{"name": "prometheus", "namespace": "monitoring"}, "spec": map[string]any{"ports": []any{map[string]any{"port": 9090}}}}}})
		case strings.HasSuffix(r.URL.Path, "/services"):
			http.Error(w, "etcd is down", http.StatusInternalServerError)
		case strings.Contains(r.URL.Path, "/proxy/"):
			select {
			case newHeld <- struct{}{}:
				<-releaseNew
			default:
			}
			reply(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{
				map[string]any{"metric": map[string]any{}, "value": []any{1, "1"}}}}})
		case (r.URL.Path == "/apis" || r.URL.Path == "/api") && broken.Load() && groups.Add(1) == 1:
			oldHeld <- struct{}{}
			<-releaseOld
			base.ServeHTTP(w, r)
		default:
			base.ServeHTTP(w, r)
		}
	})
	f := connectThrough(t, h, "{token: t0ken}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	oldDone, newDone := make(chan struct{}), make(chan struct{})
	go func() { f.m.detectMetrics(conn.connCtx, conn); close(oldDone) }()
	<-oldHeld
	broken.Store(false) // the cluster is well again; refresh detects anew
	go func() { f.m.detectMetrics(conn.connCtx, conn); close(newDone) }()
	select {
	case <-newHeld:
	case <-time.After(20 * time.Second):
		t.Fatal("the new detection never found Prometheus")
	}
	close(releaseOld)
	<-oldDone
	close(releaseNew)
	<-newDone
	got := f.m.GetMetricsCapability(f.id)
	t.Logf("capability after both: %+v", got)
	testza.AssertTrue(t, got.HasPrometheus, "the newer detection was dropped for the older: %+v", got)
}

// Everything at once, at any moment: connect, disconnect, reload, activate,
// deactivate, retry, calls, outages, shutdown.
func TestReview_ChurnLeavesNothing(t *testing.T) {
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	crdRediscoverDebounce = 20 * time.Millisecond
	outs := map[string]*clustertest.Outage{}
	urls := map[string]string{}
	for _, n := range []string{"a", "b", "c"} {
		outs[n] = clustertest.Serve(t, syntheticAPI())
		urls[n] = outs[n].URL()
	}
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", urls))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	ids := map[string]string{}
	for _, kc := range m.ListContexts() {
		ids[kc.Name] = string(kc.ID)
	}
	time.Sleep(200 * time.Millisecond)
	before := runtime.NumGoroutine()
	ctx := context.Background()
	stop := time.Now().Add(20 * time.Second)
	var wg sync.WaitGroup
	for n, id := range ids {
		for w := range 3 {
			wg.Go(func() {
				rnd := rand.New(rand.NewPCG(uint64(w), uint64(n[0])))
				for time.Now().Before(stop) {
					switch rnd.IntN(8) {
					case 0:
						_ = m.Connect(ctx, id)
					case 1:
						_ = m.Disconnect(id)
					case 2:
						_ = m.Activate(ctx, id)
					case 3:
						m.Deactivate(id)
					case 4:
						if w == 0 {
							outs[n].Silence()
						}
					case 5:
						if w == 0 {
							outs[n].Refuse()
						}
					case 6:
						if w == 0 {
							outs[n].Restore()
						}
					case 7:
						go func() { _ = linkFixture{m: m, id: id}.listPods(ctx) }()
						if w == 0 && n == "a" {
							_ = m.LoadKubeconfigs(nil)
						}
					}
					time.Sleep(time.Duration(rnd.IntN(60)) * time.Millisecond)
				}
			})
		}
	}
	wg.Wait()
	for _, o := range outs {
		o.Restore()
	}
	for _, id := range ids {
		testza.AssertNoError(t, m.Connect(ctx, id))
	}
	for n, id := range ids {
		f := linkFixture{m: m, log: log, id: id}
		f.await(t, StatusConnected)
		st := log.statuses(id)
		testza.AssertEqual(t, "connected", st[len(st)-1], n)
		p := log.on("status:" + id + ":problem")
		if len(p) > 0 {
			last, _ := p[len(p)-1].(*Problem)
			testza.AssertTrue(t, last == nil, "%s: connected, but the last problem event is %v", n, last)
		}
		testza.AssertNoError(t, f.listPods(ctx))
	}
	testza.AssertNoError(t, m.DisconnectAll())
	for _, id := range ids {
		st := log.statuses(id)
		testza.AssertEqual(t, "disconnected", st[len(st)-1])
	}
	after := 0
	for range 300 {
		time.Sleep(100 * time.Millisecond)
		if after = runtime.NumGoroutine(); after <= before {
			break
		}
	}
	t.Logf("goroutines %d -> %d", before, after)
	if after > before+2 {
		buf := make([]byte, 1<<20)
		t.Fatalf("%s", buf[:runtime.Stack(buf, true)])
	}
}
