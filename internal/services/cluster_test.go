package services

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/volumebrowser"
	"github.com/adrg/xdg"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
)

func noopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError + 10}))
}

func writeTestKubeconfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config")
	content := `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://127.0.0.1:6443
  name: test-cluster
contexts:
- context:
    cluster: test-cluster
    user: test-user
    namespace: default
  name: test-context
current-context: test-context
users:
- name: test-user
  user:
    token: fake-token
`
	testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func setupClusterService(t *testing.T) (*ClusterService, *session.Session) {
	t.Helper()
	p := writeTestKubeconfig(t)
	t.Setenv("KUBECONFIG", p)

	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))

	sess := sessiontest.New(t)

	appSvc := &AppService{clusterMgr: mgr}
	svc := &ClusterService{
		appService: appSvc,
		session:    sess,
	}

	return svc, sess
}

// idOf is the id of the only loaded context named name: config and session
// state is stored under it.
func idOf(t *testing.T, mgr *cluster.Manager, name string) string {
	t.Helper()
	id, match := mgr.ResolveName(name)
	testza.AssertEqual(t, cluster.NameUnique, match, name)
	return string(id)
}

func TestClusterService_ListContexts(t *testing.T) {
	svc, _ := setupClusterService(t)

	contexts := svc.ListContexts()
	testza.AssertTrue(t, len(contexts) > 0)
	testza.AssertEqual(t, "test-context", contexts[0].Name)
}

func TestClusterService_SwitchNamespace(t *testing.T) {
	svc, sess := setupClusterService(t)
	id := idOf(t, svc.manager(), "test-context")

	testza.AssertNoError(t, svc.SwitchNamespace(id, "kube-system"))

	testza.AssertEqual(t, "kube-system", sess.ActiveNamespaces[id])
	testza.AssertEqual(t, "kube-system", svc.GetActiveNamespace(id))
}

func TestClusterService_GetStatusDisconnected(t *testing.T) {
	svc, _ := setupClusterService(t)

	status := svc.GetStatus(idOf(t, svc.manager(), "test-context"))
	testza.AssertEqual(t, cluster.StatusDisconnected, status)
}

func TestClusterService_DisconnectUpdatesSession(t *testing.T) {
	svc, sess := setupClusterService(t)

	sess.ConnectedClusters = []string{idOf(t, svc.manager(), "test-context"), "other"}

	testza.AssertNoError(t, svc.Disconnect(idOf(t, svc.manager(), "test-context")))

	testza.AssertEqual(t, []string{"other"}, sess.ConnectedClusters)
}

// The pods of its volume browsers go before the connection that deletes them.
func TestClusterService_DisconnectStopsVolumeBrowsers(t *testing.T) {
	svc, _ := setupClusterService(t)
	id := idOf(t, svc.manager(), "test-context")
	claim := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": map[string]any{"name": "data", "namespace": "default"},
		"spec":     map[string]any{"accessModes": []any{"ReadWriteMany"}},
		"status":   map[string]any{"phase": "Bound"},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{{Version: "v1", Resource: "pods"}: "PodList"}, claim)
	svc.manager().SetConnectionForTest(id, &cluster.Connection{Dynamic: dyn})
	vbm := volumebrowser.NewManager(t.Context(), svc.manager(), "session", t.TempDir())
	svc.appService.volumeBrowserManager = vbm
	svc.ctx = t.Context()
	_, err := vbm.Spawn(t.Context(), volumebrowser.SpawnRequest{ContextName: id, Namespace: "default", PVCName: "data"}, config.VolumeBrowserConfig{})
	testza.AssertNoError(t, err)

	testza.AssertNoError(t, svc.Disconnect(id))
	left, err := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).List(t.Context(), metav1.ListOptions{})
	testza.AssertNoError(t, err)
	testza.AssertLen(t, left.Items, 0)
	testza.AssertLen(t, vbm.ListManaged(""), 0)
}

func TestAppendUnique(t *testing.T) {
	result := appendUnique([]string{"a", "b"}, "b")
	testza.AssertEqual(t, []string{"a", "b"}, result)

	result = appendUnique([]string{"a", "b"}, "c")
	testza.AssertEqual(t, []string{"a", "b", "c"}, result)
}

func TestRemoveString(t *testing.T) {
	result := removeString([]string{"a", "b", "c"}, "b")
	testza.AssertEqual(t, []string{"a", "c"}, result)

	result = removeString([]string{"a"}, "x")
	testza.AssertEqual(t, []string{"a"}, result)
}

func writeSecondKubeconfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config2")
	content := `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://127.0.0.2:6443
  name: second-cluster
contexts:
- context:
    cluster: second-cluster
    user: second-user
  name: second-context
current-context: second-context
users:
- name: second-user
  user:
    token: fake-token-2
`
	testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func setupClusterServiceWithConfig(t *testing.T) (*ClusterService, *config.Config) {
	t.Helper()
	p := writeTestKubeconfig(t)
	t.Setenv("KUBECONFIG", p)

	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))

	sess := sessiontest.New(t)

	cfg := config.DefaultConfig()
	appSvc := &AppService{clusterMgr: mgr, config: cfg}
	svc := &ClusterService{
		appService: appSvc,
		session:    sess,
		ctx:        context.Background(),
	}

	return svc, cfg
}

func TestRemoveKubeconfigPath_RemovesAndReloads(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)

	second := writeSecondKubeconfig(t)
	_, err := svc.AddKubeconfigPath(second)
	testza.AssertNoError(t, err)

	contexts, err := svc.RemoveKubeconfigPath(second)
	testza.AssertNoError(t, err)

	for _, p := range cfg.KubeconfigPaths {
		testza.AssertNotEqual(t, second, p)
	}
	for _, kc := range contexts {
		testza.AssertNotEqual(t, "second-context", kc.Name)
	}
}

func TestRemoveKubeconfigPath_NoOpWhenAbsent(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)

	before := len(cfg.KubeconfigPaths)
	contexts, err := svc.RemoveKubeconfigPath("/nonexistent/path/config")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, before, len(cfg.KubeconfigPaths))
	testza.AssertTrue(t, len(contexts) > 0)
}

func TestRemoveKubeconfigPath_RejectsDefault(t *testing.T) {
	svc, _ := setupClusterServiceWithConfig(t)

	defaultPath := writeTestKubeconfig(t)
	t.Setenv("KUBECONFIG", defaultPath)

	_, err := svc.RemoveKubeconfigPath(defaultPath)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "cannot forget default kubeconfig path")
}

func TestRemoveKubeconfigPath_PrunesClusterPrefs(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)

	second := writeSecondKubeconfig(t)
	_, err := svc.AddKubeconfigPath(second)
	testza.AssertNoError(t, err)

	id := idOf(t, svc.manager(), "second-context")
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		if c.Clusters == nil {
			c.Clusters = make(map[string]*config.ClusterPrefs)
		}
		c.Clusters[id] = &config.ClusterPrefs{}
	}))

	_, err = svc.RemoveKubeconfigPath(second)
	testza.AssertNoError(t, err)

	cfg.Read(func(c *config.Config) {
		_, exists := c.Clusters[id]
		testza.AssertFalse(t, exists)
	})
}

func TestSupersedes(t *testing.T) {
	a := contextIdentity{server: "https://a.invalid:6443", user: "admin"}
	b := contextIdentity{server: "https://b.invalid:6443", user: "admin"}
	newC := map[string]contextIdentity{"x": a, "y": a}
	cases := []struct {
		name     string
		existing map[string]contextIdentity
		want     bool
	}{
		{"same name, server and user", map[string]contextIdentity{"x": a}, true},
		{"all contexts covered", map[string]contextIdentity{"x": a, "y": a}, true},
		{"one context missing", map[string]contextIdentity{"x": a, "z": a}, false},
		{"same name, other server", map[string]contextIdentity{"x": b}, false},
		{"same name and server, other user", map[string]contextIdentity{"x": {server: a.server, user: "dev"}}, false},
		{"no server", map[string]contextIdentity{"x": {user: "admin"}}, false},
		{"empty", map[string]contextIdentity{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testza.AssertEqual(t, tc.want, supersedes(newC, tc.existing))
		})
	}
}

func importableKubeconfig(ctxName, clusterName, server string) string {
	return importableKubeconfigFor(ctxName, clusterName, server, ctxName+"-user", "tok")
}

func importableKubeconfigFor(ctxName, clusterName, server, userName, token string) string {
	return `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: ` + server + `
  name: ` + clusterName + `
contexts:
- context:
    cluster: ` + clusterName + `
    user: ` + userName + `
  name: ` + ctxName + `
users:
- name: ` + userName + `
  user:
    token: ` + token + `
`
}

func countImportedPaths(paths []string, dir string) int {
	n := 0
	for _, p := range paths {
		if filepath.Dir(p) == dir {
			n++
		}
	}
	return n
}

func TestImportKubeconfigContent_ReplacesSupersededImport(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	xdg.Reload()
	importDir := filepath.Join(xdg.ConfigHome, "klados", "kubeconfigs")

	svc, cfg := setupClusterServiceWithConfig(t)

	v1 := importableKubeconfig("imported-ctx", "cluster-v1", "https://127.0.0.1:6443")
	_, err := svc.ImportKubeconfigContent(v1)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, countImportedPaths(cfg.KubeconfigPaths, importDir))

	// Re-import of the same context, server and user with a rotated token
	// (and a renamed cluster entry): replaces, does not duplicate.
	v2 := importableKubeconfigFor("imported-ctx", "cluster-v2", "https://127.0.0.1:6443", "imported-ctx-user", "rotated")
	_, err = svc.ImportKubeconfigContent(v2)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, countImportedPaths(cfg.KubeconfigPaths, importDir))

	id := idOf(t, svc.manager(), "imported-ctx")
	testza.AssertNoError(t, svc.manager().Connect(context.Background(), id))
	conn, err := svc.manager().GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, conn.Config.BearerToken == "rotated", "the re-imported credentials are used")
}

func TestImportKubeconfigContent_ReconnectsConnectedContext(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	xdg.Reload()

	svc, _ := setupClusterServiceWithConfig(t)

	v1 := importableKubeconfig("imported-ctx", "cluster-v1", "https://127.0.0.1:6443")
	_, err := svc.ImportKubeconfigContent(v1)
	testza.AssertNoError(t, err)

	id := idOf(t, svc.manager(), "imported-ctx")
	testza.AssertNoError(t, svc.manager().Connect(context.Background(), id))
	conn, err := svc.manager().GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "https://127.0.0.1:6443", conn.Config.Host)

	v2 := importableKubeconfigFor("imported-ctx", "cluster-v1", "https://127.0.0.1:6443", "imported-ctx-user", "rotated")
	_, err = svc.ImportKubeconfigContent(v2)
	testza.AssertNoError(t, err)

	conn2, err := svc.manager().GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, conn2 != conn, "the connection was rebuilt")
	testza.AssertTrue(t, conn2.Config.BearerToken == "rotated", "the reconnect uses the re-imported credentials")
}

func TestGetClusterInfo_Disconnected(t *testing.T) {
	svc, _ := setupClusterServiceWithConfig(t)

	info, err := svc.GetClusterInfo(idOf(t, svc.manager(), "test-context"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "test-context", info.Context.Name)
	testza.AssertEqual(t, "https://127.0.0.1:6443", info.ServerURL)
	testza.AssertEqual(t, CapabilityUnknown, info.MetricsServer)
	testza.AssertEqual(t, "", info.PrometheusURL)
}

func TestGetClusterInfo_ConfiguredPrometheus(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)

	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		if c.Metrics == nil {
			c.Metrics = make(map[string]*config.MetricsConfig)
		}
		c.Metrics[idOf(t, svc.manager(), "test-context")] = &config.MetricsConfig{PrometheusURL: "http://prometheus.example.com"}
	}))

	info, err := svc.GetClusterInfo(idOf(t, svc.manager(), "test-context"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "http://prometheus.example.com", info.PrometheusURL)
	testza.AssertEqual(t, "configured", info.PrometheusSource)
}

func TestGetClusterInfo_SaysWhatIsUsed(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	mgr := svc.manager()
	id := idOf(t, mgr, "test-context")
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{id: {Metrics: &config.MetricsConfig{PrometheusURL: "http://mine"}}}
	}))
	conn := &cluster.Connection{Clientset: kfake.NewSimpleClientset()}
	conn.Status = cluster.StatusConnected
	mgr.SetConnectionForTest(id, conn)
	want := func(server CapabilityState, url, source string) {
		t.Helper()
		info, err := svc.GetClusterInfo(id)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, []string{string(server), url, source}, []string{string(info.MetricsServer), info.PrometheusURL, info.PrometheusSource})
	}
	want(CapabilityUnknown, "http://mine", "configured") // nothing is detected yet
	mgr.SetMetricsCapability(id, metrics.MetricsCapability{HasPrometheus: true, PrometheusURL: "http://mine"})
	want(CapabilityUnavailable, "http://mine", "configured")
	mgr.SetMetricsCapability(id, metrics.MetricsCapability{HasMetricsServer: true, HasPrometheus: true, PrometheusURL: "http://other"})
	want(CapabilityAvailable, "http://other", "detected")
	mgr.SetMetricsCapability(id, metrics.MetricsCapability{HasMetricsServer: true})
	want(CapabilityAvailable, "", "")
}
