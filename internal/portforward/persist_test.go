package portforward

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
)

// failConfigWrites makes every config save fail by putting a directory where
// the config file goes.
func failConfigWrites(t *testing.T) {
	p := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	_ = os.Remove(p)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(p) })
}

func TestFailedConfigWriteChangesNothing(t *testing.T) {
	edited := config.SavedPortForward{ID: "f", Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 19999, RemotePort: 80, Enabled: true}
	added := config.SavedPortForward{ID: "g", Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 19998, RemotePort: 80, Enabled: true}

	cases := []struct {
		name    string
		enabled bool
		op      func(m *Manager) error
	}{
		{"add", true, func(m *Manager) error { return m.SaveForward("ctx1", added) }},
		{"edit", true, func(m *Manager) error { return m.SaveForward("ctx1", edited) }},
		{"disable", true, func(m *Manager) error { return m.Disable("ctx1", "f") }},
		{"remove", true, func(m *Manager) error { return m.RemoveSavedForward("ctx1", "f") }},
		{"enable", false, func(m *Manager) error { _, err := m.Enable("ctx1", "f"); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, makePod("p", "Running", true, time.Now()))
			h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})
			if !tc.enabled {
				testza.AssertNoError(t, h.m.Disable("ctx1", "f"))
			}
			h.m.ConnectContext("ctx1")
			if tc.enabled {
				h.waitStatus("f", StatusActive)
			}
			before := h.m.ListSavedForwards("ctx1")

			failConfigWrites(t)
			testza.AssertNotNil(t, tc.op(h.m))

			testza.AssertEqual(t, before, h.m.ListSavedForwards("ctx1"))
			testza.AssertEqual(t, tc.enabled, h.m.running("f"))
			testza.AssertFalse(t, h.m.running("g"))
		})
	}
}
