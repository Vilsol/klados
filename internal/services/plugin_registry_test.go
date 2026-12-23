package services

import (
	"errors"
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

// A plugin that is being reloaded is listed as what it was, and marked, until
// it is known what the reload came to; that is what the last announcement
// finds. One that is removed is just gone.
func TestListPluginsTellsAReloadFromARemoval(t *testing.T) {
	svc, _ := newTestPluginService(t)
	src := filepath.Join(svc.pluginsDir, "kept")
	writePlugin(t, src, baseManifest("kept", nil))
	agreeOnDisk(t, svc)
	_, err := svc.registerDir(src) // not Startup: its watcher reloads too
	testza.AssertNoError(t, err)

	type seen struct {
		Name, Status string
		Reloading    bool
	}
	list := func() (out []seen) {
		for _, i := range svc.ListPlugins() {
			out = append(out, seen{i.Name, i.Status, i.Reloading})
		}
		return out
	}
	active, errored := string(plugin.StatusActive), string(plugin.StatusErrored)
	var during, announced []seen
	svc.appService.emit = func(topic string, _ any) {
		if topic == "plugins:loaded" || topic == "plugin:error" {
			announced = list()
		}
	}
	reload := func(outcome func() (*plugin.LoadedPlugin, error)) error {
		svc.loadFn = func(string) (*plugin.LoadedPlugin, error) {
			during = list()
			return outcome()
		}
		return svc.ReloadPlugin("kept")
	}
	before := svc.ListPlugins()[0].Load

	testza.AssertNoError(t, reload(func() (*plugin.LoadedPlugin, error) { return svc.loader.LoadPlugin(src) }))
	testza.AssertEqual(t, []seen{{"kept", active, true}}, during)
	testza.AssertEqual(t, []seen{{"kept", active, false}}, announced)
	testza.AssertTrue(t, svc.ListPlugins()[0].Load > before)

	testza.AssertNotNil(t, reload(func() (*plugin.LoadedPlugin, error) { return nil, errors.New("bad files") }))
	testza.AssertEqual(t, []seen{{"kept", active, true}}, during)
	testza.AssertEqual(t, 1, len(announced))
	testza.AssertEqual(t, errored, announced[0].Status)
	testza.AssertFalse(t, announced[0].Reloading)

	// Its files are another plugin's now.
	svc.loadFn = nil
	writePlugin(t, src, baseManifest("renamed", nil))
	testza.AssertNoError(t, svc.consents.Update(func(all map[string]plugin.Consent) { all["renamed"] = all["kept"] }))
	testza.AssertNoError(t, svc.ReloadPlugin(announced[0].Name))
	testza.AssertEqual(t, []seen{{"renamed", active, false}}, announced)

	testza.AssertNoError(t, svc.UninstallPlugin("renamed"))
	testza.AssertEqual(t, 0, len(announced))
}
