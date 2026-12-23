package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

// A manifest that is refused names the entry in the plugin list. Its name is
// joined to a path that Uninstall removes with all that is in it.
func TestUninstall_RefusedPluginRemovesNothingElse(t *testing.T) {
	svc, _ := newTestPluginService(t)
	victim := filepath.Join(xdg.DataHome, "victim")
	testza.AssertNoError(t, os.MkdirAll(victim, 0o700))
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "evil")
	writePlugin(t, dir, baseManifest("../../victim", nil))

	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	plugins := svc.ListPlugins()
	testza.AssertEqual(t, 1, len(plugins))
	testza.AssertNoError(t, svc.UninstallPlugin(plugins[0].Name))

	_, err := os.Stat(victim)
	testza.AssertNoError(t, err)
	_, err = os.Stat(dir)
	testza.AssertTrue(t, os.IsNotExist(err))
	testza.AssertEqual(t, "evil", plugins[0].Name)
}
