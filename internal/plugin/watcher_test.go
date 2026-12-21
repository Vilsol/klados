package plugin_test

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
)

func TestPluginWatcher_DetectsFileChange(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "my-plugin")
	testza.AssertNil(t, os.Mkdir(pluginDir, 0o755))

	// Write initial manifest
	testza.AssertNil(t, os.WriteFile(filepath.Join(pluginDir, "manifest.json"), []byte("{}"), 0o644))

	var reloads atomic.Int32
	w, err := plugin.NewPluginWatcher(t.Context(), func(name string) {
		if name == "my-plugin" {
			reloads.Add(1)
		}
	})
	testza.AssertNil(t, err)

	testza.AssertNil(t, w.Watch("my-plugin", pluginDir))
	w.Start()
	t.Cleanup(w.Stop)

	// Modify a file
	testza.AssertNil(t, os.WriteFile(filepath.Join(pluginDir, "manifest.json"), []byte(`{"v":2}`), 0o644))

	waitFor(t, 30*time.Second, "a reload", func() bool { return reloads.Load() >= 1 })
}

func TestPluginWatcher_Debounce(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "my-plugin")
	testza.AssertNil(t, os.Mkdir(pluginDir, 0o755))

	var reloads atomic.Int32
	var last atomic.Pointer[time.Time]
	w, err := plugin.NewPluginWatcher(t.Context(), func(name string) {
		now := time.Now()
		last.Store(&now)
		reloads.Add(1)
	})
	testza.AssertNil(t, err)

	testza.AssertNil(t, w.Watch("my-plugin", pluginDir))
	w.Start()
	t.Cleanup(w.Stop)

	// Write many files rapidly
	start := time.Now()
	for i := range 10 {
		testza.AssertNil(t, os.WriteFile(filepath.Join(pluginDir, "file.js"), []byte{byte(i)}, 0o644))
		time.Sleep(20 * time.Millisecond)
	}

	// Wait for debounce to settle
	waitFor(t, 30*time.Second, "a reload", func() bool { return reloads.Load() >= 1 })
	time.Sleep(400 * time.Millisecond)

	// Each reload follows 200 ms without an event, so there is 1, not 10,
	// unless the writes themselves were that far apart on a slow machine.
	n := reloads.Load()
	took := last.Load().Sub(start)
	testza.AssertTrue(t, time.Duration(n)*200*time.Millisecond <= took, "%d reloads in %s", n, took)
}

func TestPluginWatcher_NewSubdir(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "my-plugin")
	testza.AssertNil(t, os.Mkdir(pluginDir, 0o755))

	var reloads atomic.Int32
	w, err := plugin.NewPluginWatcher(t.Context(), func(_ string) {
		reloads.Add(1)
	})
	testza.AssertNil(t, err)

	testza.AssertNil(t, w.Watch("my-plugin", pluginDir))
	w.Start()
	t.Cleanup(w.Stop)

	// Create a new subdir
	subDir := filepath.Join(pluginDir, "ui")
	testza.AssertNil(t, os.Mkdir(subDir, 0o755))
	// The watcher adds the subdir before it schedules the reload for it.
	waitFor(t, 30*time.Second, "a reload for the subdir", func() bool { return reloads.Load() >= 1 })
	before := reloads.Load()

	// Write a file inside it
	testza.AssertNil(t, os.WriteFile(filepath.Join(subDir, "Component.js"), []byte("export default {}"), 0o644))
	waitFor(t, 30*time.Second, "a reload for the file in it", func() bool { return reloads.Load() > before })
}

func TestPluginWatcher_Unwatch(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "my-plugin")
	testza.AssertNil(t, os.Mkdir(pluginDir, 0o755))
	testza.AssertNil(t, os.WriteFile(filepath.Join(pluginDir, "f.js"), []byte("1"), 0o644))

	var reloads atomic.Int32
	w, err := plugin.NewPluginWatcher(t.Context(), func(_ string) {
		reloads.Add(1)
	})
	testza.AssertNil(t, err)
	testza.AssertNil(t, w.Watch("my-plugin", pluginDir))
	w.Start()
	t.Cleanup(w.Stop)

	// Unwatch before any file change
	w.Unwatch(pluginDir)
	time.Sleep(50 * time.Millisecond)

	testza.AssertNil(t, os.WriteFile(filepath.Join(pluginDir, "f.js"), []byte("2"), 0o644))
	time.Sleep(400 * time.Millisecond)

	testza.AssertEqual(t, int32(0), reloads.Load())
}
