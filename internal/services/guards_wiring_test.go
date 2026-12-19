package services

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	kfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// recordingConn is an exec websocket that keeps what the server writes.
type recordingConn struct {
	mu     sync.Mutex
	writes []string
}

func (c *recordingConn) ReadMessage() (int, []byte, error) {
	time.Sleep(10 * time.Millisecond)
	return 0, nil, errors.New("closed")
}

func (c *recordingConn) WriteMessage(_ int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, string(data))
	return nil
}

func (c *recordingConn) SetWriteDeadline(time.Time) error { return nil }

func (c *recordingConn) WriteControl(_ int, data []byte, _ time.Time) error {
	return c.WriteMessage(0, data)
}

// AppService.Startup wires the exec guard: a shell on a cluster that is
// read-only is refused when it attaches, with the reason naming the
// cluster (mutant N15).
func TestStartup_WiresTheExecGuard(t *testing.T) {
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("KUBECONFIG", writeFile(t, dir, "kube.yaml", multiContextKubeconfig("https://prod.invalid:6443", "prod")))
	xdg.Reload()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := config.DefaultConfig()
	cfg.ReadOnly = true
	a := NewAppService(cfg, sessiontest.New(t), ctx, nil, nil)
	a.DisablePortForwarding()
	testza.AssertNoError(t, a.Startup(ctx))
	t.Cleanup(func() { _ = a.Shutdown() })

	id := idFrom(t, a.ClusterManager(), "prod", filepath.Join(dir, "kube.yaml"))
	a.ClusterManager().SetConnectionForTest(id, &cluster.Connection{Clientset: kfake.NewSimpleClientset(), Config: &rest.Config{Host: "https://prod.invalid:6443"}})
	sid, err := a.ExecManager().OpenSession(id, "default", "web", "app", "sh")
	testza.AssertNoError(t, err)
	conn := &recordingConn{}
	a.ExecManager().HandleConn(sid, conn)
	conn.mu.Lock()
	defer conn.mu.Unlock()
	testza.AssertGreater(t, len(conn.writes), 0)
	testza.AssertContains(t, conn.writes[len(conn.writes)-1], `shell closed: cluster "prod" is read-only`)
}

// A bulk action refused on a read-only cluster names it by its display name,
// never by its id (mutant N26).
func TestBulk_RefusalNamesTheClusterByItsDisplayName(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{}}`, `,"readOnly":true`)
	_, err := NewBulkForApp(p.app).Run(context.Background(), BulkDelete, BulkRequest{Context: p.cID, GVR: "core.v1.pods", Targets: []BulkTarget{{UID: "u1", Namespace: "default", Name: "web"}}})
	var refusal *ReadOnlyError
	testza.AssertTrue(t, errors.As(err, &refusal), err)
	testza.AssertEqual(t, `deleting refused: cluster "prod · c.yaml" is read-only`, err.Error())
}

// The disconnect of a cluster a kubeconfig reload left less protected goes
// through the cluster service, so the session forgets the connection too
// (review R5, mutant N11).
func TestHeld_DisconnectGoesThroughTheClusterService(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	testza.AssertNoError(t, p.svc.Connect(p.cID))
	p.breakB(t, "no longer defines prod")
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	p.restoreB(t)
	testza.AssertFalse(t, p.connected(p.cID))
	p.app.session.Read(func(s *session.Session) {
		testza.AssertNotContains(t, s.ConnectedClusters, p.cID)
		testza.AssertNotContains(t, s.ConnectedClusters, "prod")
	})
}
