package app

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// What a user does with the columns of a list, and that they find them again.
func TestColumns(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(10)})
	u := start(t, m)
	u.click("item", "prod")
	u.seesTitles("Name", "Namespace", "Ready", "Containers", "Status", "Restarts", "Controlled By", "Age")
	// A row says its cells in the order they are in.
	row := func() thing {
		return u.wait("item", pod(5), "in view", func(h thing) bool { return !h.hidden })
	}
	before := func(a, b string) {
		u.Helper()
		says := row().Description
		testza.AssertTrue(u, strings.Contains(says, a+" ") && strings.Index(says, a+" ") < strings.Index(says, b+" "), says)
	}

	u.check("the title of a column is dragged to another place", func(u *user) {
		u.drag("button", "Status", spot{0.5, 0.5}, spot{-4, 0.5})
		u.seesTitles("Name", "Status", "Namespace", "Ready", "Containers", "Restarts", "Controlled By", "Age")
		u.reads("button", "Status", "not sorted")
		before("Status", "Namespace")
		u.drag("button", "Name", spot{0.5, 0.5}, spot{1.5, 0.5}) // it is pinned
		u.reads("button", "Name", "not sorted, pinned, column 1 of 8")
	})

	u.check("everything with the keyboard", func(u *user) {
		u.click("item", pod(5))
		u.press("Tab")
		u.isAt("button", "Name")
		u.press("Right", "Right", "Ctrl+Right")
		u.isAt("button", "Namespace")
		u.seesTitles("Name", "Status", "Ready", "Namespace", "Containers", "Restarts", "Controlled By", "Age")
		before("Ready", "Namespace")
		u.press("Enter")
		u.reads("button", "Namespace", "sorted upwards")
		u.press("Space")
		u.reads("button", "Namespace", "sorted downwards")
		width := func() float32 {
			return u.wait("button", "Namespace", "in view", func(h thing) bool { return !h.hidden }).W
		}
		wide := width()
		u.press("Shift+Right", "Shift+Right", "Shift+Left")
		testza.AssertEqual(u, wide+10, width())
		u.press("End")
		u.isAt("button", "Age")
		u.sees("button", "Age") // scrolled there
		u.press("Escape")
		u.isAt("grid", "Pods")
		u.press("Tab")
		u.isAt("button", "Age")
	})

	u.check("the menu of a column", func(u *user) {
		u.press("Shift+F10")
		u.sees("menu", "")
		u.click("menuitem", "Pin column")
		u.seesTitles("Name", "Age", "Status", "Ready", "Namespace", "Containers", "Restarts", "Controlled By")
		u.isAt("button", "Age")
		u.clickWith(gui.MouseRight, "button", "Age")
		u.sees("menuitem", "Unpin column")
		u.misses("menuitem", "Hide column")
		u.press("Escape")
		u.misses("menu", "")
		u.clickWith(gui.MouseRight, "button", "Name")
		u.sees("menuitem", "Sort ascending")
		u.misses("menuitem", "Unpin column")
		u.press("Escape")
		u.press("Tab", "Home", "Right", "Right") // the others are scrolled to their end
		u.isAt("button", "Status")
		u.clickWith(gui.MouseRight, "button", "Status")
		u.click("menuitem", "Hide column")
		u.seesTitles("Name", "Age", "Ready", "Namespace", "Containers", "Restarts", "Controlled By")
		testza.AssertNotContains(u, row().Description, "Status ")
	})

	u.check("a column hidden while its title has the keyboard", func(u *user) {
		u.point("grid", "Pods") // a menu goes by the pointer that lies over it
		u.isAt("button", "Ready")
		u.press("Shift+F10", "Up", "Enter") // up from the first is the last
		// They stand as the kind has them again, so the namespace makes room for the others.
		u.seesTitles("Name", "Age", "Containers", "Restarts", "Controlled By", "Namespace")
		u.isAt("button", "Containers")
	})

	u.check("the picker shows and hides", func(u *user) {
		u.click("button", "Choose columns")
		u.isAt("textbox", "Find a column")
		u.types("sta")
		u.press("Down")
		u.sees("item", "Status, hidden")
		u.press("Enter")
		u.sees("item", "Status, shown")
		u.press("Space")
		u.sees("item", "Status, hidden")
		u.press("Space")
		u.press("Backspace", "Backspace", "Backspace")
		u.click("item", "Name, pinned") // stays
		u.click("item", "Containers, shown")
		u.click("button", "Compact rows")
		u.press("Escape")
		u.misses("dialog", "Choose columns")
		u.seesTitles("Name", "Age", "Namespace", "Restarts", "Controlled By", "Status")
		testza.AssertEqual(u, float32(28), row().H)
	})

	u.check("another run of the client has them as they were left", func(u *user) {
		u.client.close()
		u = start(u, m)
		u.seesTitles("Name", "Age", "Namespace", "Restarts", "Controlled By", "Status")
		u.reads("button", "Namespace", "sorted downwards")
		u.press("Alt+O")
		u.click("button", "Reset the columns, their widths and the sort")
		u.press("Escape")
		u.seesTitles("Name", "Status", "Ready", "Containers", "Restarts", "Controlled By", "Age", "Namespace")
		u.reads("button", "Age", "sorted downwards")
	})
}

// The status of an object is what one looks for in the list beside it.
func TestTheListBesideAnObjectShowsTheStatus(t *testing.T) {
	u, _, _ := workload(t, 3)
	u.click("treeitem", "Pods")
	u.reads("grid", "Pods", "3 items, Live")
	table := u.client.sh.List().Table
	columns := func() (out []string) {
		for _, c := range table.Columns() {
			out = append(out, c.ID)
		}
		return out
	}
	u.click("item", pod(0))
	u.until("the status behind the name", func() bool { c := columns(); return c[1] == "Status" && c[len(c)-1] == "Namespace" })
	spans := table.Spans()
	testza.AssertTrue(t, spans[1].X+spans[1].W <= u.client.room-u.client.besideWidth()-table.PinnedWidth(), "it is on the screen")
	u.client.sh.Store.SelectNamespaces("ns-000")
	u.until("no namespace, as there is only one", func() bool { c := columns(); return c[len(c)-1] != "Namespace" })
}
