package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
)

// opened is the user at the window that the client has just opened.
func (u *user) opened() *user {
	u.Helper()
	u.settle()
	var cfg gui.WindowCfg
	select {
	case cfg = <-u.client.desktop.PendingOpen():
	default:
		u.Fatal("no window was opened")
	}
	w := gui.NewTestWindow(u.TB, cfg)
	w.SetTextMeasurer(looktest.Metrics{})
	if os.Getenv("NATIVE_SCREENSHOTS") != "" {
		_, err := soft.NewRenderer(w, 1) // see open
		must(u, err)
		u.Cleanup(func() { soft.Release(w) })
	}
	u.client.desktop.Register(uint32(len(u.client.desktop.Windows())+1), w)
	other := sit(u.TB, w)
	other.client, other.main = u.client, u.w
	return other
}

// shot is rig.shot at another window of the client.
func (u *user) shot(name string) {
	u.Helper()
	if out := os.Getenv("NATIVE_SCREENSHOTS"); out != "" {
		u.settle()
		must(u, soft.RenderToPNG(u.w, 1, filepath.Join(out, name+".png")))
	}
}

// shut is what the desktop does with a window that is to close.
func (u *user) shut() {
	u.Helper()
	u.until("the window to close", u.w.CloseRequested)
	u.client.desktop.Unregister(u.w.PlatformID())
	u.w.WindowCleanup()
}

func TestLogsInAWindow(t *testing.T) {
	u, _, of := workload(t, 2)
	for range 100 {
		of(0, "app").Write("a line")
	}
	u.press("Alt+L")
	u.isAt("textarea", webLogs)
	u.reads("textarea", webLogs, "100 lines, following")
	u.press("PageUp", "Alt+W")
	at := u.client.popped[0].t.tab
	u.misses("textarea", webLogs)
	u.misses("group", "Bottom panel")

	p := u.opened()
	testza.AssertEqual(t, "Logs of "+web+", prod. "+Title(false), p.w.Config.Title)
	p.isAt("textarea", webLogs)
	p.sees("text", "Native preview, read-only")
	p.reads("textarea", webLogs, "100 lines")
	testza.AssertFalse(t, strings.Contains(p.wait("textarea", webLogs, "", func(thing) bool { return true }).Description, "following"), "it is where the user was")
	of(1, "app").Write("news")
	p.reads("textarea", webLogs, "101 lines, 1 new below")
	p.press("End")
	p.reads("textarea", webLogs, "following. B 0000001 app     | news")
	p.press("Ctrl+F")
	p.isAt("textbox", "Search the log")
	p.types("news")
	p.sees("text", "1 line")
	p.press("Escape")
	p.isAt("textarea", webLogs)

	// It has the colours of the main window, also when those change.
	u.w.SetTheme(look.ThemeLight)
	u.w.InvalidateLayout()
	p.until("the light theme", func() bool { return p.w.Theme().Name == look.ThemeLight.Name })

	// A second one beside it; then the first goes back as it is.
	u.click("grid", "Deployments")
	u.press("Alt+L", "Alt+W")
	q := u.opened()
	q.reads("textarea", webLogs, "101 lines")
	testza.AssertLen(t, u.client.popped, 2)
	p.press("Alt+J")
	p.shut()
	u.isAt("textarea", webLogs)
	u.sees("tab", "Logs of "+web+", 2 pods, prod")
	testza.AssertTrue(t, u.client.belowTab() == at)

	// Closing a window by its button puts its tab back, too.
	gui.DispatchCloseRequest(q.w)
	q.shut()
	testza.AssertLen(t, u.client.bottom.Tabs(), 2)
	testza.AssertLen(t, u.client.popped, 0)
}

func TestAShellInAWindow(t *testing.T) {
	u, prod, name := operator(t)
	bash := "bash in app of pod " + name
	u.press("Alt+T")
	u.isAt("button", "Open bash in app")
	u.press("Enter")
	u.reads("terminal", bash, "$")
	u.types("echo before")
	u.press("Enter")
	u.writes("\nbefore\n")
	u.press("Ctrl+Shift+M", "Alt+W")
	p := u.opened()
	p.isAt("terminal", bash)
	testza.AssertEqual(t, 1, prod.Shells.Running())
	p.types("echo there")
	p.press("Enter")
	p.reads("terminal", bash, "$")
	shell := func() string {
		x := u.client.term.shells.Model.All()[0].Term
		x.SelectAll()
		defer x.ClearSelection()
		return x.SelectedText()
	}
	p.until("the output", func() bool { return strings.Contains(shell(), "\nthere\n") && strings.Contains(shell(), "\nbefore\n") })

	// All keys are the shell's, until it is left; closing asks.
	p.press("Ctrl+W", "Alt+J")
	testza.AssertFalse(t, p.w.CloseRequested())
	p.press("Ctrl+Shift+M", "Ctrl+W")
	p.sees("dialog", "Close Terminal of "+name+", app, prod?")
	p.press("Escape")
	p.isAt("terminal", bash)

	// The main window says what would end with it.
	gui.DispatchCloseRequest(u.w)
	u.sees("dialog", "Quit klados?")
	u.press("Escape")
	testza.AssertFalse(t, u.w.CloseRequested())
	u.misses("dialog", "Quit klados?")

	// Alt+S finds it, and brings it back.
	u.click("grid", "Pods")
	u.press("Alt+S")
	u.sees("item", "bash in app, Open "+name+", prod, in a window of its own")
	u.press("Enter")
	p.shut()
	u.isAt("terminal", bash)
	testza.AssertEqual(t, 1, prod.Shells.Running())
	u.types("echo back")
	u.press("Enter")
	u.until("the output", func() bool { return strings.Contains(shell(), "\nback\n") })

	// Out again, and closed for good.
	u.press("Ctrl+Shift+M", "Alt+W")
	p = u.opened()
	p.isAt("terminal", bash)
	p.press("Ctrl+Shift+M", "Ctrl+W")
	p.click("button", "Close it")
	p.shut()
	p.until("the end of the shell", func() bool { return prod.Shells.Running() == 0 })
	gui.DispatchCloseRequest(u.w)
	testza.AssertTrue(t, u.w.CloseRequested(), "nothing runs any more")
}

// A window that does not open leaves its tab where it was.
func TestAWindowThatDoesNotOpen(t *testing.T) {
	u, _, of := workload(t, 1)
	of(0, "app").Write("a line")
	u.press("Alt+L", "Alt+W")
	u.client.popped[0].leave()
	u.isAt("textarea", webLogs)
	w := gui.NewTestWindow(t, <-u.client.desktop.PendingOpen())
	testza.AssertTrue(t, w.CloseRequested(), "it comes too late")
}

// An empty panel over the whole room has nothing to put into a window, whatever is
// behind it.
func TestNoWindowForAnEmptyPanel(t *testing.T) {
	u, _, _ := workload(t, 1)
	u.press("Alt+L")
	u.sees("button", "Pods and containers: 1 pod")
	u.press("Ctrl+J", "Alt+Enter")
	testza.AssertTrue(t, u.client.bottom.Whole)
	u.press("Alt+W")
	testza.AssertLen(t, u.client.popped, 0)
}
