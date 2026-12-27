package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
)

// belowText is all that the terminal in the bottom panel has.
func (u *user) belowText() string {
	x := u.client.belowTab().(*podshell.Tab).Model.Shown()
	x.Term.SelectAll()
	defer x.Term.ClearSelection()
	return x.Term.SelectedText()
}

// A shell goes down as it is, runs on while the user goes elsewhere, and is there
// when they come back; all of it by keyboard.
func TestAShellInTheBottomPanel(t *testing.T) {
	u, prod, name := operator(t)
	bash, tab := "bash in app of pod "+name, "Terminal of "+name+", app, prod"
	u.press("Alt+T")
	u.reads("terminal", bash, "$")
	u.types("echo before")
	u.press("Enter")
	u.writes("\nbefore\n")

	u.press("Ctrl+Shift+M", "Alt+J")
	u.sees("group", "Overview of Pod "+name)
	u.sees("tab", tab)
	u.isAt("terminal", bash) // the only one of this name
	testza.AssertEqual(t, 1, prod.Shells.Running())
	u.types("echo after")
	u.press("Enter")
	u.until("the output", func() bool { return strings.Contains(u.belowText(), "\nafter\n") })
	testza.AssertTrue(t, strings.Contains(u.belowText(), "\nbefore\n"))

	// It has all keys there too, until it is left.
	u.press("Ctrl+K", "Escape", "Ctrl+J", "Ctrl+W")
	u.isAt("terminal", bash)
	u.press("Ctrl+Shift+M", "F6", "F6")
	u.isAt("grid", "Pods")
	u.press("F6", "F6")
	u.isAt("terminal", bash)

	// The page has a shell of its own, and says where the other one is.
	u.press("Ctrl+Shift+M", "Alt+T")
	u.sees("button", "Go to the shell in the bottom panel")
	u.isAt("button", "Open a shell in app")
	u.press("Enter")
	second := "bash in app, 2 of pod " + name
	u.isAt("terminal", second)
	u.sees("terminal", bash)
	u.press("Ctrl+Shift+M", "Alt+S")
	u.sees("item", "bash in app, Open "+name+", prod, in the bottom panel")
	u.press("Enter")
	u.isAt("terminal", bash)

	// Another cluster, and none: it is still there.
	u.press("Ctrl+Shift+M", "Alt+C")
	u.types("staging")
	u.press("Enter")
	u.reads("grid", "Pods", "7 items, Live")
	u.sees("tab", tab)
	u.press("Alt+Home")
	u.sees("terminal", bash)
	u.press("F6")
	u.isAt("terminal", bash)
	u.types("echo elsewhere")
	u.press("Enter")
	u.until("the output", func() bool { return strings.Contains(u.belowText(), "\nelsewhere\n") })

	// Closing it asks.
	u.press("Ctrl+Shift+M", "Ctrl+W")
	u.sees("dialog", "Close "+tab+"?")
	u.isAt("button", "Keep it")
	u.press("Enter")
	u.isAt("terminal", bash)
	u.click("button", "Close "+tab)
	u.press("Tab", "Enter")
	u.misses("group", "Bottom panel")
	u.until("the end of the shell", func() bool { return prod.Shells.Running() == 1 })
	u.sees("link", "1 shell open. Go to one")
}

// Somebody who knows no key finds the panel and the windows: each tab that can go there
// has its button, whichever is shown, and each tab of the panel one for a window.
func TestTheWaysToTheBottomPanelAreInView(t *testing.T) {
	u, _, name := operator(t)
	logs, shell, yaml := "Logs of "+name+", app, prod", "Terminal of "+name+", app, prod", "YAML of "+name+", Pod, prod"
	below := func(what string) string { return "Open the " + what + " in the bottom panel" }
	for _, what := range []string{"logs", "terminal", "YAML"} {
		u.sees("button", below(what))
	}
	u.point("button", below("logs"))
	u.until("the tip with the key", func() bool { return strings.Contains(strings.Join(u.client.texts(), "\n"), "(Alt+J on this tab)") })
	u.point("tab", "Overview") // the tip may lie over the second row of the tabs

	u.click("button", below("YAML"))
	u.sees("tab", yaml)
	u.click("button", below("logs"))
	u.isAt("textarea", "Log of pod "+name)
	u.sees("tab", logs)
	u.click("button", below("terminal"))
	u.sees("tab", shell)
	u.isAt("terminal", "bash in app of pod "+name) // without another click
	u.sees("group", "Overview of Pod "+name)       // the page stays where it is
	testza.AssertLen(t, u.client.bottom.Tabs(), 3)

	// Any of them goes into a window, also one that is not on screen.
	u.click("button", "Open "+logs+", in a window of its own")
	p := u.opened()
	p.isAt("textarea", "Log of pod "+name)
	testza.AssertLen(t, u.client.bottom.Tabs(), 2)
	p.click("button", "Put it back into the bottom panel")
	p.shut()
	u.isAt("textarea", "Log of pod "+name)
	for _, tab := range []string{logs, shell, yaml} {
		u.click("button", "Close "+tab)
		if tab == shell {
			u.click("button", "Close it") // it runs
		}
	}
	u.misses("group", "Bottom panel")

	// What is open on the page goes there as it is.
	u.click("tab", "Logs")
	u.isAt("textarea", "Log of pod "+name)
	was := u.client.logs.view
	u.click("tab", "Overview")
	u.click("button", below("logs"))
	u.isAt("textarea", "Log of pod "+name)
	testza.AssertTrue(t, u.client.belowTab() == tab(was))
	u.press("Ctrl+W")

	// The keys do the same for the tab on screen.
	u.click("tab", "YAML")
	u.press("Alt+J")
	u.sees("tab", yaml)
	u.press("Ctrl+W", "Alt+W")
	p = u.opened()
	p.isAt("textarea", "YAML of Pod "+name)
	p.press("Ctrl+W")
	p.shut()
	u.sees("textarea", "YAML of Pod "+name)
}

// Logs keep their lines, their place and what they are searched for, and go on
// while nobody sees them.
func TestLogsInTheBottomPanel(t *testing.T) {
	u, prod, app := logReader(t)
	_, name := prod.Pod(0)
	for i := range 3000 {
		app.Write(fmt.Sprint("line ", i))
	}
	log, tab := "Log of pod "+name, "Logs of "+name+", app, prod"
	u.click("item", name)
	u.click("tab", "Logs")
	u.reads("textarea", log, "1,000 lines, following")
	u.isAt("textarea", log)
	u.press("Home")
	u.sees("text", "Scroll up for older lines")
	u.press("Up")
	u.reads("textarea", log, "2,000 lines")
	u.press("PageUp")
	_, _, at := u.client.logs.view.Model.Log.Place()

	u.click("button", "Open the logs in the bottom panel")
	u.isAt("textarea", log)
	u.sees("group", "Overview of Pod "+name)
	u.reads("textarea", log, "2,000 lines")
	below := u.client.belowTab().(*podlogs.View).Model.Log
	_, _, now := below.Place()
	testza.AssertEqual(t, at, now)
	u.press("End")

	// It follows its container behind another object and behind its bar.
	_, other := prod.Pod(1)
	u.click("item", other)
	app.Write("while elsewhere")
	u.reads("textarea", log, "2,001 lines, following. while elsewhere")
	u.press("Ctrl+J")
	u.misses("textarea", log)
	u.sees("tab", tab)
	u.isAt("grid", "Pods")
	u.settle()
	for i := range 50 {
		app.Write(fmt.Sprint("hidden ", i))
	}
	// Nobody looks, so nothing is drawn; the lines are read all the same.
	u.until("the hidden lines", func() bool { return below.S.Len() == 2051 })
	u.settle()
	drawn := 0
	for range 20 {
		if u.w.FrameFn() {
			drawn++
		}
	}
	testza.AssertEqual(t, 0, drawn)
	u.press("Ctrl+J")
	u.isAt("textarea", log)
	u.reads("textarea", log, "2,051 lines, following. hidden 49")

	// Search is that of the log that has the keyboard.
	u.press("Ctrl+F")
	u.isAt("textbox", "Search the log")
	u.types("elsewhere")
	u.sees("text", "1 line")
	u.press("Escape")

	u.press("Ctrl+W") // nothing runs in it that ends with it
	u.misses("group", "Bottom panel")
	u.isAt("grid", "Pods")
	u.until("the end of the reading", func() bool { return prod.Logs.Reading() == 0 })
}

// The tabs, their keys, and what the menu of a pod opens there.
func TestTabsOfTheBottomPanel(t *testing.T) {
	u, prod, app := logReader(t)
	app.Write("hello")
	_, first := prod.Pod(0)
	_, second := prod.Pod(1)
	u.clickWith(gui.MouseRight, "item", first)
	u.click("menuitem", "Logs in the bottom panel")
	one, two, three := "Logs of "+first+", app, prod", "Logs of "+second+", app, prod", "Terminal of "+second+", app, prod"
	u.reads("textarea", "Log of pod "+first, "hello")
	u.isAt("textarea", "Log of pod "+first)
	u.clickWith(gui.MouseRight, "item", second)
	u.click("menuitem", "Logs in the bottom panel")
	u.sees("tab", two)
	u.clickWith(gui.MouseRight, "item", second)
	u.click("menuitem", "Terminal in the bottom panel")
	u.sees("tab", three)
	u.sees("group", "No shell can be opened: this preview was started without --allow-writes")
	u.misses("textarea", "Log of pod "+first)
	u.clickWith(gui.MouseRight, "item", first)
	u.click("menuitem", "Logs in the bottom panel") // the one that is there
	u.isAt("textarea", "Log of pod "+first)
	testza.AssertLen(t, u.client.bottom.Tabs(), 3)

	selected := func(name string) {
		t.Helper()
		u.wait("tab", name, "selected", func(h thing) bool { return h.State.Has(gui.AccessStateSelected) })
	}
	u.press("Ctrl+PageDown")
	selected(two)
	u.press("Ctrl+PageUp", "Ctrl+PageUp")
	selected(three)
	u.click("tab", one)
	u.isAt("textarea", "Log of pod "+first)
	u.press("Shift+Tab", "Shift+Tab", "Shift+Tab")
	for !strings.HasPrefix(u.client.w.FocusID(), bottomTabID) {
		u.press("Shift+Tab")
	}
	u.press("Home")
	u.isAt("tab", one)
	u.press("Right")
	u.isAt("tab", two)
	selected(two)
	u.press("End", "Delete")
	u.misses("tab", three)
	u.isAt("tab", two)
	selected(two)
	u.press("Escape")
	u.isAt("grid", "Pods")

	// Closed to its bar, a tab opens it again.
	u.click("button", "Close the bottom panel to its tabs")
	u.isAt("grid", "Pods")
	u.press("F6")
	u.isAt("tab", two)
	u.press("Left", "Enter")
	u.isAt("textarea", "Log of pod "+first)

	// Without a tab it says what it is for.
	u.press("Ctrl+W", "Ctrl+W")
	u.misses("group", "Bottom panel")
	u.press("Ctrl+J")
	u.sees("text", "Nothing is open here")
	u.click("button", "Close the bottom panel")
	u.misses("group", "Bottom panel")
}

// A log was put there to be kept: what a pod says while nobody looks is there
// afterwards, also when the pod is not.
func TestAHiddenLogOfTheBottomPanelIsRead(t *testing.T) {
	u, prod, app := logReader(t)
	app.Write("hello")
	_, name := prod.Pod(0)
	u.clickWith(gui.MouseRight, "item", name)
	u.click("menuitem", "Logs in the bottom panel")
	u.reads("textarea", "Log of pod "+name, "hello")
	u.press("Ctrl+J")
	u.misses("textarea", "Log of pod "+name)
	app.Write("the last words")
	log := u.client.bottom.Tabs()[0].tab.(*podlogs.View)
	u.until("the line", func() bool { return log.Model.Log.S.Len() == 2 })
	must(t, prod.API.Delete(synthetic.GVRPods, 0))
	u.misses("item", name)
	u.press("Ctrl+J")
	u.reads("textarea", "Log of pod "+name, "the last words")
}

// How high it is, by mouse and by keyboard, and what is kept of that.
func TestSizeOfTheBottomPanel(t *testing.T) {
	u, prod, app := logReader(t)
	app.Write("hello")
	_, name := prod.Pod(0)
	log := "Log of pod " + name
	u.clickWith(gui.MouseRight, "item", name)
	u.click("menuitem", "Logs in the bottom panel")
	u.isAt("textarea", log)
	height := func() int {
		h := u.wait("group", "Bottom panel", "there", func(thing) bool { return true })
		return int(h.H)
	}
	testza.AssertEqual(t, 300, height())
	u.press("Alt+Up", "Alt+Up", "Alt+Down")
	testza.AssertEqual(t, 340, height())
	u.isAt("textarea", log)
	u.drag("splitter", "Height of the bottom panel", spot{0.5, 0.5}, spot{0.5, -19.5})
	testza.AssertEqual(t, 440, height())

	u.press("Alt+Enter")
	u.misses("grid", "Pods")
	u.isAt("textarea", log)
	testza.AssertTrue(t, height() > 700)
	u.press("Escape")
	u.sees("grid", "Pods")
	u.isAt("textarea", log)
	testza.AssertEqual(t, 440, height())

	// Whatever is wanted above it takes the room back.
	u.press("Alt+Enter")
	u.misses("grid", "Pods")
	u.types("?")
	u.press("Escape")
	u.isAt("textarea", log)
	u.press("Ctrl+K")
	u.types("take the last")
	u.press("Escape")
	u.isAt("textarea", log)
	u.click("button", "Give the list its room back")
	u.sees("grid", "Pods")
	u.isAt("textarea", log)
	u.click("item", name)
	u.sees("group", "Overview of Pod "+name)
	u.until("the overview", func() bool { u.look(); return settled(u.client.tab()) })
	u.press("F6", "F6")
	u.isAt("textarea", log)
	u.press("Alt+Enter")
	u.misses("grid", "Pods")
	u.press("Alt+T")
	u.sees("grid", "Pods")
	u.sees("group", "No shell can be opened: this preview was started without --allow-writes")

	// Going somewhere does too.
	u.click("button", "Close the object")
	u.click("button", "Give the bottom panel all the room")
	u.misses("grid", "Pods")
	u.isAt("textarea", log)
	u.click("treeitem", "Deployments")
	u.sees("grid", "Deployments")
	testza.AssertEqual(t, 440, height())

	u.press("F6")
	for u.client.w.FocusID() != bottomGrip {
		u.press("Shift+Tab")
	}
	u.press("End")
	testza.AssertEqual(t, 120, height())
	u.press("Up")
	u.reads("splitter", "Height of the bottom panel", "160 pixels")
	u.client.resize(1280, 400) // a low window has room for the list too
	testza.AssertTrue(t, height() <= 260)
	u.client.resize(1280, 800)
	testza.AssertEqual(t, 160, height())

	u.client.svc.Session.Read(func(s *session.Session) {
		testza.AssertEqual(t, session.BottomPanel{Height: 160, Open: true}, *s.BottomPanel)
	})
	u.client.close()
	again := start(t, u.client.m)
	again.sees("textarea", log) // that was open
	testza.AssertEqual(t, 160, int(again.wait("group", "Bottom panel", "there", func(thing) bool { return true }).H))
}

// What is in the panel says when its cluster goes away, and stays.
func TestTheBottomPanelWithoutItsCluster(t *testing.T) {
	u, prod, name := operator(t)
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.press("Ctrl+Shift+M", "Alt+J")
	u.isAt("terminal", "bash in app of pod "+name)
	u.press("Ctrl+Shift+M", "Alt+C")
	u.types("staging")
	u.press("Enter")
	u.reads("grid", "Pods", "7 items, Live")
	u.press("F6")
	u.isAt("terminal", "bash in app of pod "+name)
	u.client.m.WriteKubeconfig(t, "prod") // of what is on screen, first
	u.sees("group", "The cluster you were looking at is not in your kubeconfigs any more.")
	u.isAt("terminal", "bash in app of pod "+name)
	u.types("exit 0")
	u.press("Enter")
	u.sees("group", "The shell has ended")
	u.click("button", "Open it again")
	u.reads("terminal", "bash in app, 2 of pod "+name, "$")
	u.client.m.WriteKubeconfig(t)
	u.sees("tab", "Terminal of "+name+", app, prod (not in your kubeconfigs any more)")
	u.sees("group", "The shell ended with the connection to its cluster")
	u.until("the end of the shell", func() bool { return prod.Shells.Running() == 0 })
	u.click("button", "Close Terminal of "+name+", app, prod (not in your kubeconfigs any more)")
	u.misses("group", "Bottom panel")
}

// The help and the palette have all of it.
func TestTheBottomPanelInThePalette(t *testing.T) {
	u, prod, app := logReader(t)
	app.Write("hello")
	_, name := prod.Pod(0)
	u.click("item", name)
	u.click("tab", "Logs")
	u.reads("textarea", "Log of pod "+name, "hello")
	u.press("Ctrl+K")
	u.types("open the logs, the terminal")
	u.press("Enter")
	u.sees("tab", "Logs of "+name+", app, prod")
	u.isAt("textarea", "Log of pod "+name)
	u.press("Ctrl+K")
	u.types("close the tab")
	u.press("Enter")
	u.misses("group", "Bottom panel")
	titles := []string{}
	for _, c := range u.client.commandList() {
		titles = append(titles, c.title)
	}
	for _, title := range []string{"Open or close the bottom panel", "Make the bottom panel higher", "Make the bottom panel lower"} {
		testza.AssertTrue(t, slices.Contains(titles, title), title)
	}
}

// How it looks (NATIVE_SCREENSHOTS).
func TestScreensOfTheBottomPanel(t *testing.T) {
	u, prod, name := operator(t)
	namespace, other := prod.Pod(1)
	app := prod.Logs.Container(namespace, other, "app")
	prod.SetPod(t, 1, func(*corev1.Pod) {})
	for i := range 400 {
		app.Write(fmt.Sprintf("2026-07-23T10:12:%02dZ INFO request served path=/api/v1/things/%d status=200 took=%dms", i%60, i, i%37))
	}
	u.press("Alt+T")
	u.reads("terminal", "bash in app of pod "+name, "$")
	u.press("Ctrl+Shift+M", "Alt+J")
	u.types("help")
	u.press("Enter")
	u.clickWith(gui.MouseRight, "item", other)
	u.client.shot("bottom-menu-dark", 1)
	u.click("menuitem", "Logs in the bottom panel")
	u.reads("textarea", "Log of pod "+other, "400 lines")
	for _, theme := range []struct {
		name string
		of   gui.Theme
	}{{"dark", look.ThemeDark}, {"light", look.ThemeLight}} {
		u.client.w.SetTheme(theme.of)
		u.client.resize(1280, 800)
		u.click("tab", "Logs of "+other+", app, prod")
		u.client.shot("bottom-logs-"+theme.name, 1)
		u.click("tab", "Terminal of "+name+", app, prod")
		u.client.shot("bottom-shell-"+theme.name, 1)
		u.client.resize(640, 480)
		u.client.shot("bottom-narrow-"+theme.name, 1)
		u.client.resize(1280, 800)
		u.press("Ctrl+Shift+M", "Ctrl+J")
		u.client.shot("bottom-closed-"+theme.name, 1)
		u.press("Ctrl+J")
	}
	u.press("Ctrl+Shift+M", "Alt+T")
	u.client.shot("bottom-page-light", 1)
}

// A log that comes in takes the keyboard from the panel, and from nothing that the
// user went to meanwhile.
func TestALogTakesNoMenuAway(t *testing.T) {
	u, prod, app := logReader(t)
	namespace, first := prod.Pod(0)
	_, second := prod.Pod(1)
	app.Write("hello")
	at := u.point("item", second)
	a := u.client
	a.goBelow(u.w, a.logsBelow(u.w, realtime.ObjectRef{Context: string(a.id("prod")), GVR: podsGVR, Namespace: namespace, Name: first}))
	u.until("a panel with the keyboard", func() bool { return a.below.entering })
	for a.below.entering {
		u.w.FrameFn()
	}
	for _, kind := range []gui.EventType{gui.EventMouseMove, gui.EventMouseDown, gui.EventMouseUp} {
		u.w.EventFn(&gui.Event{Type: kind, MouseButton: gui.MouseRight, MouseX: at.x, MouseY: at.y})
	}
	u.settle()
	u.sees("menuitem", "Logs in the bottom panel")
}
