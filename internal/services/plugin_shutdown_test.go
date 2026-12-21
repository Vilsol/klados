package services

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// Quitting with three plugins each in a looping command (allowed 10 s each)
// neither waits for the commands nor closes the plugins one after another,
// and their storage still reaches disk.
func TestShutdownDoesNotWaitOnPlugins(t *testing.T) {
	svc, _ := newTestPluginService(t)
	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(pluginsDir) })
	wasm := filepath.Join(t.TempDir(), "guest.wasm")
	buildGuest(t, "guest", wasm)
	data, err := os.ReadFile(wasm)
	testza.AssertNoError(t, err)
	names := []string{"guest-a", "guest-b", "guest-c"}
	for _, name := range names {
		dir := filepath.Join(pluginsDir, name)
		writePlugin(t, dir, baseManifest(name, map[string]any{
			"permissions": map[string]any{
				"resources": podGet["resources"],
				"storage":   true,
			},
			"extensions": map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}},
		}))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "plugin.wasm"), data, 0o644))
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))

	start := time.Now()
	for _, name := range names {
		rt, ok := svc.runtime(name)
		testza.AssertTrue(t, ok, name)
		testza.AssertNoError(t, rt.Command("", "loop"))
		testza.AssertNoError(t, svc.SetPluginStorageKey(name, "quit", "saved"))
	}
	for _, name := range names {
		realtimetest.Eventually(t, name+" to loop", func() bool {
			looping, _ := svc.GetPluginStorageKey(name, "loop")
			return looping != ""
		})
	}

	// No command ran for its whole allowance.
	testza.AssertNoError(t, svc.Shutdown())
	took := time.Since(start)
	t.Logf("from the first command to the end of the shutdown: %s", took)
	testza.AssertTrue(t, took < plugin.DefaultLimits().CommandTimeout, took)

	for _, name := range names {
		stored, err := os.ReadFile(filepath.Join(pluginsDir, name, "storage.json"))
		testza.AssertNoError(t, err, name)
		testza.AssertContains(t, string(stored), `"saved"`, name)
	}
}
