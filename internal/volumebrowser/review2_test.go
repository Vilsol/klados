package volumebrowser

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// Browser pods on two clusters, one of them down: stopping one of the dead
// cluster's is refused at once (no RPC of it names a context, so nothing
// else bounds it), and closing klados still deletes the live cluster's.
func TestReview2_ADeadClusterDoesNotKeepBrowserPodsAlive(t *testing.T) {
	var mu sync.Mutex
	deleted := map[string]bool{}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleted[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = true
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success","gitVersion":"v1"}`))
	})
	dead, live := clustertest.Serve(t, api), clustertest.Serve(t, api)
	dead.Refuse()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"dead": dead.URL(), "live": live.URL()}))
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	mgr.QuickMonitorForTest()
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	defer func() { _ = mgr.DisconnectAll() }()
	vb := NewManager(context.Background(), mgr, "session")
	ids := map[string]string{}
	for _, kc := range mgr.ListContexts() {
		id := string(kc.ID)
		ids[kc.Name] = id
		testza.AssertNoError(t, mgr.Connect(context.Background(), id))
		for _, n := range []string{"1", "2", "3"} {
			testza.AssertNoError(t, vb.tracker.Add(&ManagedPod{ID: kc.Name + n, ContextName: id, Namespace: "default", PodName: kc.Name + n, PVCName: n}))
		}
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		a, _ := mgr.ConnectionState(ids["dead"])
		b, _ := mgr.ConnectionState(ids["live"])
		if a == cluster.StatusError && b == cluster.StatusConnected {
			break
		}
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err := vb.Stop(ctx, "dead1")
	cancel()
	t.Logf("Stop for a cluster known to be down: %s (it had 8 s), %v", time.Since(start), err)
	testza.AssertTrue(t, time.Since(start) < 2*time.Second)

	// VolumeBrowserService.Shutdown.
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = vb.StopAll(ctx)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("deleted at shutdown: %v", deleted)
	testza.AssertEqual(t, map[string]bool{"live1": true, "live2": true, "live3": true}, deleted)
}
