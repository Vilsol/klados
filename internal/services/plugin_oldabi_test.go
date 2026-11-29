package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
)

// The three example plugins as installed before ABI 2 (internal/plugin/
// testdata/installed). Startup must not crash or hang: node-annotator, the
// only one with Wasm, ends up errored with one message and contributes
// nothing; the descriptor-only and UI-only plugins load as before.
func TestStartupWithPluginsBuiltForTheOldABI(t *testing.T) {
	svc, _ := newTestPluginService(t)
	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	testza.AssertNoError(t, os.CopyFS(pluginsDir, os.DirFS(filepath.Join("..", "plugin", "testdata", "installed"))))
	t.Cleanup(func() { _ = os.RemoveAll(pluginsDir) })

	start := time.Now()
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	testza.AssertTrue(t, time.Since(start) < 2*time.Minute, time.Since(start))

	status := map[string]plugin.PluginInfo{}
	for _, info := range svc.ListPlugins() {
		status[info.Name] = info
	}
	testza.AssertEqual(t, 3, len(status))
	na := status["node-annotator"]
	testza.AssertEqual(t, string(plugin.StatusErrored), na.Status)
	testza.AssertEqual(t, "plugin ABI mismatch: built for an older plugin ABI (version 1), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI 2) and reinstall it, or install a release of it built for ABI 2; then reload it here", na.Error)
	testza.AssertEqual(t, string(plugin.StatusActive), status["hello-plugin"].Status)
	testza.AssertEqual(t, string(plugin.StatusActive), status["cert-manager"].Status)

	_, hasRuntime := svc.runtime("node-annotator")
	testza.AssertFalse(t, hasRuntime)
	testza.AssertEqual(t, 0, len(svc.resourceSvc.EnricherRegistry().GetAll("core.v1.nodes")))
	testza.AssertEqual(t, 0, len(svc.GetPluginListColumns("core.v1.nodes")))
	tabs := svc.GetPluginDetailTabs()
	testza.AssertEqual(t, 1, len(tabs))
	testza.AssertEqual(t, "hello-plugin", tabs[0].PluginName)
	for _, d := range svc.GetPluginDescriptors() {
		testza.AssertNotEqual(t, "core.v1.nodes", d.GVR())
	}
	testza.AssertEqual(t, 3, len(svc.GetPluginDescriptors()))
}
