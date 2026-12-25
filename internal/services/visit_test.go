package services

import (
	"context"
	"fmt"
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
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/testenv"
)

// visited is a service over the one context of that kubeconfig, which tells how
// often it began to connect.
func visited(t *testing.T, kubeconfig string) (svc *ClusterService, id string, began func() int) {
	t.Helper()
	t.Setenv("KUBECONFIG", kubeconfig)
	var mu sync.Mutex
	n := 0
	mgr := cluster.NewManager(func(topic string, data any) {
		if mu.Lock(); strings.HasSuffix(topic, ":connection") && data == "connecting" {
			n++
		}
		mu.Unlock()
	}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	svc = &ClusterService{appService: &AppService{clusterMgr: mgr}, session: sessiontest.New(t), ctx: t.Context()}
	return svc, idOf(t, mgr, "test-context"), func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

func (c *ClusterService) only() cluster.KubeContext { return c.ListContexts()[0] }

func (c *ClusterService) saved() (connected []string) {
	c.session.Read(func(s *session.Session) { connected = slices.Clone(s.ConnectedClusters) })
	return connected
}

func TestVisit_ConnectsOnceWhatTheUserDidNotDisconnect(t *testing.T) {
	svc, id, began := visited(t, writeTestKubeconfig(t))
	var windows sync.WaitGroup
	for range 5 {
		windows.Go(func() { testza.AssertNoError(t, svc.Visit(id)) })
	}
	windows.Wait()
	testza.AssertEqual(t, 1, began())
	testza.AssertEqual(t, []string{id}, svc.saved())

	testza.AssertNoError(t, svc.Disconnect(id))
	testza.AssertTrue(t, svc.only().ByHand)
	testza.AssertNoError(t, svc.Visit(id))
	testza.AssertEqual(t, cluster.StatusDisconnected, svc.only().Status)
	testza.AssertEqual(t, 1, began())

	testza.AssertNoError(t, svc.Connect(id))
	testza.AssertFalse(t, svc.only().ByHand)
	testza.AssertEqual(t, 2, began())
}

func TestVisit_DoesNotTryAgainWhatFailed(t *testing.T) {
	path := writeTestKubeconfig(t)
	good, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	bad := strings.Replace(string(good), "    server:", "    certificate-authority: /nonexistent\n    server:", 1)
	testza.AssertNoError(t, os.WriteFile(path, []byte(bad), 0o600))
	svc, id, began := visited(t, path)
	svc.manager().OnLoad(svc.appService.links.failed.Clear)
	testza.AssertNotNil(t, svc.Visit(id))
	testza.AssertNoError(t, svc.Visit(id))
	testza.AssertEqual(t, 1, began())
	kc := svc.only()
	testza.AssertEqual(t, cluster.StatusError, kc.Status)
	testza.AssertEqual(t, cluster.ProblemKubeconfig, kc.Problem.Kind)
	testza.AssertContains(t, kc.Problem.Message, "/nonexistent")
	testza.AssertNotNil(t, svc.Connect(id), "the user may")
	testza.AssertEqual(t, 2, began())

	testza.AssertNoError(t, os.WriteFile(path, good, 0o600))
	svc.manager().ReloadKubeconfigs(nil)
	testza.AssertEqual(t, cluster.StatusDisconnected, svc.only().Status)
	testza.AssertNoError(t, svc.Visit(id))
	testza.AssertEqual(t, cluster.StatusConnecting, svc.only().Status)
}

// A credential plugin that failed may open a login in the browser each time: going
// about in klados does not start it again, Retry does.
func TestVisit_AsksForNoLoginAgain(t *testing.T) {
	api := newTunnelCluster(t)
	runs := filepath.Join(t.TempDir(), "runs")
	user := fmt.Sprintf(`{exec: {apiVersion: client.authentication.k8s.io/v1, interactiveMode: Never, command: sh, args: ["-c", "echo run >> %s; exit 1"]}}`, runs)
	svc, id, _ := visited(t, clustertest.Kubeconfig(t, user, map[string]string{"test-context": api.net.URL()}))
	ran := func() int {
		data, _ := os.ReadFile(runs)
		return strings.Count(string(data), "run")
	}
	testza.AssertNoError(t, svc.Visit(id))
	testenv.Eventually(t, "the login to fail", func() bool {
		kc := svc.only()
		return kc.Status == cluster.StatusError && kc.Problem != nil && kc.Problem.Kind == cluster.ProblemCredentials
	})
	before := ran()
	testza.AssertGreater(t, before, 0)
	for range 3 {
		testza.AssertNoError(t, svc.Visit(id))
		testza.AssertNoError(t, svc.Activate(id))
		time.Sleep(200 * time.Millisecond)
		testza.AssertNoError(t, svc.Deactivate(id))
	}
	testza.AssertEqual(t, before, ran())
	testza.AssertNoError(t, svc.Connect(id))
	testenv.Eventually(t, "the login that the user asks for", func() bool { return ran() > before })
}

// The user disconnects it while a visit of another window connects it.
func TestVisit_DisconnectedMeanwhile(t *testing.T) {
	svc, id, _ := visited(t, writeTestKubeconfig(t))
	entered, release := make(chan struct{}), make(chan struct{})
	svc.manager().OnConnect(func(string) {
		close(entered)
		<-release
	})
	var calls sync.WaitGroup
	calls.Go(func() { testza.AssertNoError(t, svc.Visit(id)) })
	<-entered
	calls.Go(func() { testza.AssertNoError(t, svc.Disconnect(id)) })
	time.Sleep(50 * time.Millisecond) // it may not come before the visit is through
	close(release)
	calls.Wait()
	kc := svc.only()
	testza.AssertEqual(t, cluster.StatusDisconnected, kc.Status)
	testza.AssertTrue(t, kc.ByHand)
	testza.AssertLen(t, svc.saved(), 0, "the next start connects it")
}

// A klados that takes over from another one starts the port-forwards, but for
// those of a cluster that its user disconnected.
func TestForwardContexts_NotWhatTheUserDisconnected(t *testing.T) {
	svc, id, _ := visited(t, writeTestKubeconfig(t))
	app := svc.appService
	app.config = config.DefaultConfig()
	app.config.PortForwards = map[string][]config.SavedPortForward{id: {{ID: "f", Enabled: true}}}
	testza.AssertEqual(t, []string{id}, app.forwardContexts(""))
	testza.AssertNoError(t, svc.Disconnect(id))
	testza.AssertLen(t, app.forwardContexts(""), 0)
}
