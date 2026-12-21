package services

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// statusOf is a plugin's status and message, or "" when it is not listed.
func statusOf(svc *PluginService, name string) (status, message string) {
	for _, info := range svc.ListPlugins() {
		if info.Name == name {
			return info.Status, info.Error
		}
	}
	return "", ""
}

func installed(t *testing.T, names ...string) string {
	t.Helper()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, name := range names {
		writePlugin(t, filepath.Join(dir, name), baseManifest(name, map[string]any{
			"permissions": podGet,
			"extensions":  map[string]any{"listColumns": []any{column("c", "core.v1.pods")}, "ui": []any{"ui/"}},
		}))
		testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, name, "ui"), 0o755))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name, "ui", "a.yaml"), []byte("schema: ui/1.0\nslot: command\nid: a\naction: {label: Refresh, refresh: true}\n"), 0o644))
	}
	return dir
}

// slowPlugin makes the load of one plugin wait until release is closed. The
// others are loaded before, so theirs take no time.
func slowPlugin(t *testing.T, svc *PluginService, name string, release <-chan struct{}) {
	t.Helper()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins")
	loader, err := plugin.NewLoader(dir)
	testza.AssertNoError(t, err)
	loaded := map[string]loadResult{}
	dirs, err := loader.Dirs()
	testza.AssertNoError(t, err)
	for _, d := range dirs {
		p, err := loader.LoadPlugin(d)
		loaded[d] = loadResult{d, p, err}
	}
	svc.loadFn = func(dir string) (*plugin.LoadedPlugin, error) {
		if filepath.Base(dir) == name {
			<-release
		}
		return loaded[dir].p, loaded[dir].err
	}
	svc.loadWait = time.Second
}

// A plugin that does not finish loading keeps neither klados nor the other
// plugins from starting. It is listed as loading, and starts when it is done.
func TestStartupDoesNotWaitForASlowPlugin(t *testing.T) {
	svc, _ := newTestPluginService(t)
	installed(t, "a-slow", "b-ok", "c-ok")
	release := make(chan struct{})
	slowPlugin(t, svc, "a-slow", release)
	started := make(chan error, 1)
	go func() { started <- svc.Startup(t.Context()) }()
	select {
	case err := <-started:
		testza.AssertNoError(t, err)
	case <-time.After(60 * time.Second):
		t.Fatal("Startup waits for the slow plugin")
	}
	t.Cleanup(func() { _ = svc.Shutdown() })

	for _, name := range []string{"b-ok", "c-ok"} {
		status, _ := statusOf(svc, name)
		testza.AssertEqual(t, string(plugin.StatusActive), status, name)
	}
	status, msg := statusOf(svc, "a-slow")
	testza.AssertEqual(t, string(plugin.StatusErrored), status)
	testza.AssertContains(t, msg, "still loading")
	testza.AssertEqual(t, 2, len(svc.GetPluginListColumns("core.v1.pods")))

	close(release)
	realtimetest.Eventually(t, "the slow plugin starts", func() bool {
		status, msg := statusOf(svc, "a-slow")
		return status == string(plugin.StatusActive) && msg == ""
	})
	testza.AssertEqual(t, 3, len(svc.GetPluginListColumns("core.v1.pods")))
	testza.AssertEqual(t, 3, len(svc.ListPlugins()))
}

// klados starts even when every plugin hangs, and one disabled while it was
// loading stays off once it is loaded.
func TestDisablingAPluginThatIsStillLoading(t *testing.T) {
	svc, _ := newTestPluginService(t)
	installed(t, "slow")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	testza.AssertNoError(t, svc.DisablePlugin("slow"))
	close(release)
	svc.adopt(loadResult{dir: filepath.Join(svc.pluginsDir, "slow"), p: mustLoad(t, svc, "slow")})
	status, _ := statusOf(svc, "slow")
	testza.AssertEqual(t, string(plugin.StatusDisabled), status)
	testza.AssertEqual(t, 0, len(svc.GetPluginListColumns("core.v1.pods")))

	svc.loadFn = nil
	testza.AssertNoError(t, svc.EnablePlugin("slow"))
	status, _ = statusOf(svc, "slow")
	testza.AssertEqual(t, string(plugin.StatusActive), status)
	testza.AssertEqual(t, 1, len(svc.GetPluginListColumns("core.v1.pods")))
}

func mustLoad(t *testing.T, svc *PluginService, name string) *plugin.LoadedPlugin {
	t.Helper()
	p, err := svc.loader.LoadPlugin(filepath.Join(svc.pluginsDir, name))
	testza.AssertNoError(t, err)
	return p
}

// Nothing of a disabled plugin but its manifest is read: its templates, its
// descriptors and its module are not looked at, whatever they are.
func TestDisabledPluginIsNotLoaded(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := installed(t, "off", "on")
	testza.AssertNoError(t, syscall.Mkfifo(filepath.Join(dir, "off", "ui", "pipe.yaml"), 0o600))
	testza.AssertNoError(t, svc.appService.Config().Update(func(c *config.Config) { c.DisabledPlugins = []string{"off"} }))
	t.Cleanup(func() { _ = svc.appService.Config().Update(func(c *config.Config) { c.DisabledPlugins = nil }) })
	loads := make(chan string, 10)
	svc.loadFn = func(dir string) (*plugin.LoadedPlugin, error) {
		loads <- filepath.Base(dir)
		return svc.loader.LoadPlugin(dir)
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	close(loads)
	for name := range loads {
		testza.AssertEqual(t, "on", name)
	}
	status, _ := statusOf(svc, "off")
	testza.AssertEqual(t, string(plugin.StatusDisabled), status)
	lp := svc.registry.GetLoadedPlugin("off")
	testza.AssertEqual(t, "Plugin off", lp.Manifest.DisplayName)
	testza.AssertNil(t, lp.UI)
	testza.AssertEqual(t, 1, len(svc.GetPluginListColumns("core.v1.pods")))

	// A reload does not turn it on, and a change to its files does not reload it.
	err := svc.ReloadPlugin("off")
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "is disabled")

	testza.AssertNoError(t, os.Remove(filepath.Join(dir, "off", "ui", "pipe.yaml")))
	svc.loadFn = nil
	testza.AssertNoError(t, svc.EnablePlugin("off"))
	status, _ = statusOf(svc, "off")
	testza.AssertEqual(t, string(plugin.StatusActive), status)
	testza.AssertNotNil(t, svc.registry.GetLoadedPlugin("off").UI)
}

// A plugin still loading when klados quits does not start afterwards.
func TestShutdownWhileAPluginLoads(t *testing.T) {
	svc, _ := newTestPluginService(t)
	installed(t, "slow")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	testza.AssertNoError(t, svc.Shutdown())
	svc.adopt(loadResult{dir: filepath.Join(svc.pluginsDir, "slow"), p: mustLoad(t, svc, "slow")})
	close(release)
	status, msg := statusOf(svc, "slow")
	testza.AssertTrue(t, status == string(plugin.StatusErrored) && strings.Contains(msg, "still loading"), status+" "+msg)
}

// Two plugins of one name: the first directory has it, however long each
// took to load.
func TestPluginNamesGoByDirectoryOrder(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := installed(t)
	for _, d := range []string{"a", "b"} {
		writePlugin(t, filepath.Join(dir, d), baseManifest("same", map[string]any{"version": map[string]string{"a": "1.0.0", "b": "2.0.0"}[d]}))
	}
	svc.loadFn = func(dir string) (*plugin.LoadedPlugin, error) {
		if filepath.Base(dir) == "a" {
			time.Sleep(20 * time.Millisecond)
		}
		return svc.loader.LoadPlugin(dir)
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	testza.AssertEqual(t, "1.0.0", svc.registry.GetLoadedPlugin("same").Manifest.Version)
	status, msg := statusOf(svc, "b")
	testza.AssertEqual(t, string(plugin.StatusErrored), status)
	testza.AssertContains(t, msg, "already registered")
}
