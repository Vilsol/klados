package plugin

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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

// A notification can get lost, and some file systems send none: what came or
// went is found all the same.
func TestPluginWatcher_FindsWhatItIsNotToldOf(t *testing.T) {
	folder, config := t.TempDir(), t.TempDir()
	w, err := NewPluginWatcher(t.Context(), func(string) {})
	testza.AssertNoError(t, err)
	found := make(chan struct{}, 10)
	testza.AssertNoError(t, w.WatchFolder(folder, filepath.Join(config, "plugins.json"), func() { found <- struct{}{} }))
	testza.AssertNoError(t, w.watcher.Remove(folder))
	testza.AssertNoError(t, w.watcher.Remove(config))
	w.Start()
	defer w.Stop()
	time.Sleep(50 * time.Millisecond) // it has looked once
	for _, change := range []func() error{
		func() error { return os.Mkdir(filepath.Join(folder, "p"), 0o700) },
		func() error { return os.WriteFile(filepath.Join(config, "plugins.json"), []byte("{}"), 0o600) },
		func() error { return os.Remove(filepath.Join(folder, "p")) },
	} {
		testza.AssertNoError(t, change())
		select {
		case <-found:
		case <-time.After(time.Minute):
			t.Fatal("not found")
		}
	}
}
