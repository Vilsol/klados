package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// aScreen is something that the window shows, and which part of the window that is: the
// least that has all of these in it.
type aScreen struct {
	name string
	of   []string
	open func(t *testing.T) *user
}

func podsOf(t *testing.T) *user {
	u, _ := writer(t, two())
	return u
}

func (u *user) opens(name string) *user {
	u.click("item", name)
	u.sees("group", "Overview of Pod "+name)
	return u
}

// inThePanel has a shell and a log in the bottom panel.
func inThePanel(t *testing.T) *user {
	u, prod, _ := operator(t)
	namespace, other := prod.Pod(1)
	prod.SetPod(t, 1, func(*corev1.Pod) {})
	prod.Logs.Container(namespace, other, "app").Write("a line")
	u.press("Alt+T")
	u.sees("terminal", "bash in app of pod "+pod(0))
	u.press("Ctrl+Shift+M", "Alt+J")
	u.clickWith(gui.MouseRight, "item", other)
	u.click("menuitem", "Logs in the bottom panel")
	u.sees("tab", "Logs of "+other+", app, prod")
	return u
}

var ourScreens = []aScreen{
	{name: "object-beside", of: []string{objectPane}, open: func(t *testing.T) *user { return podsOf(t).opens(pod(29)) }},
	{name: "object-full", of: []string{objectPane}, open: func(t *testing.T) *user {
		u, _ := at(t, deployments, true, nil)
		return u
	}},
	{name: "object-gone", of: []string{objectPane}, open: func(t *testing.T) *user {
		u := podsOf(t).opens(pod(29))
		must(t, u.client.m.Clusters["prod"].API.Delete(pods, 29))
		u.sees("group", gone)
		return u
	}},
	{name: "object-of-a-plugin", of: []string{objectPane}, open: func(t *testing.T) *user {
		u, _ := kitted(t, true)
		return u.opens(pod(0))
	}},
	{name: "banner-of-a-plugin", of: []string{"banner:kit.many-strip"}, open: func(t *testing.T) *user {
		u, _ := kitted(t, true)
		return u
	}},
	{name: "page-of-a-plugin", of: []string{"plugin:page"}, open: func(t *testing.T) *user {
		u, _ := kitted(t, true)
		u.client.sh.OpenPlugin(pageOf("kit", "all"))
		u.sees("group", "Page Everything")
		return u
	}},
	{name: "overview-of-a-cluster", of: []string{"plugin:page"}, open: func(t *testing.T) *user {
		u, _ := kitted(t, true)
		u.client.sh.OpenPlugin(shell.ClusterOverview)
		u.wait("text", "the kit counts 30 pods", "in the card", func(thing) bool { return true })
		return u
	}},
	{name: "bottom", of: []string{bottomPane}, open: inThePanel},
	{name: "bottom-empty", of: []string{bottomPane}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.press("Ctrl+J")
		u.sees("text", "Nothing is open here")
		return u
	}},
	{name: "bottom-asks", of: []string{popupID}, open: func(t *testing.T) *user {
		u := inThePanel(t)
		u.click("button", "Close Terminal of "+pod(0)+", app, prod")
		u.sees("dialog", "Close Terminal of "+pod(0)+", app, prod?")
		return u
	}},
	{name: "window", of: []string{"pop:bar", "pop:status"}, open: func(t *testing.T) *user {
		u := inThePanel(t)
		u.press("Alt+W")
		p := u.opened()
		p.sees("button", "Put it back into the bottom panel")
		return p
	}},
	{name: "forward", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t).opens(pod(29))
		u.click("button", "Forward Port")
		u.sees("dialog", "Forward…")
		u.sees("textbox", "Listens on")
		return u
	}},
	{name: "forwards-none", of: []string{fwdID + "new", fwdRows}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.click("treeitem", "Port Forwards")
		u.sees("group", "No port-forwards…")
		return u
	}},
	{name: "forwards", of: []string{fwdID + "new", fwdRows}, open: func(t *testing.T) *user {
		m := uitest.New(t, two())
		m.AllowWrites = true
		first := start(t, m)
		prod := string(first.client.id("prod"))
		first.client.close()
		desktop(t, `{"schemaVersion":1,"portForwards":{"`+prod+`":[{"id":"theirs","namespace":"ns-000","resource":"db-0","targetKind":"pod","targetName":"db-0","localPort":15432,"remotePort":5432,"enabled":true}]}}`)
		u := start(t, m)
		u.click("item", "prod")
		u.reads("grid", "Pods", "Live")
		u.click("treeitem", "Port Forwards")
		u.sees("item", "Pod db-0:5432")
		return u
	}},
	{name: "delete-typed", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.press("Ctrl+A", "Delete")
		u.sees("dialog", "Delete resources in prod")
		return u
	}},
	{name: "delete-one", of: []string{popupID}, open: func(t *testing.T) *user {
		u, _ := at(t, deployments, true, nil)
		u.click("button", "Delete")
		u.sees("dialog", "Delete …")
		return u
	}},
	{name: "labels", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.holding(gui.ModCtrl, "item", u.items()[0])
		u.click("button", "Labels")
		u.sees("textbox", "Keys to remove, separated by commas")
		return u
	}},
	{name: "scale", of: []string{popupID}, open: func(t *testing.T) *user {
		u, _ := at(t, deployments, true, nil)
		u.click("button", "Scale")
		u.sees("textbox", "Replicas")
		return u
	}},
	{name: "manifest", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.desk.clipboard = twoObjects
		u.press("Ctrl+O", "Ctrl+V")
		u.sees("dialog", "Apply a manifest to prod")
		return u
	}},
	{name: "manifest-asks", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.desk.clipboard = twoObjects
		u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Apply 2 objects to prod?")
		return u
	}},
	{name: "manifest-of-others", of: []string{popupID}, open: func(t *testing.T) *user {
		u, _ := ofOthers(t)
		u.desk.clipboard = secretOfNs + "stringData: {password: ours}\n---\n" + scaled
		u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Take over fields that others manage?")
		u.click("item", "Deployment ns-000/app-0000000")
		return u
	}},
	{name: "manifest-by-a-form", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		b := &noteForms{t: t, tmpl: noteTemplate(t)}
		u.client.makerPanel = b.OpenPanel
		u.client.createForms = func(string) []createForm {
			return []createForm{{Plugin: "node-annotator", ID: "maintenance-note", Label: "Maintenance note"}}
		}
		for _, k := range u.client.sh.Snapshot().Kinds {
			if k.GVR == "core.v1.configmaps" {
				u.client.openDraft(u.w, true, k)
			}
		}
		u.sees("button", "Template ConfigMap")
		u.click("button", "Maintenance note, a form of the plugin node-annotator")
		u.sees("group", "Form of the plugin node-annotator")
		return u
	}},
	{name: "manifest-left", of: []string{popupID}, open: func(t *testing.T) *user {
		u := podsOf(t)
		u.desk.clipboard = twoObjects
		u.press("Ctrl+O", "Ctrl+V")
		u.until("the text", func() bool { u.look(); return u.manifest() == twoObjects })
		u.press("Escape", "Tab", "Escape")
		u.sees("button", "Discard")
		return u
	}},
	{name: "template-dialog", of: []string{popupID}, open: func(t *testing.T) *user {
		u, _ := templated(t, true, dialogTab)
		u.sees("text", "note: none")
		u.click("button", "Annotate")
		u.sees("text", "Plugin marker")
		return u
	}},
	{name: "events", of: []string{eventsID + "bar", eventsID + "count"}, open: func(t *testing.T) *user {
		u, _ := stream(t, 100, happened()...)
		u.press("Down", "PageDown")
		return u
	}},
	{name: "events-none", of: []string{eventsID + "none"}, open: func(t *testing.T) *user {
		u, _ := stream(t, 0)
		u.client.filterEvents(func(f *events.Filter) { f.HideNormal = true })
		u.sees("button", "Show all events")
		return u
	}},
	{name: "volume-asks", of: []string{popupID}, open: func(t *testing.T) *user {
		u, claim := browsing(t, true)
		u.client.browseWith(u.w, realtime.ObjectRef{Context: string(u.client.sh.Place().Context), GVR: shell.Claims, Namespace: "ns-000", Name: claim.Name})
		u.isAt("textbox", "Image")
		return u
	}},
	{name: "volume-waits", of: []string{bottomPane}, open: func(t *testing.T) *user {
		u, _ := browsing(t, true)
		u.click("button", "Browse Volume")
		u.helper()
		return u
	}},
	{name: "volume", of: []string{bottomPane}, open: func(t *testing.T) *user {
		u, claim := browsing(t, true)
		u.click("button", "Browse Volume")
		u.podIs(claim, u.helper(), helperRuns())
		u.sees("group", "The volume is at …")
		return u
	}},
	{name: "failed", of: []string{objectPane}, open: func(t *testing.T) *user {
		caught.Expect(t)
		u, _, _ := busy(t)
		u.client.yaml.Model.Session.HL = nil
		u.w.InvalidateLayout()
		u.sees("group", "Klados failed to show the YAML…")
		return u
	}},
}

// notOurs says what does not grow of what is not of these files.
func notOurs(wrong string) bool {
	for _, part := range []string{
		"f-Logo/1: ", // a picture of a plugin is as large as that says
		"list:kind:", // the rows have a test of their own
		// Until the frame of the window has its sizes from the table, too: App.input and
		// App.named, message, and how much of a page there is to see for its scroll bar.
		"sheet:remote: ", "sheet:local: ", "sheet:address: ", "set:field-", "change:key-0: ", "change:value-0: ", "change:remove: ", "change:replicas: ", "change:typed: ",
		"forwards:rows: ", "broken:part-", "object:1-overview/2/0: ", "object:1-overview/4/0: ", "plugin:page/4/0: ",
	} {
		if strings.Contains(wrong, part) {
			return true
		}
	}
	return false
}

// partOf is the least part of l that has all of ids in it.
func partOf(l *gui.Layout, ids []string) *gui.Layout {
	found := map[string]bool{}
	var walk func(l *gui.Layout)
	walk = func(l *gui.Layout) {
		if l.Shape != nil {
			found[l.Shape.ID] = true
		}
		for i := range l.Children {
			walk(&l.Children[i])
		}
	}
	walk(l)
	if slices.ContainsFunc(ids, func(id string) bool { return !found[id] }) {
		return nil
	}
	for i := range l.Children {
		if in := partOf(&l.Children[i], ids); in != nil {
			return in
		}
	}
	return l
}

// With text of another size, in a window that is as much larger, what is about an object,
// the bottom panel and the dialogs look as before, only larger; and in a window that is
// not, no text is cut, and none touches a line.
func TestSizes_OfObjectsAndDialogs(t *testing.T) {
	pictures := os.Getenv("NATIVE_SCREENSHOTS")
	if pictures == "" {
		t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // texts are measured with the font
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	for _, s := range ourScreens {
		t.Run(s.name, func(t *testing.T) {
			u := s.open(t)
			client := u.client
			at := func(size, width, height int, theme string) looktest.Drawn {
				t.Helper()
				client.setTheme(client.w, theme)
				client.setTextSize(client.w, size)
				client.objectWidth = 0
				u.w.EventFn(&gui.Event{Type: gui.EventResized, WindowWidth: width, WindowHeight: height})
				client.bottom.SetHeight(float32(height)/3, float32(height))
				u.settle()
				u.look()
				if pictures != "" {
					must(t, soft.RenderToPNG(u.w, 1, filepath.Join(pictures, fmt.Sprintf("%s-%d-%s-%d.png", s.name, width, theme, size))))
				}
				in := partOf(u.w.TestRender(nil), s.of)
				if in == nil {
					t.Fatalf("no %s with text of %d in %dx%d", strings.Join(s.of, " or "), size, width, height)
				}
				return looktest.Take(in)
			}
			for _, in := range []struct{ size, width int }{{24, 1280}, {16, 1280}, {12, 1280}, {16, 700}} {
				for _, wrong := range looktest.Cramped(at(in.size, in.width, 800, "dark"), 2*float32(in.size)/look.UsualSize) {
					// The toolkit's sign in a box is as large as that, and what is wrong with a
					// text is cut at the foot of the editor, which reads it out.
					if !strings.HasPrefix(wrong, `"✓"`) && !strings.Contains(wrong, "draft:text") {
						t.Errorf("text of %d in %d px: %s", in.size, in.width, wrong)
					}
				}
			}
			if pictures != "" {
				at(look.UsualSize, 1280, 800, "light")
				return
			}
			client.sh.Sidebar.Hidden = true // it is not of here, and has a width of its own
			for _, size := range []int{12, 24} {
				k := float32(size) / look.UsualSize
				var wrong, flips []string
				for _, width := range []int{1280, 1200, 1360} {
					usual := at(look.UsualSize, width, 800, "dark")
					if wrong, flips = looktest.Grown(usual, at(size, int(float32(width)*k), int(800*k), "dark"), k); len(flips) == 0 {
						break
					}
				}
				for _, w := range slices.DeleteFunc(slices.Concat(flips, wrong), notOurs) {
					t.Errorf("text of %d: %s", size, w)
				}
			}
		})
	}
}
