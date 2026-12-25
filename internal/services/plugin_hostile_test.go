package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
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

// Should a name or a directory ever get past the loader, nothing outside is
// removed for it.
func TestUninstall_NeverLeavesThePluginsFolder(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	victim := t.TempDir()
	inside := filepath.Join(svc.pluginsDir, "p")
	testza.AssertNoError(t, os.MkdirAll(inside, 0o700))
	for name, dir := range map[string]string{"p": victim, "../../../victim": inside, "..": inside, "": inside, "q": svc.pluginsDir} {
		svc.pluginDirs[name] = dir
		err := svc.UninstallPlugin(name)
		testza.AssertNotNil(t, err, name)
		testza.AssertContains(t, err.Error(), "nothing was removed", name)
	}
	for _, dir := range []string{victim, inside} {
		_, err := os.Stat(dir)
		testza.AssertNoError(t, err)
	}
}

// Another plugin may be installed under the name.
func TestUninstall_LeavesNothingForTheNextOfTheName(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	src := t.TempDir()
	writePlugin(t, src, baseManifest("vault-ui", map[string]any{"permissions": map[string]any{"storage": true, "resources": []any{
		map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"watch"}},
	}}}))
	archive, err := plugin.Pack(src, true)
	testza.AssertNoError(t, err)
	watch := func() error {
		_, err := svc.OpenObjectStream(t.Context(), "vault-ui", realtime.SourceKey{Context: "c", GVR: "core.v1.secrets"}, func() {})
		return err
	}

	agreeTo(t, svc, archive)
	testza.AssertFalse(t, strings.Contains(watch().Error(), "may not watch"))
	testza.AssertNoError(t, svc.SetPluginStorageKey("vault-ui", "token", "s3cret"))
	testza.AssertNoError(t, svc.UninstallPlugin("vault-ui"))
	testza.AssertContains(t, watch().Error(), "may not watch")
	_, err = svc.GetPluginStorageKey("vault-ui", "token")
	testza.AssertNotNil(t, err)

	agreeTo(t, svc, archive)
	time.Sleep(700 * time.Millisecond)                                                                     // a change was written out half a second after it was made
	stored, _ := os.ReadFile(filepath.Join(xdg.DataHome, "klados", "plugins", "vault-ui", "storage.json")) // {} once it was loaded again
	testza.AssertNotContains(t, string(stored), "s3cret")
}

func TestSettingsSchema_ReadsNoFile(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	file := filepath.Join(t.TempDir(), "schema.json")
	testza.AssertNoError(t, os.WriteFile(file, []byte(`{"type": "string"}`), 0o600))
	src := t.TempDir()
	writePlugin(t, src, baseManifest("reader", map[string]any{
		"permissions": map[string]any{"storage": true},
		"extensions":  map[string]any{"settings": map[string]any{"schema": map[string]any{"$ref": "file://" + file}}},
	}))
	agreeTo(t, svc, src)
	testza.AssertNoError(t, svc.SetPluginSettings("reader", `{"a": 1}`))
}
