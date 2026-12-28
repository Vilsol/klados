package app

import (
	"net/http"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The sidebar is as it was left: its width, what is open, the favourites, and
// whether it is there at all.
func TestSidebar_StaysAsItWasLeft(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(30, api) })
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")

	u.check("sized with the mouse and the keyboard", func(u *user) {
		u.reads("splitter", "Width of the sidebar", "240 pixels")
		u.drag("splitter", "Width of the sidebar", spot{0.5, 0.5}, spot{12.5, 0.5})
		u.reads("splitter", "Width of the sidebar", "300 pixels")
		u.client.w.SetFocus(sideGrip)
		u.press("Left", "Left", "Right")
		u.reads("splitter", "Width of the sidebar", "284 pixels")
		u.press("Home")
		u.reads("splitter", "Width of the sidebar", "240 pixels")
		u.press("Right", "Right")
		u.press("F6", "Shift+F6")
	})
	u.check("a favourite, with the key and with the mouse", func(u *user) {
		u.client.w.SetFocus(sideID)
		u.types("kind0012")
		u.press("Ctrl+D", "Escape")
		u.sees("treeitem", "Favourites")
		u.sees("treeitem", "Kind0012")
		u.press("Home", "Down", "Down", "Enter")
		u.reads("grid", "Kind0012", "0 items, Live")
		u.press("Alt+Left")
		u.reads("grid", "Pods", "30 items, Live")
		u.press("Ctrl+D")
		u.point("treeitem", "Kind0012")
		u.click("button", "Kind0012 is no longer a favourite")
		u.misses("treeitem", "Kind0012")
	})
	u.check("groups, and the sidebar itself", func(u *user) {
		u.click("treeitem", "Config")
		u.press("Ctrl+B")
		u.misses("tree", "Kinds")
	})

	u.client.close()
	u = start(t, m)
	u.reads("grid", "Pods", "30 items, Live")
	u.misses("tree", "Kinds")
	u.press("Ctrl+B")
	u.reads("splitter", "Width of the sidebar", "272 pixels")
	u.sees("treeitem", "ConfigMaps")
	u.sees("treeitem", "Favourites")
}

// The keys go through a cluster with 2,000 kinds, all open.
func TestSidebar_WithManyKinds(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(2000, api) })
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.until("the kinds", func() bool { return u.client.sh.Snapshot().KindsKnown })
	side, snap := &u.client.sh.Sidebar, u.client.sh.Snapshot()
	for _, r := range side.Rows(snap) {
		if !r.Leaf() && !r.Open {
			side.Toggle(r.Key)
		}
	}
	for again := true; again; {
		again = false
		for _, r := range side.Rows(snap) {
			if !r.Leaf() && !r.Open {
				side.Toggle(r.Key)
				again = true
			}
		}
	}
	testza.AssertGreater(t, len(side.Rows(snap)), 2000)
	u.w.SetFocus(sideID)
	u.press("End")
	u.sees("treeitem", "Event Stream")
	u.press("Up")
	made := 0
	for _, h := range u.look() {
		if h.role == "treeitem" {
			made++
		}
	}
	testza.AssertLess(t, made, 60, "rows out of sight are not made")
	u.press("Home")
	u.sees("treeitem", "Workloads")
}

// A closed group stands for the kind in it that is open.
func TestAClosedGroupIsMarkedForTheOpenKind(t *testing.T) {
	u, _, _ := workload(t, 1)
	marked := func(name string) bool {
		for _, x := range u.look() {
			if x.called("treeitem", name) {
				return x.State&gui.AccessStateSelected != 0
			}
		}
		return false
	}
	u.until("Deployments is marked", func() bool { return marked("Deployments") && !marked("Workloads") })
	u.click("treeitem", "Workloads")
	u.until("its group is", func() bool { return marked("Workloads") })
}
