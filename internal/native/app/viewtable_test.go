package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	tabler = `{"schemaVersion":1,"name":"tabler","version":"0.1.0","displayName":"Tabler","minHostVersion":"0.1.0",
	"permissions":{"resources":[{"group":"","version":"v1","resource":"pods","verbs":["get","list","watch","patch"]},{"group":"apps","version":"v1","resource":"deployments","verbs":["get","list","watch"]}]},"extensions":{"ui":["ui/"]}}`
	// A section, so that there is a page around the table, and a tab that hides
	// one.
	tablerTab = `schema: ui/1.0
slot: detailTab
id: pods
label: Neighbours
gvr: core.v1.pods
views:
  near:
    gvr: core.v1.pods
    namespaces: "[metadata.namespace]"
  marked:
    gvr: core.v1.pods
    namespaces: "[metadata.namespace]"
    filter: "metadata.?labels[?'mark'].orValue('') == 'yes'"
blocks:
  - text: "${views.near.count} pods are near"
  - tabs:
      - id: near
        label: Near
        blocks:
          - table:
              view: near
              title: Near
              select: multi
              empty: Nobody is near
              columns:
                - {label: Name, value: {text: metadata.name, copy: true}}
                - {label: Phase, value: {badge: status.phase}}
                - {label: Node, value: {ref: "{'kind': 'Pod', 'gvr': 'core.v1.pods', 'namespace': metadata.namespace, 'name': metadata.name, 'text': 'on ' + spec.?nodeName.orValue('none')}"}}
                - {label: Mark, value: {text: "metadata.?labels[?'mark']", empty: "no mark"}}
                - {label: Uid, value: {text: metadata.uid, mono: true}, hidden: true}
                - {label: Age, value: {time: metadata.creationTimestamp}}
              rowActions:
                - {id: mark, label: Mark, patch: {body: "{'metadata': {'labels': {'mark': 'yes'}}}"}}
              bulkActions:
                - {id: all, label: Mark all, patch: {body: "{'metadata': {'labels': {'mark': 'yes'}}}"}}
      - id: marked
        label: Marked
        blocks:
          - table:
              view: marked
              title: Marked
              empty: {emptyState: {title: Nobody is marked, icon: info, body: "Mark one in the other list."}}
              columns: [{label: Name, value: {text: metadata.name}}]
  - text: The end
`
)

// openTabler is the client with that plugin.
func openTabler(t testing.TB, m *uitest.Machine, tab string, width, height int) *rig {
	t.Helper()
	m.Plugins = true
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "tabler")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(tabler), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(tab), 0o600))
	r := open(t, m, width, height)
	r.tabsOf = func(d *resource.Descriptor) []detail.Tab {
		return slices.Insert(detail.Tabs(d), 1, detail.Tab{ID: "pods", Label: "Neighbours", Plugin: "tabler"})
	}
	return r
}

// near is a user at the page of the first pod, with a plugin's tab that lists the
// pods of its namespace: 40 of 120.
func near(t *testing.T, writes bool, width, height int) (*user, *uitest.Cluster) {
	t.Helper()
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(120)})
	m.AllowWrites = writes
	r := openTabler(t, m, tablerTab, width, height)
	if os.Getenv("NATIVE_SCREENSHOTS") != "" {
		_, err := soft.NewRenderer(r.w, 1) // before anything is measured
		testza.AssertNoError(t, err)
	}
	u := sit(t, r.w)
	u.client = r
	u.click("item", "prod")
	u.click("button", "Name")
	testza.AssertNotContains(t, u.titles(), "", "the cells of the template are no columns of the kind's list")
	u.click("item", pod(0))
	if width > 800 { // else it has
		u.click("button", "Give the object the whole page")
	}
	u.click("tab", "Neighbours")
	u.sees("text", "40 items")
	return u, m.Clusters["prod"]
}

// neighbour is the name of the i-th of them.
func neighbour(i int) string { return pod(3 * i) }

func neighbours(from, to int) (out []string) {
	for i := from; i < to; i++ {
		out = append(out, neighbour(i))
	}
	return out
}

func (u *user) seesItems(names ...string) {
	u.Helper()
	u.until(strings.Join(names, " "), func() bool { return slices.Equal(names, u.items()) })
}

func TestAUserAtATableOverAView(t *testing.T) {
	u, prod := near(t, false, 1000, 800)
	u.sees("text", "40 pods are near")
	u.seesItems(neighbours(0, 12)...)
	u.reads("grid", "Near", "40 items, Live")

	u.check("the Tab key goes in and out", func(u *user) {
		u.click("textbox", "Search Near")
		u.press("Tab")
		u.isAt("button", "Columns")
		u.press("Tab")
		u.isAt("grid", "Near")
		u.press("Tab")
		u.isAt("button", "Name")
		u.press("Right", "Right")
		u.isAt("text", "Node")
		u.reads("text", "Node", "cannot be sorted")
		u.press("Enter", "Escape")
		u.isAt("grid", "Near")
		u.press("F6")
		u.isAt("tree", "Kinds")
		u.press("F6")
	})
	u.check("the keys of the list", func(u *user) {
		u.click("textbox", "Search Near")
		u.press("Enter")
		u.isAt("grid", "Near")
		u.press("End")
		u.seesItems(neighbours(28, 40)...)
		u.press("PageUp", "Home", "Down")
		u.seesItems(neighbours(0, 12)...)
		u.types("/")
		u.isAt("textbox", "Search Near")
	})
	u.check("search", func(u *user) {
		u.types("pod-000001")
		u.sees("text", "3 found")
		u.seesItems(neighbour(4), neighbour(5), neighbour(6))
		u.sees("text", "40 pods are near")
		u.press("Escape")
		u.sees("text", "40 items")
		u.types("nothing")
		u.sees("text", "0 found")
		u.click("button", "Clear filter")
		u.sees("text", "40 items")
		u.isAt("grid", "Near")
	})
	u.check("the order", func(u *user) {
		u.click("button", "Name")
		u.reads("button", "Name", "sorted downwards")
		u.until("the last one", func() bool { return len(u.items()) > 0 && u.items()[0] == neighbour(39) })
		u.click("button", "Name")
		u.seesItems(neighbours(0, 12)...)
	})
	u.check("the columns", func(u *user) {
		testza.AssertNotContains(u, u.titles(), "Uid")
		u.click("button", "Columns")
		u.click("menuitem", "Uid")
		u.press("Escape")
		u.sees("button", "Uid")
	})
	u.check("the rows are live", func(u *user) {
		prod.SetPod(t, 6, func(p *corev1.Pod) { p.Labels["mark"] = "maybe" })
		u.reads("item", neighbour(2), "Mark maybe")
		testza.AssertNoError(t, prod.API.Delete(synthetic.GVRPods, 3))
		u.misses("item", neighbour(1))
		u.sees("text", "39 items")
		u.sees("text", "39 pods are near")
	})
	u.check("select", func(u *user) {
		u.click("item", neighbour(4)) // which opens it
		u.sees("group", "Pod "+neighbour(4))
		u.back()
		u.click("textbox", "Search Near")
		u.press("Enter", "Down", "Space", "Down", "Space")
		u.sees("text", "2 selected")
		u.reads("item", neighbour(2), "in the selection")
		u.reads("button", "Mark all", "Read-only mode is on for prod")
		u.click("button", "Clear")
		u.misses("text", "2 selected")
	})
	testza.AssertLen(t, prod.Writes(), 0)
}

// back goes from the page of a neighbour to the table again.
func (u *user) back() {
	u.Helper()
	u.press("Alt+Left")
	u.sees("group", "Neighbours of Pod "+pod(0))
	u.settle()
}

// changed are the objects that were, in that order.
func changed(c *uitest.Cluster) (out []string) {
	for _, w := range c.Writes() {
		if strings.HasPrefix(w, "PATCH ") {
			out = append(out, w[strings.LastIndexByte(w, '/')+1:])
		}
	}
	return slices.Compact(out)
}

func watches(c *uitest.Cluster) (n int) {
	for _, asked := range c.Asked() {
		if asked == "GET /api/v1/pods" {
			n++
		}
	}
	return n
}

// What runs, runs for the object of the row, wherever that is by then.
func TestTheRowsOfATableDoWhatTheirObjectCan(t *testing.T) {
	u, prod := near(t, true, 1000, 800)
	lists := watches(prod)
	u.click("item", neighbour(3))
	u.sees("group", "Pod "+neighbour(3))
	u.back()

	u.check("from the menu, with the keys", func(u *user) {
		u.click("textbox", "Search Near")
		u.press("Enter", "Home", "Down", "Down", "Shift+F10")
		u.sees("menuitem", "Go to on node-0000000")
		u.sees("menuitem", "Copy Name")
		u.misses("menuitem", "Copy name")                              // the column says it
		testza.AssertNoError(t, prod.API.Delete(synthetic.GVRPods, 3)) // the row moves up
		u.misses("item", neighbour(1))
		u.click("menuitem", "Mark")
		u.until("the change", func() bool { return slices.Equal([]string{neighbour(2)}, changed(prod)) })
		u.sees("group", "Changed "+neighbour(2)+" (pods)")
		u.isAt("grid", "Near")
	})
	u.check("not yet for several", func(u *user) {
		u.press("Ctrl+A")
		u.sees("text", "39 selected")
		u.reads("button", "Mark all", "cannot run an action for several rows")
		u.click("button", "Clear")
	})
	u.check("with the button of the row", func(u *user) {
		row := u.wait("item", neighbour(5), "", func(thing) bool { return true })
		var button thing
		for _, h := range u.look() {
			if h.called("button", "Mark") && h.Y >= row.Y && h.Y < row.Y+row.H {
				button = h
			}
		}
		u.mouse(gui.EventMouseDown, gui.MouseLeft, button.x, button.y)
		u.mouse(gui.EventMouseUp, gui.MouseLeft, button.x, button.y)
		u.until("the change", func() bool { return slices.Equal([]string{neighbour(2), neighbour(5)}, changed(prod)) })
	})
	u.isAt("grid", "Near")
	u.check("a cell that leads somewhere", func(u *user) {
		row := u.wait("item", neighbour(7), "", func(thing) bool { return true })
		node := u.wait("text", "Node", "", func(thing) bool { return true })
		u.mouse(gui.EventMouseDown, gui.MouseLeft, node.x, row.y)
		u.mouse(gui.EventMouseUp, gui.MouseLeft, node.x, row.y)
		u.sees("group", "Pod "+neighbour(7))
		u.back()
	})
	u.check("the other table has those that are marked", func(u *user) {
		mark := func(p *corev1.Pod) { p.Labels["mark"] = "yes" }
		prod.SetPod(t, 6, mark)
		prod.SetPod(t, 15, mark)
		u.reads("item", neighbour(5), "Mark yes")
		u.click("tab", "Marked")
		u.sees("text", "2 items")
		u.seesItems(neighbour(2), neighbour(5))
	})
	testza.AssertEqual(t, lists, watches(prod), "every table and count is one list and watch")
}

func TestAnEmptyTableOverAView(t *testing.T) {
	u, _ := near(t, false, 1000, 800)
	u.click("tab", "Marked")
	u.sees("text", "Nobody is marked")
	u.sees("text", "0 items")
	u.sees("text", "Mark one in the other list.")
}

// TestScreensOfViewTables leaves pictures of them in NATIVE_SCREENSHOTS.
func TestScreensOfViewTables(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, width := range []int{620, 1600} {
			u, prod := near(t, true, width, 860)
			r, name := u.client, fmt.Sprintf("viewtable-%s-%d-", theme, width)
			r.w.SetTheme(th)
			for i, phase := range []corev1.PodPhase{corev1.PodPending, corev1.PodFailed, corev1.PodSucceeded} {
				prod.SetPod(t, 3*i+3, func(p *corev1.Pod) {
					p.Status.Phase, p.Labels["mark"] = phase, "a mark that is much longer than its column"
				})
			}
			u.click("textbox", "Search Near")
			u.press("Enter", "Down", "Down", "Space", "Down", "Space", "Down")
			r.shot(name+"picked", 1)
			u.press("Shift+F10")
			r.shot(name+"menu", 1)
			u.press("Escape")
			u.click("textbox", "Search Near")
			u.types("nothing like this")
			u.sees("text", "0 found")
			r.shot(name+"no-match", 1)
			u.press("Escape")
			u.click("tab", "Marked")
			u.sees("text", "0 items")
			r.shot(name+"empty", 1)
		}
	}
}
