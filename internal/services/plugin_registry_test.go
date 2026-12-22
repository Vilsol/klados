package services

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
)

func pluginsDirOf(t *testing.T) string {
	dir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// Loading a plugin whose enricher kind is refused adds a warning to its
// entry while other goroutines list the plugins (every OpenPanel does). Run
// with -race.
func TestListPluginsWhileAPluginLoadsWithWarnings(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := filepath.Join(pluginsDirOf(t), "guest-echo")
	writePlugin(t, dir, baseManifest("guest-echo", map[string]any{
		"permissions": podGet,
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods", "core.v1.nodes"}}},
	}))
	buildGuest(t, "guest", filepath.Join(dir, "plugin.wasm"))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			n := 0
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, info := range svc.ListPlugins() {
					for _, w := range info.ConflictWarnings {
						n += len(w)
					}
				}
			}
		})
	}
	for range 5 {
		testza.AssertNoError(t, svc.ReloadPlugin("guest-echo"))
	}
	close(stop)
	wg.Wait()
	infos := svc.ListPlugins()
	testza.AssertEqual(t, 1, len(infos))
	testza.AssertEqual(t, []string{"enricher for core.v1.nodes refused: the plugin lacks get permission on it"}, infos[0].ConflictWarnings)
}

// Two plugins whose output expressions could not tell apart (one PluginKey)
// are never loaded together: the second stays listed with the reason, and
// loads once the first is gone.
func TestPluginsWithOneKeyAreNotLoadedTogether(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := pluginsDirOf(t)
	for _, name := range []string{"flux-2", "flux2"} {
		writePlugin(t, filepath.Join(dir, name), baseManifest(name, map[string]any{
			"extensions": map[string]any{"listColumns": []any{column("c", "core.v1.pods")}},
		}))
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	info := func(name string) plugin.PluginInfo {
		for _, i := range svc.ListPlugins() {
			if i.Name == name {
				return i
			}
		}
		return plugin.PluginInfo{Status: "missing"}
	}
	testza.AssertEqual(t, string(plugin.StatusActive), info("flux-2").Status)
	testza.AssertEqual(t, string(plugin.StatusErrored), info("flux2").Status)
	testza.AssertEqual(t, `plugin "flux2" cannot be used together with plugin "flux-2": expressions would read the output of both as plugins.flux2; uninstall one of them`, info("flux2").Error)

	// A disabled plugin keeps its key: enabling it must not depend on what
	// was loaded meanwhile.
	testza.AssertNoError(t, svc.DisablePlugin("flux-2"))
	testza.AssertNotNil(t, svc.ReloadPlugin("flux2"))
	testza.AssertNoError(t, svc.EnablePlugin("flux-2"))
	testza.AssertEqual(t, string(plugin.StatusActive), info("flux-2").Status)

	testza.AssertNoError(t, svc.UninstallPlugin("flux-2"))
	testza.AssertNoError(t, svc.ReloadPlugin("flux2"))
	testza.AssertEqual(t, string(plugin.StatusActive), info("flux2").Status)
}
