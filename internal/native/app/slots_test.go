package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// kit is a plugin with a template in each slot.
var kit = pluginFiles{
	"manifest.json": `{"schemaVersion": 1, "name": "kit", "version": "1.0.0", "displayName": "Kit", "minHostVersion": "2.0.0",
		"permissions": {"storage": true, "resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["get", "list", "watch", "patch"]}]},
		"extensions": {"ui": ["ui/"], "sidebar": [{"category": "Workloads", "label": "All the pods", "gvr": "core.v1.pods"}]}}`,
	"ui/a-tab.yaml":   "schema: ui/1.0\nslot: detailTab\nid: first\nlabel: Kit view\ngvr: core.v1.pods\nblocks:\n  - text: \"the kit sees ${metadata.name}\"\n",
	"ui/b-tab.yaml":   "schema: ui/1.0\nslot: detailTab\nid: marked\nlabel: Kit marks\ngvr: core.v1.pods\norder: 900\nwhen: \"metadata.?labels[?'mark'].hasValue()\"\nblocks:\n  - text: marked\n",
	"ui/field.yaml":   "schema: ui/1.0\nslot: overviewField\nid: tier\nlabel: Kit tier\ngvr: core.v1.pods\nvalue: {badge: \"'tier ' + metadata.?labels[?'mark'].orValue('none')\", tone: \"'info'\"}\n",
	"ui/column.yaml":  "schema: ui/1.0\nslot: listColumn\nid: mark\nlabel: Kit mark\ngvr: core.v1.pods\nwidth: s\nvalue: {badge: \"metadata.?labels[?'mark'].orValue(null)\", empty: none, onClick: {label: About it, navigate: {to: tab, tab: first}}}\n",
	"ui/menu.yaml":    "schema: ui/1.0\nslot: contextMenu\nid: mark\ngvr: core.v1.pods\naction:\n  label: Mark it\n  patch: {body: \"{'metadata': {'labels': {'mark': 'menu'}}}\"}\n  onSuccess: {toast: \"Marked ${metadata.name}\"}\n",
	"ui/act.yaml":     "schema: ui/1.0\nslot: objectAction\nid: unmark\ngvr: core.v1.pods\naction:\n  label: Restart\n  confirm: {title: \"Really?\"}\n  patch: {body: \"{'metadata': {'labels': {'mark': 'act'}}}\"}\n",
	"ui/command.yaml": "schema: ui/1.0\nslot: command\nid: go\nkeywords: [voyage]\naction: {label: Open the kit, navigate: {to: page, page: all, params: {zone: \"'eu'\"}}}\n",
	"ui/pick.yaml":    "schema: ui/1.0\nslot: command\nid: pick\ngvr: core.v1.pods\ntarget: picker\naction:\n  label: Mark a pod\n  patch: {body: \"{'metadata': {'labels': {'mark': 'picked'}}}\"}\n",
	"ui/entry.yaml":   "schema: ui/1.0\nslot: sidebarEntry\nid: all\nviews:\n  pods: {gvr: core.v1.pods}\nentry: {category: Workloads, label: Kit page, to: {page: all}, badge: {badge: \"string(views.pods.count) + ' pods'\"}}\n",
	"ui/page.yaml":    "schema: ui/1.0\nslot: page\nid: all\nlabel: Everything\nviews:\n  pods: {gvr: core.v1.pods}\nblocks:\n  - text: \"zone ${params.?zone.orValue('none')} has ${string(views.pods.count)} pods\"\n  - fields: {items: [{label: Logo, value: {image: assets/logo.svg, alt: The kit}}]}\n",
	"assets/logo.svg": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`,
	"ui/header.yaml":  "schema: ui/1.0\nslot: headerWidget\nid: head\nlabel: Kit head\nviews:\n  pods: {gvr: core.v1.pods}\nvalue: {text: \"'kit: ' + string(views.pods.count)\"}\nonClick: {label: Open it, navigate: {to: page, page: all}}\n",
	"ui/status.yaml":  "schema: ui/1.0\nslot: statusBar\nid: state\nlabel: Kit state\nvalue: {text: \"'kit v' + host.plugin.version\"}\n",
	"ui/card.yaml":    "schema: ui/1.0\nslot: overviewCard\nid: sum\nlabel: Kit card\nviews:\n  pods: {gvr: core.v1.pods}\nblocks:\n  - text: \"the kit counts ${string(views.pods.count)} pods\"\n",
	"ui/banner.yaml":  "schema: ui/1.0\nslot: listBanner\nid: many\nlabel: Kit notice\ngvr: core.v1.pods\nblocks:\n  - callout: {tone: warn, title: Kit has something to say}\n",
}

func kitted(t testing.TB, writes bool) (*user, *uitest.Cluster) {
	t.Helper()
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"kit": kit})
	m.AllowWrites = writes
	u := start(t, m)
	u.click("item", "prod")
	u.sees("group", "Kit notice") // which moves the list
	u.click("button", "Name")
	u.seesRows(0, pod) // sorted, after which they stay
	return u, m.Clusters["prod"]
}

// What a plugin adds is where its user looks for it, with klados' word on whose
// it is, and gone with it.
func TestAUserWithAPlugin(t *testing.T) {
	u, prod := kitted(t, true)
	from := "From the plugin kit"
	u.check("around the list", func(u *user) {
		u.reads("group", "Kit head", from)
		u.sees("text", "kit: 30")
		u.reads("group", "Kit state", from)
		u.sees("text", "kit v1.0.0")
		u.reads("group", "Kit notice", from)
		u.sees("text", "Kit has something to say")
		u.reads("button", "Kit mark", "from the plugin kit")
	})
	u.check("the banner is put away", func(u *user) {
		u.click("button", "Put away Kit notice")
		u.misses("group", "Kit notice")
	})
	u.check("in the sidebar, below klados' own", func(u *user) {
		u.click("treeitem", "Workloads, from plugins")
		u.sees("treeitem", "All the pods. "+from)
		u.sees("text", "30 pods")
		u.click("treeitem", "Kit page. "+from)
		u.isAt("group", "Page Everything")
		u.reads("group", "Page Everything", from)
		u.sees("text", "zone none has 30 pods")
		u.sees("image", "The kit")
		for _, p := range u.client.added.shown {
			if p.e.Slot.Slot == plugins.ListBanner {
				testza.AssertTrue(t, p.req.Host.Hidden, "what nobody sees is at rest")
			}
		}
		u.press("Alt+Left")
		u.sees("item", pod(0))
	})
	u.check("below klados' own overview of the cluster", func(u *user) {
		u.click("treeitem", "Overview")
		u.isAt("group", "Overview of cluster prod")
		u.reads("group", "Kit card", from)
		u.wait("text", "the kit counts 30 pods", "in the card", func(thing) bool { return true })
		u.press("Alt+Left")
		u.misses("group", "Kit card")
		u.sees("item", pod(0))
	})
	u.check("a command of the palette, by a keyword", func(u *user) {
		u.press("Ctrl+K")
		u.types("voyage")
		u.press("Enter")
		u.sees("text", "zone eu has 30 pods")
		u.press("Alt+Left")
	})
	u.check("one that asks which object", func(u *user) {
		u.press("Ctrl+K")
		u.types("mark a pod")
		u.press("Enter")
		u.isAt("textbox", "Choose the Pod that this is about")
		u.types(pod(1))
		u.press("Enter")
		u.until("the label", func() bool { return patched(prod) == 1 })
	})
	u.check("the menu of a row", func(u *user) {
		u.clickWith(gui.MouseRight, "item", pod(0))
		u.click("menuitem", "Mark it   (plugin kit): changes pods "+pod(0)+" at once")
		u.sees("group", "Changed "+pod(0)+" (pods). The plugin says: Marked "+pod(0))
		testza.AssertEqual(t, 2, patched(prod))
	})
	u.check("the page of an object", func(u *user) {
		u.click("item", pod(0))
		u.reads("tab", "Kit view", from)
		u.sees("tab", "Kit marks")
		u.reads("group", "Kit tier", from)
		u.wait("text", "tier menu", "below the rest", func(thing) bool { return true })
		u.click("tab", "Kit view")
		u.sees("text", "the kit sees "+pod(0))
	})
	u.check("its action is not klados' own of that name", func(u *user) {
		u.reads("button", "Restart", from)
		u.click("button", "Restart")
		u.sees("dialog", "Change Pod ns-000/"+pod(0)+"?")
		u.agrees("Change")
		u.misses("dialog", "…")
		u.until("the change", func() bool { return patched(prod) == 3 })
	})
	u.check("a plugin that is turned off takes all of it along", func(u *user) {
		testza.AssertNoError(t, u.client.svc.Plugin.DisablePlugin("kit"))
		for _, h := range [][2]string{{"tab", "Kit view"}, {"group", "Kit tier"}, {"button", "Restart"}, {"group", "Kit head"}, {"group", "Kit state"}, {"button", "Kit mark"}, {"treeitem", "Workloads, from plugins"}} {
			u.misses(h[0], h[1])
		}
		testza.AssertLen(t, u.client.added.shown, 0)
	})
	u.check("and brings it back", func(u *user) {
		testza.AssertNoError(t, u.client.svc.Plugin.EnablePlugin("kit"))
		u.sees("tab", "Kit view")
		u.sees("group", "Kit head")
	})
}

// A plugin whose files change is loaded anew in its place: what is open stays
// open, and shows what the files say now.
func TestAPluginThatIsLoadedAnew(t *testing.T) {
	u, _ := kitted(t, false)
	u.click("item", pod(0))
	u.click("tab", "Kit view")
	u.sees("text", "the kit sees "+pod(0))
	ui := filepath.Join(xdg.DataHome, "klados", "plugins", "kit", "ui", "a-tab.yaml")
	testza.AssertNoError(t, os.WriteFile(ui, []byte(strings.Replace(kit["ui/a-tab.yaml"], "the kit sees", "now the kit has", 1)), 0o600))
	u.sees("text", "now the kit has "+pod(0))
	info, _ := u.client.plugins.Plugin("kit")
	testza.AssertEqual(t, string(plugin.StatusActive), info.Status)
	u.reads("button", "Restart", "Read-only mode is on")
}

func pageOf(name, id string) shell.PluginPage { return shell.PluginPage{Plugin: name, ID: id} }

// Pictures of the slots, with NATIVE_SCREENSHOTS=<dir>.
func TestScreensOfSlots(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS is not set")
	}
	for _, size := range []struct {
		name  string
		width int
	}{{"wide", 1400}, {"narrow", 760}} {
		m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"kit": kit})
		m.AllowWrites = true
		r := open(t, m, size.width, 860)
		u := sit(t, r.w)
		u.client = r
		u.click("item", "prod")
		u.sees("group", "Kit notice")
		for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
			r.w.SetTheme(th)
			u.settle()
			name := size.name + "-" + theme
			r.sh.Sidebar.Toggle("plugins:Workloads")
			u.settle()
			r.shot("slots-list-"+name, 1)
			u.click("item", "pod-0000029")
			u.sees("toolbar", "Actions") // in the narrow one Restart is in the menu at its end
			r.shot("slots-object-"+name, 1)
			r.w.ScrollVerticalTo(r.tab().FocusID(), -5000)
			r.shot("slots-fields-"+name, 1)
			u.press("Escape")
			r.sh.OpenPlugin(pageOf("kit", "all"))
			u.sees("group", "Page Everything")
			r.shot("slots-page-"+name, 1)
			u.press("Alt+Left", "Ctrl+K")
			u.types("kit")
			r.shot("slots-palette-"+name, 1)
			u.press("Escape")
			u.clickWith(gui.MouseRight, "item", "pod-0000028")
			r.shot("slots-menu-"+name, 1)
			u.press("Escape")
			r.sh.Sidebar.Toggle("plugins:Workloads")
		}
		r.close()
	}
}

// A banner that comes while somebody aims at a row does not put another one
// under the pointer: it waits until the pointer is elsewhere, or rests.
func TestALateBannerMovesNoRowAway(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"kit": kit})
	u := start(t, m)
	svc := u.client.svc.Plugin
	testza.AssertNoError(t, svc.DisablePlugin("kit"))
	u.click("item", "prod")
	u.click("button", "Name")
	u.point("item", pod(3))
	testza.AssertNoError(t, svc.EnablePlugin("kit"))
	u.sees("group", "Kit head") // the rest of the plugin is there
	banner := func() *slotPanel { return u.client.added.banners.list[0] }
	u.until("what the banner says", func() bool { return banner().model() != nil })
	u.settle()
	testza.AssertFalse(t, banner().in)
	u.point("button", "Choose columns")
	u.sees("group", "Kit notice")

	u.point("item", pod(3))
	was := u.wait("item", pod(3), "in view", func(h thing) bool { return !h.hidden }).y
	banner().state.Model = nil // its when is false now
	u.client.w.InvalidateLayout()
	u.misses("group", "Kit notice")
	testza.AssertEqual(t, was, u.wait("item", pod(3), "in its place", func(h thing) bool { return !h.hidden }).y)
	u.client.now = func() time.Time { return time.Now().Add(time.Minute) } // the pointer rests
	u.client.w.InvalidateLayout()
	u.until("the room is given back", func() bool {
		return u.wait("item", pod(3), "in view", func(h thing) bool { return !h.hidden }).y < was
	})
}

// What a plugin calls its commands gives it no key, and none of the place of
// klados' own.
func TestAPluginTakesNoKey(t *testing.T) {
	greedy := pluginFiles{"manifest.json": strings.ReplaceAll(kit["manifest.json"], "kit", "greedy"),
		"ui/quit.yaml": "schema: ui/1.0\nslot: command\nid: quit\nkeywords: [quit]\naction: {label: Quit, copy: \"'x'\"}\n"}
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"greedy": greedy})
	u := start(t, m)
	u.click("item", "prod")
	for _, c := range u.client.commandList() {
		testza.AssertNotContains(t, c.id, "greedy")
	}
	u.press("Ctrl+K")
	u.types("quit")
	all := u.outline()
	testza.AssertContains(t, all, `heading "Plugins"`)
	testza.AssertTrue(t, strings.Index(all, `heading "Actions"`) < strings.Index(all, `heading "Plugins"`), "klados' own of the name comes first")
	testza.AssertContains(t, all, "Quit, Plugin Plugin greedy  ·  prod")
}
