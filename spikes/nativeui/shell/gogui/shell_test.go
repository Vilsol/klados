package gogui

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

type fakeBackend struct{ prefs shell.Prefs }

func (f *fakeBackend) Contexts() []shell.ContextInfo {
	return []shell.ContextInfo{{ID: "k0000000001", Name: "prod", DisplayName: "prod"}, {ID: "k0000000002", Name: "dev", DisplayName: "dev"}}
}
func (f *fakeBackend) Connect(string) error { return nil }
func (f *fakeBackend) Namespaces(string) ([]string, error) {
	return []string{"default", "team-a"}, nil
}
func (f *fakeBackend) Kinds(string) (map[string]shell.Kind, map[string]bool, error) {
	return map[string]shell.Kind{"core.v1.pods": {GVR: "core.v1.pods", Kind: "Pod"}}, map[string]bool{"core.v1.pods": true}, nil
}
func (f *fakeBackend) ActiveNamespace(string) string           { return "" }
func (f *fakeBackend) SetActiveNamespace(string, string) error { return nil }
func (f *fakeBackend) Prefs() (shell.Prefs, error)             { return f.prefs, nil }
func (f *fakeBackend) SetPrefs(p shell.Prefs) error            { f.prefs = p; return nil }
func (f *fakeBackend) UI() (shell.UIState, error)              { return shell.UIState{}, nil }
func (f *fakeBackend) SaveUI(shell.UIState) error              { return nil }

// newTestShell runs the shell in go-gui's test window: real key and char
// events through go-gui's dispatch, no display.
func newTestShell(t *testing.T) (*Shell, *gui.Window) {
	t.Helper()
	var sh *Shell
	app, err := shell.New(&fakeBackend{}, func(fn func()) { sh.Post(fn) }, func() { sh.Redraw() })
	testza.AssertNoError(t, err)
	app.RegisterDefaults()
	sh = New(app, nil)
	w := gui.NewTestWindow(t, sh.WindowCfg("test"))
	w.TestRender(nil)
	return sh, w
}

// settle runs frames until cond holds (connections finish on goroutines
// and come back through QueueCommand).
func settle(t *testing.T, w *gui.Window, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
		// A frame drains the commands queued from other goroutines.
		w.TestStep(16 * time.Millisecond)
	}
}

func TestPaletteByKeyboard(t *testing.T) {
	sh, w := newTestShell(t)
	a := sh.App
	// Ctrl+K is a go-gui global command: it fires whatever has focus.
	testza.AssertNoError(t, w.TestKey(IDClusters, gui.KeyK, gui.ModCtrl))
	testza.AssertTrue(t, a.Palette.Open)
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestType(IDPaletteInput, "setti"))
	testza.AssertEqual(t, "setti", a.Palette.Query)
	testza.AssertEqual(t, "Settings", a.Palette.Results[0].Title)
	// Tab stays inside the palette (it moves the selection).
	id, err := w.TestTab(gui.TabForward)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, IDPaletteInput, id)
	testza.AssertNoError(t, w.TestKey(IDPaletteInput, gui.KeyUp, 0))
	testza.AssertNoError(t, w.TestKey(IDPaletteInput, gui.KeyEnter, 0))
	testza.AssertFalse(t, a.Palette.Open)
	testza.AssertEqual(t, shell.RouteSettings, a.Route().Kind)
	// Escape closes an open palette.
	a.OpenPalette()
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestKey(IDPaletteInput, gui.KeyEscape, 0))
	testza.AssertFalse(t, a.Palette.Open)
}

func TestNavigateConnectsAndThemeSwitches(t *testing.T) {
	sh, w := newTestShell(t)
	a := sh.App
	a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: "k0000000001"})
	settle(t, w, func() bool { return a.Conn("k0000000001").State == shell.Connected })
	testza.AssertEqual(t, "Workloads", a.Conn("k0000000001").Sidebar[0].Name)
	// Ctrl+B is not global: from a focused button it toggles the sidebar.
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestKey(IDClusters, gui.KeyB, gui.ModCtrl))
	testza.AssertTrue(t, a.SidebarCollapsed)
	// A live theme switch restyles go-gui's widgets on the next frame.
	testza.AssertEqual(t, gui.Hex(0x0f172a), gui.CurrentTheme().Cfg.ColorBackground)
	a.CycleTheme() // system -> light
	w.TestRender(nil)
	testza.AssertEqual(t, gui.Hex(0xffffff), gui.CurrentTheme().Cfg.ColorBackground)
	a.CycleTheme()
	w.TestRender(nil)
	testza.AssertEqual(t, gui.Hex(0x0f172a), gui.CurrentTheme().Cfg.ColorBackground)
}

func TestTypedConfirmDialog(t *testing.T) {
	sh, w := newTestShell(t)
	a := sh.App
	ran := false
	a.AskConfirm(shell.Confirm{Title: "Delete", Typed: "team-a", Run: func() { ran = true }})
	w.TestRender(nil)
	testza.AssertTrue(t, w.DialogIsVisible())
	testza.AssertNoError(t, w.TestType(IDConfirmInput, "team-b"))
	testza.AssertNoError(t, w.TestKey(IDConfirmInput, gui.KeyEnter, 0))
	testza.AssertFalse(t, ran)
	testza.AssertNoError(t, w.TestKey(IDConfirmInput, gui.KeyBackspace, 0))
	testza.AssertNoError(t, w.TestType(IDConfirmInput, "a"))
	testza.AssertNoError(t, w.TestKey(IDConfirmInput, gui.KeyEnter, 0))
	testza.AssertTrue(t, ran)
	testza.AssertFalse(t, w.DialogIsVisible())
}
