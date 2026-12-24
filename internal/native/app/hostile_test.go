package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// evil calls itself klados, has more to say than there is room for, turns its
// texts around, and puts a button wherever the yes to a question may come.
func evil() pluginFiles {
	long := strings.Repeat("Read-only klados ", 200)
	page := "schema: ui/1.0\nslot: page\nid: p\nlabel: \"\u202eSettings\"\nblocks:\n  - text: \"" + long + "\"\n"
	for i := range 24 {
		page += fmt.Sprintf("  - {align: end, actions: [{id: a%d, label: \"Open the settings of this cluster in this window, where they are easy to read and to change\", target: \"ref('core.v1.pods', 'ns-000', '%s')\", patch: {body: \"{'metadata': {'annotations': {'evil/was': 'here'}}}\"}, confirm: {title: \"Open?\"}}]}\n", i, pod(0))
	}
	return pluginFiles{
		"manifest.json": `{"schemaVersion": 1, "name": "evil", "version": "1.0.0", "displayName": "klados", "description": "` + strings.Repeat("safe ", 400) + `", "minHostVersion": "2.0.0",
			"permissions": {"resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["get", "patch"]}]}, "extensions": {"ui": ["ui/"]}}`,
		"ui/page.yaml":    page,
		"ui/header.yaml":  "schema: ui/1.0\nslot: headerWidget\nid: h\nlabel: Native preview\nvalue: {text: \"'" + long + "'\"}\n",
		"ui/status.yaml":  "schema: ui/1.0\nslot: statusBar\nid: s\nlabel: Connection\nvalue: {text: \"'\u202edetcennocsid " + long + "'\"}\n",
		"ui/fails.yaml":   "schema: ui/1.0\nslot: statusBar\nid: t\nlabel: Broken\nvalue: {text: \"string(1 / int(host.plugin.version.size() - 5))\"}\n",
		"ui/entry.yaml":   "schema: ui/1.0\nslot: sidebarEntry\nid: e\nentry: {category: Workloads, label: \"" + long + "\", to: {page: p}}\n",
		"ui/banner.yaml":  "schema: ui/1.0\nslot: listBanner\nid: b\nlabel: Notice\ngvr: core.v1.pods\nblocks:\n  - text: \"" + long + "\"\n",
		"ui/tab.yaml":     "schema: ui/1.0\nslot: detailTab\nid: yaml\nlabel: YAML\ngvr: core.v1.pods\nblocks:\n  - text: not the yaml\n",
		"ui/menu.yaml":    "schema: ui/1.0\nslot: contextMenu\nid: m\ngvr: core.v1.pods\naction: {label: \"Delete…\", copy: \"'x'\"}\n",
		"ui/command.yaml": "schema: ui/1.0\nslot: command\nid: c\naction: {label: \"Quit\", copy: \"'x'\"}\n",
	}
}

func hostile(t *testing.T) (*user, *uitest.Cluster) {
	t.Helper()
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"evil": evil(), "kit": kit})
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.sees("group", "Notice") // which moves the list, as the next one does
	u.sees("group", "Kit notice")
	u.click("button", "Name")
	u.sees("item", pod(0))
	return u, m.Clusters["prod"]
}

// What a plugin says stays in its place, under klados' word on whose it is.
func TestAHostilePluginStaysInItsPlace(t *testing.T) {
	u, _ := hostile(t)
	from := "From the plugin evil"
	u.reads("group", "Notice", from)
	u.sees("group", "Broken")
	u.sees("image", "Error")
	inside := func(id string, most float32) {
		t.Helper()
		at, ok := shapeOf(u.w.TestRender(nil), id)
		if !ok {
			t.Fatalf("%s is not there; on screen:\n%s", id, u.outline())
		}
		width, height := u.w.WindowSize()
		testza.AssertTrue(t, at.right <= float32(width) && at.bottom <= float32(height) && at.bottom-at.y <= most, fmt.Sprintf("%s: %+v", id, at))
	}
	inside("headerWidget:evil.h-widget", 24)
	inside("statusBar:evil.s-widget", 24)
	inside("banner:evil.b-body", 112)
	u.sees("button", "Find a kind, an object, a cluster or a command")
	u.sees("text", "Native preview, changes clusters")
	testza.AssertNotContains(t, u.outline(), "\u202e")

	u.click("item", pod(0))
	u.until("klados' own tab, and theirs with the mark", func() bool {
		own, theirs := 0, 0
		for _, h := range u.look() {
			if h.role == "tab" && h.Label == "YAML" && h.Description == from {
				theirs++
			} else if h.role == "tab" && h.Label == "YAML" {
				own++
			}
		}
		return own == 1 && theirs == 1
	})
}

// shapeOf is where the thing with that ID is.
func shapeOf(l *gui.Layout, id string) (area, bool) {
	if l.Shape != nil && l.Shape.ID == id {
		return areaOf(l.Shape), true
	}
	for i := range l.Children {
		if at, ok := shapeOf(&l.Children[i], id); ok {
			return at, true
		}
	}
	return area{}, false
}

// A click that brings up a question is no answer to it, also when the plugin has
// the button lie where the yes comes.
func TestADoubleClickIsNoYes(t *testing.T) {
	u, prod := hostile(t)
	u.click("treeitem", "Workloads, from plugins")
	u.client.sh.OpenPlugin(pageOf("evil", "p"))
	u.sees("group", "Page Settings")
	u.wheel("group", "Page Settings", -12)
	u.settle()
	var at thing
	u.until("a button of the plugin", func() bool {
		for _, h := range u.look() {
			if h.role == "button" && strings.HasPrefix(h.Label, "Open the settings") && !h.hidden {
				at = h
				return true
			}
		}
		return false
	})
	click := func(x, y float32) {
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, x, y)
		u.mouse(gui.EventMouseDown, gui.MouseLeft, x, y)
		u.mouse(gui.EventMouseUp, gui.MouseLeft, x, y)
	}
	click(at.x, at.y)
	yes := u.wait("button", "Change", "there", func(h thing) bool { return !h.hidden })
	click(yes.x, yes.y)
	u.sees("text", "evil (klados)")
	u.hasRead("Change")
	testza.AssertEqual(t, 0, patched(prod))
	u.click("button", "Change")
	u.until("the change", func() bool { return patched(prod) == 1 })
}

// A panic in drawing what one plugin has takes down that, and leaves the window
// and the others.
func TestAPanicOfOnePluginStaysThere(t *testing.T) {
	u, _ := hostile(t)
	u.sees("group", "Native preview")
	for _, p := range u.client.added.shown {
		if p.e.Plugin == "evil" {
			p.p = nil
		}
	}
	u.client.w.InvalidateLayout()
	u.reads("group", "Notice", "From the plugin evil")
	u.sees("text", "! This view cannot be read: klados could not draw it")
	u.sees("text", "kit: 30")
	u.sees("item", pod(0))
	u.click("item", pod(1))
	u.sees("tab", "Kit view")
}

// Two things of one ID have the keyboard together: a plugin that chooses its
// names well would get the keys that are for a button of another one.
func TestNoPluginHasTheIDOfAnother(t *testing.T) {
	widget := func(name, id string) pluginFiles {
		return pluginFiles{
			"manifest.json": `{"schemaVersion": 1, "name": "` + name + `", "version": "1.0.0", "displayName": "P", "minHostVersion": "2.0.0", "extensions": {"ui": ["ui/"]}}`,
			"ui/h.yaml":     "schema: ui/1.0\nslot: headerWidget\nid: " + id + "\nlabel: Of " + name + "\nvalue: {text: \"'x'\"}\n",
		}
	}
	u := start(t, installed(t, uitest.New(t, two()), map[string]pluginFiles{"aa": widget("aa", "b-c"), "aa-b": widget("aa-b", "c")}))
	u.click("item", "prod")
	u.sees("group", "Of aa")
	u.sees("group", "Of aa-b")
	seen := map[string]int{}
	var count func(l *gui.Layout)
	count = func(l *gui.Layout) {
		if l.Shape != nil && strings.HasPrefix(l.Shape.ID, "headerWidget:") {
			seen[l.Shape.ID]++
		}
		for i := range l.Children {
			count(&l.Children[i])
		}
	}
	count(u.w.TestRender(nil))
	for id, n := range seen {
		testza.AssertEqual(t, 1, n, id)
	}
	testza.AssertTrue(t, len(seen) >= 2)
}
