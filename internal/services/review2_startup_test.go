package services

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
)

// Second review: start-up. Every test fails where a promise is broken.

type review2Events struct {
	mu     sync.Mutex
	counts []int
	start  time.Time
	at     []time.Duration
}

func review2Capture(svc *PluginService) *review2Events {
	ev := &review2Events{start: time.Now()}
	svc.appService.emit = func(name string, data any) {
		if name == "plugins:loaded" {
			ev.mu.Lock()
			ev.counts = append(ev.counts, data.(int))
			ev.at = append(ev.at, time.Since(ev.start).Round(100*time.Millisecond))
			ev.mu.Unlock()
		}
	}
	return ev
}

func (e *review2Events) last() (int, []int, []time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.counts) == 0 {
		return 0, nil, nil
	}
	return e.counts[len(e.counts)-1], e.counts, e.at
}

func review2Wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never: " + what)
}

// A plugin whose guest hangs while it initialises, before one that is fine:
// klados starts after five seconds, and the pages are told of the second one
// when it is there.
func TestReview2PluginsAdoptedAfterTheStartAreAnnounced(t *testing.T) {
	review2Only(t)
	svc, _ := newTestPluginService(t)
	dir := installed(t, "b-ok", "c-ok")
	writePlugin(t, filepath.Join(dir, "a-hangs"), baseManifest("a-hangs", map[string]any{
		"permissions": podGet,
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}},
	}))
	buildGuest(t, "loopinit", filepath.Join(dir, "a-hangs", "plugin.wasm"))
	// The constants of the product.
	svc.startupWait, svc.loadWait = startupWait, loadWait
	ev := review2Capture(svc)
	if err := svc.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown() })
	t.Logf("Startup returned after %v with %d plugins listed", time.Since(ev.start).Round(100*time.Millisecond), len(svc.ListPlugins()))
	review2Wait(t, "all three listed", func() bool { return len(svc.ListPlugins()) == 3 })
	time.Sleep(500 * time.Millisecond)
	n, counts, at := ev.last()
	t.Logf("plugins:loaded %v at %v; list columns now %d", counts, at, len(svc.GetPluginListColumns("core.v1.pods")))
	if n != 3 {
		t.Errorf("the pages were last told of %d plugins; there are 3", n)
	}
}

// A plugin uninstalled while it still loads does not come back.
func TestReview2UninstalledWhileLoading(t *testing.T) {
	review2Only(t)
	svc, _ := newTestPluginService(t)
	installed(t, "slow")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	if err := svc.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown() })
	if err := svc.UninstallPlugin("slow"); err != nil {
		t.Fatal(err)
	}
	if n := len(svc.ListPlugins()); n != 0 {
		t.Fatalf("%d plugins after the uninstall", n)
	}
	close(release)
	time.Sleep(time.Second)
	_, err := os.Stat(filepath.Join(xdg.DataHome, "klados", "plugins", "slow"))
	status, msg := statusOf(svc, "slow")
	if len(svc.ListPlugins()) != 0 {
		t.Errorf("the uninstalled plugin is back: status %q %q, %d list columns; its directory exists: %v", status, msg, len(svc.GetPluginListColumns("core.v1.pods")), err == nil)
	}
}

// Reloading a plugin that still loads, and quitting then.
func TestReview2ReloadOfALoadingPluginThenShutdown(t *testing.T) {
	review2Only(t)
	svc, _ := newTestPluginService(t)
	installed(t, "slow", "z-ok")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	if err := svc.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	reloaded := make(chan error, 1)
	go func() { reloaded <- svc.ReloadPlugin("slow") }()
	time.Sleep(200 * time.Millisecond)
	done, start := make(chan struct{}), time.Now()
	go func() { _ = svc.Shutdown(); close(done) }()
	select {
	case <-done:
		t.Logf("Shutdown took %v", time.Since(start))
	case <-time.After(10 * time.Second):
		t.Error("Shutdown still waits after 10 s for the reload of a plugin whose load does not end")
	}
	close(release)
	<-reloaded
	<-done
}

// A plugin that was loading and is reloaded is there once, active.
func TestReview2ReloadWhileLoading(t *testing.T) {
	review2Only(t)
	svc, _ := newTestPluginService(t)
	installed(t, "slow", "z-ok")
	release := make(chan struct{})
	slowPlugin(t, svc, "slow", release)
	var second atomic.Bool
	inner := svc.loadFn
	svc.loadFn = func(dir string) (*plugin.LoadedPlugin, error) {
		if second.Load() {
			return svc.loader.LoadPlugin(dir)
		}
		return inner(dir)
	}
	if err := svc.Startup(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown() })
	second.Store(true)
	if err := svc.ReloadPlugin("slow"); err != nil {
		t.Error(err)
	}
	close(release)
	time.Sleep(300 * time.Millisecond)
	status, msg := statusOf(svc, "slow")
	if len(svc.ListPlugins()) != 2 || status != string(plugin.StatusActive) {
		t.Errorf("%d plugins, slow is %s %s", len(svc.ListPlugins()), status, msg)
	}
}

// review2Only: the tests of the second review run with KLADOS_REVIEW=1. One
// that fails shows a defect; some only log.
func review2Only(t testing.TB) {
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("KLADOS_REVIEW is not set")
	}
}
