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

// What the settings call a cluster is in every message once they are saved, and
// the frontends are told.
func TestStartup_NamesClustersAsTheSettingsDo(t *testing.T) {
	t.Setenv("KUBECONFIG", writeFile(t, t.TempDir(), "kube.yaml", multiContextKubeconfig("https://prod.invalid:6443", eksName)))
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	var onConfig func([]byte)
	told := make(chan struct{}, 8)
	emit := func(topic string, _ any) {
		switch topic {
		case "config:updated":
			onConfig(nil)
		case "kubeconfigs:updated":
			told <- struct{}{}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := NewAppService(cfg, sessiontest.Load(t), ctx, emit, func(topic string, fn func([]byte)) func() {
		testza.AssertEqual(t, "config:updated", topic)
		onConfig = fn
		return func() {}
	})
	a.DisablePortForwarding()
	testza.AssertNoError(t, a.Startup(ctx))
	cfg.SetEmit(emit)
	id := string(a.clusterMgr.ListContexts()[0].ID)

	testza.AssertNoError(t, cfg.UpdateClusterSettings(id, config.ClusterSettingsPatch{DisplayName: config.Optional[string]{Set: true, Value: new("Production")}, ReadOnly: config.Optional[bool]{Set: true, Value: new(true)}}))
	<-told
	testza.AssertContains(t, a.CheckWritable(id, "scaling").Error(), `cluster "Production" is read-only`)
}
