package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func (u *user) opensNamespaces(open bool) {
	u.Helper()
	u.wait("combobox", "Namespaces: …", "open or closed", func(h thing) bool { return h.State.Has(gui.AccessStateExpanded) == open })
	if !open {
		u.misses("list", "Namespaces")
	}
}

func onPods(t *testing.T, m *uitest.Machine) *user {
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	return u
}

// The field behaves as the web app's, whose rules are in Combobox.svelte.
func TestNamespaces(t *testing.T) {
	u := onPods(t, uitest.New(t, two()))
	u.until("the namespaces", func() bool { return len(u.client.sh.Snapshot().Namespaces.Names) == 3 })
	u.check("a click adds a namespace, or takes it out, and the list stays", func(u *user) {
		u.click("combobox", "Namespaces: All namespaces")
		u.opensNamespaces(true)
		u.isAt("textbox", "Namespaces")
		u.click("item", "ns-000")
		u.sees("combobox", "Namespaces: ns-000")
		u.click("item", "ns-001")
		u.sees("combobox", "Namespaces: 2 namespaces")
		u.isAt("textbox", "Namespaces")
		u.reads("grid", "Pods", "20 items")
		u.click("item", "ns-000")
		u.sees("combobox", "Namespaces: ns-001")
		u.click("item", "All namespaces")
		u.opensNamespaces(false)
		u.isAt("grid", "Pods")
		u.reads("grid", "Pods", "30 items")
	})
	u.check("one name after the other", func(u *user) {
		u.press("Alt+N")
		u.types("002")
		u.press("Enter")
		u.types("000")
		testza.AssertEqual(u, []string{"All namespaces", "ns-000 used last"}, u.items()[len(u.items())-2:])
		u.press("Enter")
		u.sees("combobox", "Namespaces: 2 namespaces")
		u.press("Escape")
		u.opensNamespaces(false)
		u.isAt("grid", "Pods")
		u.click("button", "Clear: all namespaces")
		u.reads("grid", "Pods", "30 items")
		u.misses("button", "Clear: all namespaces")
	})
	u.check("its text is there to be replaced, or edited", func(u *user) {
		u.press("Alt+N")
		u.types("ns-001")
		u.press("Shift+Enter")
		u.opensNamespaces(false)
		u.isAt("grid", "Pods")
		u.reads("grid", "Pods", "10 items")

		text := func(want string) {
			u.Helper()
			u.wait("textbox", "Namespaces", "with "+want, func(thing) bool { return u.client.names.Text() == want })
		}
		u.press("Alt+N")
		text("ns-001")
		u.press("Ctrl+C")
		testza.AssertEqual(u, "ns-001", u.desk.clipboard)
		u.sees("item", "ns-002 used last")
		u.press("End", "Backspace")
		text("ns-00")
		u.press("Escape")

		// Also what is typed before the next frame.
		u.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyN, Modifiers: gui.ModAlt})
		u.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: '0'})
		text("0")
		u.press("Escape")
		u.sees("combobox", "Namespaces: ns-001")
	})
	u.check("a name that is not there", func(u *user) {
		u.press("Alt+N")
		u.types("nowhere")
		u.sees("text", "No namespace has that in its name")
		u.press("Enter", "Shift+Enter")
		u.opensNamespaces(true)
		u.sees("combobox", "Namespaces: ns-001")
	})
	u.check("Tab goes on, and comes to it without opening it", func(u *user) {
		u.press("Tab")
		u.opensNamespaces(false)
		u.press("Shift+Tab")
		u.isAt("textbox", "Namespaces")
		u.opensNamespaces(false)
		u.types("ns-002")
		u.opensNamespaces(true)
		u.press("Enter", "Escape")
		u.sees("combobox", "Namespaces: 2 namespaces")
		u.isAt("textbox", "Namespaces") // it had the keyboard before
		u.press("Down")
		u.opensNamespaces(true)
		u.press("Escape", "Escape")
		u.isAt("grid", "Pods")
	})
	u.check("a click elsewhere, and on the arrow", func(u *user) {
		u.press("Alt+N")
		u.click("treeitem", "Deployments")
		u.opensNamespaces(false)
		u.reads("grid", "Deployments", "Live")
		u.press("Alt+N")
		h := u.wait("combobox", "Namespaces: …", "in view", func(h thing) bool { return !h.hidden })
		x, y := h.X+h.W-8, h.Y+h.H/2
		u.mouse(gui.EventMouseDown, gui.MouseLeft, x, y)
		u.mouse(gui.EventMouseUp, gui.MouseLeft, x, y)
		u.opensNamespaces(false)
	})
	u.check("from the palette", func(u *user) {
		u.press("Ctrl+K")
		u.types("choose namespaces")
		u.press("Enter")
		u.isAt("textbox", "Namespaces")
		u.opensNamespaces(true)
		u.press("Escape")
		u.isAt("grid", "Deployments")
	})
}

// The list takes the clicks and the wheel over the content.
func TestNamespaces_LieOverTheContent(t *testing.T) {
	many := uitest.Pods(3000)
	many.Namespaces = 200
	u := start(t, uitest.New(t, map[string]synthetic.Config{"prod": many}))
	u.click("item", "prod")
	u.reads("grid", "Pods", "3,000 items, Live")
	u.until("the namespaces", func() bool { return len(u.client.sh.Snapshot().Namespaces.Names) == 200 })
	u.press("Alt+N")
	u.sees("text", "200 namespaces  ·  Shift+Enter: only this one")
	u.wheel("item", "ns-003", 3)
	u.wait("item", "All namespaces", "scrolled away", func(h thing) bool { return h.hidden })
	u.wheel("text", "200 namespaces…", 3)
	testza.AssertEqual(t, 0.0, u.client.sh.List().Table.Top())
	u.click("text", "200 namespaces…")
	u.opensNamespaces(true)
	testza.AssertNil(t, u.client.sh.Object())
	u.press("PageDown", "PageDown")
	u.press("Enter")
	u.sees("combobox", "Namespaces: ns-0…")
}

func TestNamespaces_WhoMayNotListThem(t *testing.T) {
	m := uitest.New(t, two())
	forbid(m.Clusters["prod"], "/api/v1/namespaces")
	u := onPods(t, m)
	u.press("Alt+N")
	u.sees("text", "You may not list the namespaces: type the name of one")
	u.types("ns-001")
	u.sees("item", "Use “ns-001” the namespaces are not known")
	u.press("Enter")
	u.sees("combobox", "Namespaces: ns-001")
	u.press("Escape")
	u.reads("grid", "Pods", "10 items, Live")
}

// Without the cluster there are the names that it had, or any that is typed.
func TestNamespaces_WithoutTheCluster(t *testing.T) {
	m := uitest.New(t, two())
	u := onPods(t, m)
	u.until("the namespaces", func() bool { return len(u.client.sh.Snapshot().Namespaces.Names) == 3 })
	m.Clusters["prod"].Net.Refuse()
	u.sees("button", "Connection: unreachable. What can be done")
	u.press("Alt+N")
	u.sees("text", "These were the namespaces when the cluster last answered")
	u.sees("item", "ns-002")
	u.press("Escape")
	m.Clusters["prod"].Net.Restore()

	u.press("Alt+C")
	m.Clusters["staging"].Net.Refuse()
	u.types("staging")
	u.press("Enter", "Alt+N")
	u.types("ns-001")
	u.press("Shift+Enter")
	u.sees("combobox", "Namespaces: ns-001")
}

// The header fits a narrow window, also with large text.
func TestNamespaces_InANarrowWindow(t *testing.T) {
	u := onPods(t, uitest.New(t, two()))
	for _, size := range []int{13, 20} {
		testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", size))
		u.client.dress(u.w)
		for _, width := range []int{1280, 700, 480} {
			u.client.resize(width, 700)
			u.press("Alt+N")
			u.whole("header:namespaces-field", size)
			u.whole("namespaces:over", size)
			u.press("Escape")
		}
	}
}
