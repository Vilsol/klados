package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/resource"
)

const minimalManifest = `{
  "schemaVersion": 1,
  "name": "test-plugin",
  "version": "0.1.0",
  "displayName": "Test Plugin",
  "minHostVersion": "1.0.0"
}`

func newTestPluginService(t *testing.T) (*PluginService, *config.Config) {
	t.Helper()

	pluginsDir := t.TempDir()

	loader, err := plugin.NewLoader(pluginsDir)
	testza.AssertNoError(t, err)

	resRegistry, err := resource.NewRegistry()
	testza.AssertNoError(t, err)

	resourceSvc := &ResourceService{
		registry:    resRegistry,
		enricherReg: resource.NewEnricherRegistry(),
	}

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Plugin storage lives under XDG_DATA_HOME whatever pluginsDir is, and a
	// leftover plugin dir there shows up in a later test's plugin list.
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(func() { xdg.Reload() })

	cfg, err := config.Load()
	testza.AssertNoError(t, err)

	appSvc := NewAppService(cfg, nil, context.Background(), nil, nil)

	svc := &PluginService{
		appService:  appSvc,
		resourceSvc: resourceSvc,
		loader:      loader,
		registry:    plugin.NewRegistry(context.Background()),
		pluginDirs:  make(map[string]string),
		pluginPerms: make(map[string]plugin.PermissionSet),
		storages:    make(map[string]*plugin.PluginStorage),
		runtimes:    make(map[string]*plugin.WasmRuntime),
		enrichment:  plugin.NewEnrichment(context.Background()),
		pluginsDir:  pluginsDir,
		ctx:         context.Background(),
	}
	return svc, cfg
}

func TestInstallPlugin_OCI_AuthError(t *testing.T) {
	svc, _ := newTestPluginService(t)
	svc.pullFn = func(ref, destDir string, opts plugin.RemoteOpts) error {
		return plugin.ErrAuthRequired
	}

	err := svc.InstallPlugin("oci://ghcr.io/test/plugin:v1")
	testza.AssertTrue(t, errors.Is(err, plugin.ErrAuthRequired))
}

func TestInstallPlugin_OCI_Success(t *testing.T) {
	svc, _ := newTestPluginService(t)
	svc.pullFn = func(ref, destDir string, opts plugin.RemoteOpts) error {
		pluginDir := filepath.Join(destDir, "test-plugin")
		testza.AssertNoError(t, os.MkdirAll(pluginDir, 0o755))
		return os.WriteFile(filepath.Join(pluginDir, "manifest.json"), []byte(minimalManifest), 0o644)
	}

	err := svc.InstallPlugin("oci://ghcr.io/test/plugin:v1")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, svc.pluginDirs["test-plugin"] != "")
}

func TestInstallPlugin_OCI_InsecureFlag(t *testing.T) {
	svc, cfg := newTestPluginService(t)
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.InsecureRegistries = []string{"localhost:5000"}
	}))

	var capturedOpts plugin.RemoteOpts
	svc.pullFn = func(ref, destDir string, opts plugin.RemoteOpts) error {
		capturedOpts = opts
		return plugin.ErrAuthRequired // stop after opts captured
	}

	_ = svc.InstallPlugin("oci://localhost:5000/foo/bar:v1")
	testza.AssertTrue(t, capturedOpts.Insecure)
}

func TestSaveRegistryCredentials(t *testing.T) {
	svc, _ := newTestPluginService(t)

	home := t.TempDir()
	t.Setenv("HOME", home)

	err := svc.SaveRegistryCredentials("ghcr.io", "user", "token123")
	testza.AssertNoError(t, err)

	data, err := os.ReadFile(filepath.Join(home, ".docker", "config.json"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, len(data) > 0)
}

func TestAddInsecureRegistry(t *testing.T) {
	svc, cfg := newTestPluginService(t)

	testza.AssertNoError(t, svc.AddInsecureRegistry("localhost:5000"))
	testza.AssertEqual(t, []string{"localhost:5000"}, cfg.InsecureRegistries)

	// idempotent
	testza.AssertNoError(t, svc.AddInsecureRegistry("localhost:5000"))
	testza.AssertEqual(t, []string{"localhost:5000"}, cfg.InsecureRegistries)

	testza.AssertNoError(t, svc.AddInsecureRegistry("registry.internal"))
	testza.AssertEqual(t, []string{"localhost:5000", "registry.internal"}, cfg.InsecureRegistries)
}

func testPluginManifest(version string) string {
	return fmt.Sprintf(`{"schemaVersion":1,"name":"test-plugin","version":%q,"displayName":"Test Plugin","minHostVersion":"1.0.0"}`, version)
}

func packTestPlugin(t *testing.T, version string) string {
	t.Helper()
	src := t.TempDir()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "manifest.json"), []byte(testPluginManifest(version)), 0o644))
	archive, err := plugin.Pack(src, true)
	testza.AssertNoError(t, err)
	return archive
}

// awaitReload runs ReloadPlugin on the test goroutine for each watcher callback
// until the watcher has been quiet for settle.
func awaitReload(t *testing.T, svc *PluginService, reloads <-chan string) {
	t.Helper()
	select {
	case name := <-reloads:
		testza.AssertNoError(t, svc.ReloadPlugin(name))
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not trigger a reload")
	}
	for {
		select {
		case name := <-reloads:
			testza.AssertNoError(t, svc.ReloadPlugin(name))
		case <-time.After(500 * time.Millisecond):
			return
		}
	}
}

func TestInstallPlugin_ReinstallKeepsHotReload(t *testing.T) {
	svc, _ := newTestPluginService(t)
	reloads := make(chan string, 64)
	w, err := plugin.NewPluginWatcher(t.Context(), func(name string) { reloads <- name })
	testza.AssertNoError(t, err)
	svc.watcher = w
	w.Start()
	t.Cleanup(w.Stop)

	testza.AssertNoError(t, svc.InstallPlugin(packTestPlugin(t, "0.1.0")))
	testza.AssertEqual(t, "0.1.0", svc.registry.GetLoadedPlugin("test-plugin").Manifest.Version)

	testza.AssertNoError(t, svc.InstallPlugin(packTestPlugin(t, "0.2.0")))
	awaitReload(t, svc, reloads)
	testza.AssertEqual(t, "0.2.0", svc.registry.GetLoadedPlugin("test-plugin").Manifest.Version)

	manifestPath := filepath.Join(svc.pluginsDir, "test-plugin", "manifest.json")
	testza.AssertNoError(t, os.WriteFile(manifestPath, []byte(testPluginManifest("0.3.0")), 0o644))
	awaitReload(t, svc, reloads)
	testza.AssertEqual(t, "0.3.0", svc.registry.GetLoadedPlugin("test-plugin").Manifest.Version)
}

func TestFindNewPluginDir_SkipsStagingLeftovers(t *testing.T) {
	svc, _ := newTestPluginService(t)
	for _, leftover := range []string{".install-123", ".install-123.old"} {
		dir := filepath.Join(svc.pluginsDir, leftover)
		testza.AssertNoError(t, os.MkdirAll(dir, 0o755))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(minimalManifest), 0o644))
	}

	_, err := svc.findNewPluginDir()
	testza.AssertNotNil(t, err)

	testza.AssertNoError(t, os.MkdirAll(filepath.Join(svc.pluginsDir, "test-plugin"), 0o755))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(svc.pluginsDir, "test-plugin", "manifest.json"), []byte(minimalManifest), 0o644))
	dir, err := svc.findNewPluginDir()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, filepath.Join(svc.pluginsDir, "test-plugin"), dir)
}

func TestReloadPlugin_KeepsPendingStorageWrites(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := filepath.Join(svc.pluginsDir, "test-plugin")
	testza.AssertNoError(t, os.MkdirAll(dir, 0o755))
	manifest := `{"schemaVersion":1,"name":"test-plugin","version":"0.1.0","displayName":"Test Plugin","minHostVersion":"1.0.0","permissions":{"storage":true}}`
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644))
	p, err := svc.loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, svc.registry.Register(p, svc.resourceSvc.Registry()))
	svc.pluginDirs["test-plugin"] = dir
	svc.initPluginRuntime(p, svc.resourceSvc.EnricherRegistry())

	testza.AssertNoError(t, svc.SetPluginStorageKey("test-plugin", "k", "v"))
	testza.AssertNoError(t, svc.ReloadPlugin("test-plugin"))

	val, err := svc.GetPluginStorageKey("test-plugin", "k")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "v", val)
}

// Audit P-N3: commands checked the global read-only flag while bulk actions
// checked the cluster's own, so a read-only cluster still ran commands.
func TestInvokeCommand_HonoursPerClusterReadOnly(t *testing.T) {
	svc, cfg := newTestPluginService(t)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	testza.AssertNoError(t, os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
users: [{name: u, user: {}}]
contexts: [{name: kind-ro, context: {cluster: c, user: u}}]
`), 0o600))
	t.Setenv("KUBECONFIG", kubeconfig)
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	mgr.SetConnectionForTest("kind-ro", &cluster.Connection{
		KubeContext: cluster.KubeContext{Name: "kind-ro", Status: cluster.StatusConnected},
	})
	svc.appService.clusterMgr = mgr

	readOnly := true
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{"kind-ro": {ReadOnly: &readOnly}}
	}))
	testza.AssertTrue(t, errors.Is(svc.InvokeCommand("test-plugin", "go"), ErrReadOnly))

	readOnly = false
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.ReadOnly = true
		c.Clusters = map[string]*config.ClusterPrefs{"kind-ro": {ReadOnly: &readOnly}}
	}))
	err := svc.InvokeCommand("test-plugin", "go")
	testza.AssertFalse(t, errors.Is(err, ErrReadOnly), err)
}

func TestUninstallPlugin_RemovesDataDir(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.InstallPlugin(packTestPlugin(t, "0.1.0")))
	data := plugin.DataDir("test-plugin")
	testza.AssertNoError(t, os.MkdirAll(data, 0o700))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(data, "x"), []byte("x"), 0o600))

	testza.AssertNoError(t, svc.UninstallPlugin("test-plugin"))
	_, err := os.Stat(data)
	testza.AssertTrue(t, os.IsNotExist(err), err)
}
