package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// podOf is what the suite's pod has besides its name and place.
func podOf(t testing.TB) map[string]any {
	data, err := os.ReadFile("../../../testdata/ui-conformance/fixtures/klados/pod.json")
	testza.AssertNoError(t, err)
	var pod map[string]any
	testza.AssertNoError(t, json.Unmarshal(data, &pod))
	meta := pod["metadata"].(map[string]any)
	return map[string]any{"metadata": map[string]any{"labels": meta["labels"], "annotations": meta["annotations"]}, "spec": pod["spec"], "status": pod["status"]}
}

// The page of an object comes with all that is known of it: no frame shows it
// without its fields and containers.
func TestTheOverviewComesWhole(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	next := r.nth(synthetic.GVRPods, 1)
	r.sh.OpenObject(next)
	for r.page.o.ID != next || r.held.page != nil || !settled(r.tab()) {
		if r.page.o.ID == next && r.held.page == nil {
			testza.AssertTrue(t, r.shows("ns-001") && r.shows("payments"), "a page without its content")
		}
		r.settle()
	}
	testza.AssertTrue(t, r.shows("ns-001") && r.shows("payments"))
}

// edits presses a button after a cell, that of its row.
func edits(u *user, key, does string) {
	u.Helper()
	u.until(does+" "+key, func() bool {
		row := false
		for _, h := range u.look() {
			row = row || h.role == "gridcell" && h.Label == key
			if row && h.role == "button" && h.Label == does {
				u.mouse(gui.EventMouseMove, gui.MouseLeft, h.x, h.y)
				u.mouse(gui.EventMouseDown, gui.MouseLeft, h.x, h.y)
				u.mouse(gui.EventMouseUp, gui.MouseLeft, h.x, h.y)
				return true
			}
		}
		return false
	})
}

func TestAUserAtAnOverview(t *testing.T) {
	m := uitest.New(t, all())
	m.AllowWrites = true
	r := open(t, m, 1280, 2800)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.patch(synthetic.GVRPods, podOf(t))
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 0))
	r.until("the overview", func() bool {
		return r.page != nil && r.held.page == nil && r.page.on == detail.Overview && settled(r.tab()) && r.shows("OOMKilled")
	})
	u := sit(t, r.w)
	u.client = r

	u.check("where the variables of a container come from", func(u *user) {
		u.click("tab", "Environment 8")
		u.until("the variables", func() bool { return strings.Contains(u.outline(), "key password") })
		testza.AssertContains(u, u.outline(), "every key")
	})
	// One Enter saves: the next may come when the dialog is gone, and opens it again.
	// So soon after another save it would be a click too many.
	var saved time.Time
	enter := func(u *user) {
		u.Helper()
		u.until("the time of a double click to pass", func() bool { return time.Since(saved) > 600*time.Millisecond })
		u.press("Enter")
	}
	save := func(u *user, dialog string) {
		u.Helper()
		enter(u)
		u.misses("dialog", dialog)
		saved = time.Now()
	}
	u.check("a label is added and changed", func(u *user) {
		u.click("button", "Add label")
		u.sees("dialog", "Add a label")
		u.types("example.com/team")
		u.press("Tab")
		u.types("shop")
		save(u, "Add a label")
		edits(u, "example.com/team", "Edit")
		u.sees("dialog", "Edit the label example.com/team")
		u.press("Ctrl+A")
		u.types("billing")
		save(u, "Edit the label example.com/team")
		u.until("the new value", func() bool { return strings.Contains(u.outline(), "billing") })
	})
	u.check("a dialog from before does not put the old value back", func(u *user) {
		label := func(value string) {
			r.patch(synthetic.GVRPods, map[string]any{"metadata": map[string]any{"labels": map[string]any{"example.com/team": value}}})
			u.wait("gridcell", value, "in the table", func(thing) bool { return true })
		}
		label("shop")
		edits(u, "example.com/team", "Edit")
		u.sees("dialog", "Edit the label example.com/team")
		label("billing") // the dialog still has the value from before
		enter(u)
		u.until("the reason", func() bool { return strings.Contains(u.outline(), "The label changed since this was opened") })
		testza.AssertContains(u, u.outline(), `gridcell "billing"`)
		u.press("Ctrl+A")
		u.types("sales")
		save(u, "Edit the label example.com/team")
		u.sees("gridcell", "sales")
	})
	u.check("a label is removed", func(u *user) {
		edits(u, "example.com/team", "Remove")
		u.sees("dialog", "Remove the label example.com/team?")
		u.agrees("Remove")
		u.misses("gridcell", "example.com/team")
		testza.AssertContains(u, u.outline(), "pod-template-hash")
	})
	u.check("what is wrong stands above the tabs, for as long as it is", func(u *user) {
		fine := podOf(t)["status"]
		bad := map[string]any{"containerStatuses": []any{map[string]any{"name": "app", "ready": false, "restartCount": 3, "containerID": "c://1", "state": map[string]any{"waiting": map[string]any{"reason": "ImagePullBackOff", "message": "Back-off pulling image"}}}}}
		r.patch(synthetic.GVRPods, map[string]any{"status": bad})
		u.sees("group", "What is wrong with Pod "+pod(0))
		testza.AssertContains(u, u.outline(), "The node cannot get the image")
		r.patch(synthetic.GVRPods, map[string]any{"status": fine})
		u.misses("group", "What is wrong with Pod "+pod(0))
	})
	u.check("the logs of a container", func(u *user) {
		edits(u, "every key", "Logs") // the first button after the variables of the first container
		u.until("its logs", func() bool { return r.page.on == detail.Logs })
	})
}

// The overview of a cluster is a place: its numbers lead to the lists behind
// them, with the filter set, and back.
func TestAUserAtTheOverviewOfACluster(t *testing.T) {
	r := open(t, uitest.New(t, all()), 1280, 1600)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.patch(synthetic.GVRPods, map[string]any{"status": map[string]any{"phase": "Failed", "reason": "Evicted"}})
	u := sit(t, r.w)
	u.client = r
	u.check("what needs attention", func(u *user) {
		u.click("treeitem", "Overview")
		u.sees("group", "Overview of cluster prod")
		u.until("the pod", func() bool { return strings.Contains(u.outline(), "Pods with a problem") })
	})
	u.check("the number leads to the list", func(u *user) {
		u.press("Tab")
		u.click("link", "Pods with a problem")
		r.rows(1)
		testza.AssertEqual(u, "column:status=Evicted", r.sh.List().Table.Filter())
	})
	u.check("and back", func(u *user) {
		u.press("Alt+Left")
		u.sees("group", "Overview of cluster prod")
	})
	u.check("the outage is said", func(u *user) {
		prod := r.m.Clusters["prod"]
		prod.Net.Refuse()
		u.until("the page", func() bool { return strings.Contains(u.outline(), "Retry now") })
		prod.Net.Restore()
		u.sees("group", "Overview of cluster prod")
	})
}

// How the two overviews look (NATIVE_SCREENSHOTS).
func TestScreensOfOverviews(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		clusters := all()
		clusters["prod"].Count[synthetic.GVRNodes] = 3
		r := open(t, uitest.New(t, clusters), 1600, 1700)
		r.w.SetTheme(th)
		_, err := soft.NewRenderer(r.w, 1)
		testza.AssertNoError(t, err)
		r.sh.OpenCluster(r.id("prod"))
		r.rows(30)
		r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
		r.patch(synthetic.GVRPods, podOf(t))
		for _, gvr := range []string{synthetic.GVRPods, synthetic.GVRDeployments, synthetic.GVRNodes, gvrWidgets} {
			r.sh.OpenKind(gvr)
			r.until("the rows", func() bool { return r.list != nil && r.sh.List().GVR == gvr && r.list.T.Total() > 0 })
			r.sh.OpenObject(r.nth(gvr, 0))
			r.until(gvr, func() bool {
				return r.page != nil && r.held.page == nil && r.page.on == detail.Overview && settled(r.tab())
			})
			if gvr == synthetic.GVRPods {
				r.see("OOMKilled")
			}
			name := gvr[strings.LastIndexByte(gvr, '.')+1:] + "-" + theme
			r.shot(name+"-beside", 1)
			r.sh.SetFull(true)
			r.shot(name+"-full", 1)
			r.sh.SetFull(false)
		}
		r.sh.OpenPlugin(shell.ClusterOverview)
		r.until("all its lists", func() bool {
			return len(r.added.page.list) > 0 && r.added.page.list[0].model() != nil && !strings.Contains(string(r.added.page.list[0].state.Model), `"pending"`)
		})
		r.settle()
		r.shot("cluster-"+theme, 1)
	}
}
