package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/fsnotify/fsnotify"
)

// A reload scheduled before Stop must not run after the plugin service has
// shut down.
func TestPluginWatcher_StopCancelsPendingReload(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), "my-plugin")
	testza.AssertNoError(t, os.Mkdir(pluginDir, 0o755))
	w, err := NewPluginWatcher(t.Context(), func(string) {})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, w.Watch("my-plugin", pluginDir))

	w.handleEvent(fsnotify.Event{Name: filepath.Join(pluginDir, "manifest.json"), Op: fsnotify.Write})
	w.mu.Lock()
	timer := w.debounces["my-plugin"]
	w.mu.Unlock()
	testza.AssertNotNil(t, timer)

	w.Stop()

	testza.AssertFalse(t, timer.Stop(), "Stop left the reload timer armed")
	w.handleEvent(fsnotify.Event{Name: filepath.Join(pluginDir, "manifest.json"), Op: fsnotify.Write})
	w.mu.Lock()
	defer w.mu.Unlock()
	testza.AssertEqual(t, 0, len(w.debounces))
}
