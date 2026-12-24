package services

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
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
func slowPlugin(t *testing.T, svc *PluginService, name string, release <-chan struct{}) (began <-chan struct{}) {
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
	loading := make(chan struct{})
	begin := sync.OnceFunc(func() { close(loading) })
	svc.loadFn = func(dir string) (*plugin.LoadedPlugin, error) {
		if filepath.Base(dir) == name {
			begin()
			<-release
		}
		return loaded[dir].p, loaded[dir].err
	}
	svc.loadWait = time.Second
	return loading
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
	began := slowPlugin(t, svc, "slow", release)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	<-began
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
	testza.AssertContains(t, msg, `another plugin is called "same"`)
}

// announced are the plugin counts the frontend was told of.
type announced struct {
	mu     sync.Mutex
	counts []int
}

func announcements(svc *PluginService) *announced {
	a := &announced{}
	svc.appService.emit = func(name string, data any) {
		if name == "plugins:loaded" {
			a.mu.Lock()
			a.counts = append(a.counts, data.(int))
			a.mu.Unlock()
		}
	}
	return a
}

func (a *announced) all() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]int(nil), a.counts...)
}

// loopingModule is the least module whose _initialize never returns: it
// compiles in no time, which a guest built from Go does not.
var loopingModule = func() []byte {
	section := func(id byte, body ...byte) []byte { return append([]byte{id, byte(len(body))}, body...) }
	export := func(name string, kind, index byte) []byte {
		return append(append([]byte{byte(len(name))}, name...), kind, index)
	}
	exports := []byte{5}
	for i, name := range []string{"plugin_alloc", "plugin_free", "plugin_abi_version", "_initialize"} {
		exports = append(exports, export(name, 0, byte(min(i, 3)))...)
	}
	exports = append(exports, export("memory", 2, 0)...)
	m := []byte("\x00asm\x01\x00\x00\x00")
	// Types: () -> () and () -> i32.
	m = append(m, section(1, 2, 0x60, 0, 0, 0x60, 0, 1, 0x7f)...)
	m = append(m, section(3, 4, 0, 0, 1, 0)...)
	m = append(m, section(5, 1, 0, 1)...)
	m = append(m, section(7, exports...)...)
	// Bodies: nothing, nothing, i32.const 0, loop br 0 end.
	return append(m, section(10, 4, 2, 0, 0x0b, 2, 0, 0x0b, 4, 0, 0x41, 0, 0x0b, 7, 0, 0x03, 0x40, 0x0c, 0, 0x0b, 0x0b)...)
}()

func wasmPlugin(t *testing.T, dir, name string, module []byte) {
	t.Helper()
	writePlugin(t, filepath.Join(dir, name), baseManifest(name, map[string]any{
		"permissions": podGet,
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}, "listColumns": []any{column("c", "core.v1.pods")}},
	}))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name, "plugin.wasm"), module, 0o644))
}

// A guest that hangs while it initialises holds up neither klados nor the
// plugins after it, and each plugin that becomes active after the start is
// announced, however late.
func TestAHangingModuleDoesNotHideThePluginsAfterIt(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := installed(t, "c-ok")
	wasmPlugin(t, dir, "a-hangs", loopingModule)
	wasmPlugin(t, dir, "b-broken", []byte("no module"))
	svc.startupWait = time.Millisecond
	told := announcements(svc)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	realtimetest.Eventually(t, "what the other plugins come to", func() bool {
		b, _ := statusOf(svc, "b-broken")
		c, _ := statusOf(svc, "c-ok")
		return b == string(plugin.StatusErrored) && c == string(plugin.StatusActive)
	})
	status, _ := statusOf(svc, "a-hangs")
	testza.AssertEqual(t, string(plugin.StatusActive), status, "the module that hangs is still starting")
	realtimetest.Eventually(t, "all three are announced", func() bool {
		c := told.all()
		return len(c) > 0 && c[len(c)-1] == 3
	})
	before := len(told.all())
	realtimetest.Eventually(t, "the module that hangs is given up", func() bool {
		status, msg := statusOf(svc, "a-hangs")
		return status == string(plugin.StatusErrored) && strings.Contains(msg, "_initialize")
	})
	realtimetest.Eventually(t, "that is announced", func() bool { return len(told.all()) > before })
	testza.AssertEqual(t, 1, len(svc.GetPluginListColumns("core.v1.pods")))
}

// A plugin that was uninstalled while it loaded, or while its module started,
// stays gone.
func TestUninstalledWhileLoadingStaysGone(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := installed(t, "slow")
	wasmPlugin(t, dir, "starting", loopingModule)
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	svc.startupWait = time.Millisecond
	p := mustLoadFrom(t, filepath.Join(dir, "slow"))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	realtimetest.Eventually(t, "both are listed", func() bool { return len(svc.ListPlugins()) == 2 })
	svc.lc.Lock()
	start := svc.starts["starting"]
	svc.lc.Unlock()
	testza.AssertNotNil(t, start)
	testza.AssertNoError(t, svc.UninstallPlugin("starting"))
	testza.AssertNoError(t, svc.UninstallPlugin("slow"))
	testza.AssertNil(t, svc.adopt(loadResult{dir: filepath.Join(svc.pluginsDir, "slow"), p: p}))
	close(release)
	testza.AssertEqual(t, 0, len(svc.ListPlugins()))
	testza.AssertEqual(t, 0, len(svc.GetPluginListColumns("core.v1.pods")))
	_, running := svc.runtime("starting")
	testza.AssertFalse(t, running)
}

func mustLoadFrom(t *testing.T, dir string) *plugin.LoadedPlugin {
	t.Helper()
	loader, err := plugin.NewLoader(filepath.Dir(dir))
	testza.AssertNoError(t, err)
	p, err := loader.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	return p
}

// Quitting does not wait for a reload whose plugin never finishes loading.
func TestShutdownDoesNotWaitForAReload(t *testing.T) {
	svc, _ := newTestPluginService(t)
	installed(t, "slow")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	defer close(release)
	svc.startupWait = time.Millisecond
	reloading := make(chan struct{})
	svc.appService.emit = func(name string, _ any) {
		if name == "plugin:reloading" {
			close(reloading)
		}
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	realtimetest.Eventually(t, "it is listed", func() bool { return len(svc.ListPlugins()) == 1 })
	reloaded := make(chan error, 1)
	go func() { reloaded <- svc.ReloadPlugin("slow") }()
	<-reloading
	testza.AssertNoError(t, svc.Shutdown())
	testza.AssertErrorIs(t, <-reloaded, errQuitting)
}

// A plugin that was loading and is reloaded is there once, active.
func TestReloadingAPluginThatIsStillLoading(t *testing.T) {
	svc, _ := newTestPluginService(t)
	installed(t, "slow", "z-ok")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	p := mustLoad(t, svc, "slow")
	close(release)
	testza.AssertNoError(t, svc.ReloadPlugin("slow"))
	svc.adopt(loadResult{dir: filepath.Join(svc.pluginsDir, "slow"), p: p})
	status, msg := statusOf(svc, "slow")
	testza.AssertEqual(t, string(plugin.StatusActive), status, msg)
	testza.AssertEqual(t, 2, len(svc.ListPlugins()))
	testza.AssertEqual(t, 2, len(svc.GetPluginListColumns("core.v1.pods")))
}

// What is off is what the user sees: not a name that no plugin has.
func TestDisablingWhatIsNotThere(t *testing.T) {
	svc, cfg := newTestPluginService(t)
	testza.AssertNotNil(t, svc.DisablePlugin("no-such"))
	cfg.Read(func(c *config.Config) { testza.AssertLen(t, c.DisabledPlugins, 0) })
}
