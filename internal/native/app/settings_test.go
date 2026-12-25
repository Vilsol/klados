package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// desktop writes the config.json of the desktop app, and checks at the end that
// nothing changed a byte of it.
func desktop(t *testing.T, config string) {
	t.Helper()
	settings(t, config)
	path := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	t.Cleanup(func() {
		now, err := os.ReadFile(path)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, config, string(now), "config.json is the desktop app's")
	})
}

// goTo presses Tab until a thing has the keyboard.
func (u *user) goTo(role, name string) {
	u.Helper()
	for range 60 {
		for _, h := range u.look() {
			if h.focused && h.called(role, name) {
				testza.AssertFalse(u, h.hidden, name+" has the keyboard, and is out of view")
				return
			}
		}
		u.press("Tab")
	}
	u.Fatalf("Tab does not come to %s %q; on screen:\n%s", role, name, u.outline())
}

func TestSettings_WithTheKeyboardAlone(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	desktop(t, `{"schemaVersion":1,"theme":"dark","fontSize":14}`)
	u := start(t, m)
	u.press("Ctrl+K")
	u.types("settings")
	u.sees("item", "Settings, Command…")
	u.press("Enter")
	u.isAt("list", "Pages of the settings")
	u.sees("heading", "General")
	u.reads("group", "Colours", "From config.json")

	u.goTo("button", "Colours: Light")
	u.press("Enter")
	testza.AssertEqual(t, look.Light.Bg, u.w.Theme().Cfg.ColorBackground)
	u.reads("group", "Colours", "Changed here")
	u.goTo("button", "Colours: as in config.json, Dark")
	u.press("Enter")
	testza.AssertEqual(t, look.Dark.Bg, u.w.Theme().Cfg.ColorBackground)
	u.reads("group", "Colours", "From config.json")
	u.isAt("list", "Pages of the settings")

	u.goTo("textbox", "Text size")
	u.press("Up", "Up")
	testza.AssertEqual(t, 16, u.client.textSize())
	u.press("Ctrl+A", "Backspace")
	u.types("99")
	u.sees("group", "It is a number from 10 to 32")
	u.press("Ctrl+A", "Backspace")
	u.types("20")
	u.misses("group", "It is a number from 10 to 32")
	testza.AssertEqual(t, 20, u.client.textSize())

	u.press("Escape")
	u.isAt("list", "Clusters")
	u.press("Ctrl+,")
	u.isAt("list", "Pages of the settings")
	u.press("Up", "Up")
	u.isAt("textbox", "Search all settings")
	u.types("tolerations")
	u.sees("heading", "1 setting found")
	u.press("Down")
	u.isAt("textbox", "Tolerations")
	u.types("[1")
	u.sees("group", "Tolerations are a JSON list of objects")
	u.client.close()

	u = start(t, m)
	testza.AssertEqual(t, 20, u.client.textSize(), "it stays so")
}

func TestSettings_OfACluster(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	m.AllowWrites = true
	r := start(t, m)
	prod, staging := string(r.client.id("prod")), string(r.client.id("staging"))
	r.client.close()
	desktop(t, `{"schemaVersion":1,"theme":"dark","clusters":{"`+prod+`":{"readOnly":true}}}`)
	u := start(t, m)
	u.click("button", "Settings")
	u.click("button", "Settings of: All clusters")
	u.types("prod")
	u.press("Enter")
	u.sees("button", "Settings of: prod")
	u.sees("group", "config.json protects with this. Only the desktop app can switch it off")
	u.reads("button", "Read-only: Off", "Only the desktop app can switch it off")
	testza.AssertTrue(t, u.client.svc.App.ReadOnly(prod))

	u.click("button", "Settings of: prod")
	u.types("staging")
	u.press("Enter")
	u.sees("button", "Settings of: staging")
	testza.AssertFalse(t, u.client.svc.App.ReadOnly(staging))
	u.click("button", "Read-only: On")
	testza.AssertTrue(t, u.client.svc.App.ReadOnly(staging), "at once")
	u.click("textbox", "Name")
	u.types("Rehearsal")
	u.press("Enter")
	u.sees("button", "Settings of: Rehearsal")
	u.click("item", "Appearance")
	u.click("button", "Accent colour: #ec4899")
	u.press("Escape")
	testza.AssertEqual(t, look.Dark.Accent, look.Current().Accent, "no other cluster")
	u.reads("item", "Rehearsal", "context staging")
	u.click("item", "Rehearsal")
	u.reads("grid", "Pods", "Live")
	testza.AssertEqual(t, gui.Hex(0xec4899), look.Current().Accent)
	u.click("button", "Settings")
	u.press("Escape")
	u.reads("grid", "Pods", "Live")
	u.isAt("grid", "Pods")
}

// A cluster whose certificate nobody checks says so in the list, and leads to the
// setting, which this client can only make stricter; so does a refused certificate.
func TestSettings_TLSVerification(t *testing.T) {
	m := uitest.New(t, two())
	m.CheckTLS(t)
	r := start(t, m)
	prod := string(r.client.id("prod"))
	r.client.close()
	desktop(t, `{"schemaVersion":1,"clusters":{"`+prod+`":{"insecureSkipTLSVerify":true}}}`)
	u := start(t, m)
	u.reads("item", "prod", "certificate not checked, by its settings")
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+,")
	u.click("button", "Settings of: All clusters")
	u.types("prod")
	u.press("Enter")
	u.click("button", "TLS verification: On")
	u.press("Escape")
	u.click("button", "Connection: certificate refused. What can be done")
	u.types("TLS")
	u.press("Enter")
	u.sees("button", "Settings of: prod")
	u.reads("group", "TLS verification", "")
}

func TestSettings_WhereItStarts(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+,")
	u.click("button", "At the start: The clusters")
	u.client.close()
	u = start(t, m)
	u.isAt("list", "Clusters")
	u.reads("item", "prod", "not connected")
	u.press("Ctrl+,")
	u.click("button", "At the start: One cluster")
	u.click("button", "Cluster at the start: Choose a cluster")
	u.types("staging")
	u.press("Enter")
	u.sees("button", "Cluster at the start: staging")
	u.client.close()
	u = start(t, m)
	u.reads("grid", "Pods", "Live")
	u.sees("button", "Cluster staging, connected. Switch cluster")
}

// Nothing that is written is cut off, or over something else, whatever the size of
// the text.
func TestTextSize_EverythingStaysInItsPlace(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // texts are measured with the font
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"kit": kit, "tuned": tuned})
	settings(t, `{"schemaVersion":1,"theme":"dark"}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.sees("group", "Kit notice")
	u.sees("text", "kit: 30")
	u.click("item", "pod-0000029")
	u.sees("group", "Overview of Pod pod-0000029")
	check := func(where string, size int) {
		t.Helper()
		u.settle()
		var walk func(l *gui.Layout, box *gui.Shape)
		walk = func(l *gui.Layout, box *gui.Shape) {
			s := l.Shape
			if s == nil {
				return
			}
			if s.TC != nil && s.TC.Text != "" && box != nil && s.Height > box.Height+1 {
				t.Errorf("%s with text of %d pixels: %q is %.0f high in a box of %.0f (%s)", where, size, s.TC.Text, s.Height, box.Height, box.ID)
			}
			if box = s; s.Scrollable {
				box = nil
			}
			for i := range l.Children {
				walk(&l.Children[i], box)
			}
		}
		walk(u.w.TestRender(nil), nil)
	}
	u.client.resize(1600, 1000)
	for _, size := range []int{13, 16, 24, 32} {
		testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", size))
		u.client.dress(u.w)
		check("a list with an object", size)
		for _, button := range []string{listID + ":columns", "object:close", "header:settings"} {
			u.whole(button, size)
		}
		u.press("Ctrl+K")
		check("the palette", size)
		u.press("Escape", "Alt+N")
		check("the namespaces", size)
		u.press("Escape", "Ctrl+,")
		check("the settings", size)
		u.client.openSettings("", ofPlugin+"tuned")
		u.sees("textbox", "Every")
		check("the settings of a plugin", size)
		u.toPlugins()
		check("the plugins", size)
		u.client.sh.OpenPlugin(pageOf("kit", "all"))
		u.sees("text", "zone none has 30 pods")
		check("a page of a plugin", size)
		u.press("Alt+Home")
		check("the clusters", size)
		u.press("Alt+Left", "Alt+Left", "Alt+Left", "Alt+Left")
		u.reads("grid", "Pods", "Live")
		u.client.sh.OpenKind(events.GVR)
		u.sees("slider", "When the events were")
		check("the events", size)
		u.client.sh.OpenPlugin(shell.ClusterOverview)
		u.sees("link", "Deployments")
		u.oneLine("Deployments", size)
		u.press("Alt+Left", "Alt+Left")
		u.reads("grid", "Pods", "Live")
	}
}

// oneLine checks that the words of a link are not broken to have room.
func (u *user) oneLine(link string, size int) {
	u.Helper()
	h := u.wait("link", link, "", func(thing) bool { return true })
	if h.H > 2*look.Size(12) {
		u.Errorf("the link %q is %.0f high, with text of %d pixels", link, h.H, size)
	}
}

// whole checks that all of a button can be seen.
func (u *user) whole(name string, size int) {
	u.Helper()
	width, _ := u.w.WindowSize()
	found := false
	var walk func(l *gui.Layout, view area)
	walk = func(l *gui.Layout, view area) {
		s := l.Shape
		if s == nil {
			return
		}
		found = found || s.ID == name
		if s.ID == name && s.X+s.Width > view.right+1 {
			u.Errorf("%s ends at %.0f, and what shows of it at %.0f, with text of %d pixels", name, s.X+s.Width, view.right, size)
		}
		if s.Clip {
			view = view.and(areaOf(s))
		}
		for i := range l.Children {
			walk(&l.Children[i], view)
		}
	}
	walk(u.w.TestRender(nil), area{0, 0, float32(width), 1e6})
	testza.AssertTrue(u, found, name)
}

func TestSettings_Keys(t *testing.T) {
	m := uitest.New(t, two())
	desktop(t, `{"schemaVersion":1,"keybindings":{"toggle-sidebar":"Control+Shift+B"}}`)
	u := start(t, m)
	u.types("?")
	u.click("button", "Change the keys…")
	u.sees("heading", "Keys")
	u.click("textbox", "Search all settings")
	u.types("alt+home")
	u.press("Down", "Enter")
	u.isAt("button", "Press the keys for: Show the list of clusters. Escape leaves it as it is")
	u.press("Ctrl+K")
	u.sees("group", "Ctrl+K is that of “Find a kind, an object, a cluster or a command”, which has it no more then. Enter takes it")
	u.press("Down")
	u.sees("group", "Down is what lists and buttons need")
	u.press("Ctrl+Shift+H")
	u.isAt("button", "Show the list of clusters: Ctrl+Shift+H")
	u.press("Ctrl+Shift+H")
	u.isAt("list", "Clusters")

	u.press("Ctrl+K")
	u.types("change the keys")
	u.press("Enter")
	u.goTo("button", "Switch cluster: Alt+C")
	u.press("Enter")
	u.press("Ctrl+Shift+H")
	u.click("button", "Take Control+Shift+h for: Switch cluster")
	u.isAt("button", "Switch cluster: Ctrl+Shift+H")
	u.press("Tab")
	u.isAt("button", "Show the list of clusters: Alt+Home")
	u.press("Ctrl+Shift+H")
	u.sees("dialog", "Switch cluster")
	u.press("Escape")
	u.press("Enter", "Ctrl+J", "Enter")
	u.isAt("button", "Show the list of clusters: Ctrl+J")
	u.click("textbox", "Search all settings")
	u.types("sidebar")
	u.reads("group", "Show or hide the sidebar", "From config.json")
	u.click("button", "Show or hide the sidebar: Klados’ own")
	u.sees("button", "Show or hide the sidebar: Ctrl+B")
	u.click("button", "Show or hide the sidebar: As in config.json")
	u.sees("button", "Show or hide the sidebar: Ctrl+Shift+B")
	u.press("Escape")
	u.click("item", "Keys")
	u.click("button", "Undo all changes")
	u.press("Alt+C")
	u.sees("dialog", "Switch cluster")
}

// What the lists have of their own is on the pages of the settings, and what is
// changed there shows in them.
func TestSettings_ColumnsAndFilters(t *testing.T) {
	m := uitest.New(t, two())
	desktop(t, `{"schemaVersion":1,"columnPrefs":{"core.v1.pods":{"columns":{},"order":["Status","Name"],"sort":{"column":"Name","direction":"desc"}}},"savedFilters":{"core.v1.pods":[{"name":"broken","search":"Error"}]}}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	first := func(title string) {
		t.Helper()
		u.until("the first column "+title, func() bool { at := u.titles(); return len(at) > 0 && at[0] == title })
	}
	first("Status")
	u.press("Ctrl+,")
	u.click("item", "Columns")
	u.reads("group", "Pod", "From config.json")
	u.click("button", "Pod: klados’ columns")
	u.reads("group", "Pod", "Changed here")
	u.sees("button", "Pod: as in config.json")

	u.click("item", "Saved filters")
	u.reads("group", "Pod: broken", "From config.json")
	u.click("button", "Add a filter…")
	u.types("pod")
	u.press("Enter")
	u.isAt("textbox", "Name of the filter of Pod")
	u.types("web")
	u.press("Tab")
	u.types("ns:ns-001")
	u.press("Tab", "Enter")
	u.reads("group", "Pod: web", "Saved here")
	u.press("Escape")
	u.reads("grid", "Pods", "Live")
	first("Name")
	u.press("Alt+F")
	u.sees("item", "web…")
	u.sees("item", "broken…")
	u.press("Escape", "Ctrl+,")
	u.click("button", "Delete the filter web")
	u.misses("group", "Pod: web")
}

// What the desktop app saves shows here at once: filters, favourites, columns, keys,
// colours, also in a window of its own. What the user typed, and has here, stays.
func TestSettings_FollowTheDesktopApp(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	settings(t, `{"schemaVersion":1,"theme":"dark"}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.types("/ns:ns-000")
	u.reads("grid", "Pods", "10 items, Live")
	u.client.sh.SaveFilter("mine", "pod", false)
	u.click("item", pod(0))
	u.sees("tab", "Logs")
	u.press("Alt+L")
	u.sees("button", "Container: app")
	u.press("Alt+W")
	p := u.opened()
	u.press("Alt+F", "Down")
	u.types("i")
	mine := func() string { f, _ := u.client.ownFilter(); return f.Name }
	testza.AssertEqual(t, "mine", mine())

	settings(t, `{"schemaVersion":1,"theme":"light","fontSize":15,"keybindings":{"close-bottom-tab":"Alt+x"},"savedFilters":{"core.v1.pods":[{"name":"First","search":"ns:ns-001"}]},
		"columnPrefs":{"core.v1.pods":{"columns":{},"order":["Status","Name"]}},"clusters":{"`+string(u.client.id("prod"))+`":{"favoriteNamespaces":["ns-002"]}}}`)
	u.sees("item", "First, ns:ns-001, all clusters, in config.json")
	testza.AssertEqual(t, "mine", mine(), "the cursor stays at its filter")
	u.press("Escape")
	testza.AssertEqual(t, "ns:ns-000", strings.TrimSpace(u.client.sh.List().Table.Filter()))
	u.until("the first column Status", func() bool { return u.titles()[0] == "Status" })
	testza.AssertEqual(t, look.Light.Bg, u.w.Theme().Cfg.ColorBackground)
	testza.AssertEqual(t, look.Light.Bg, p.w.Theme().Cfg.ColorBackground)
	u.press("Alt+N")
	u.reads("item", "ns-002…", "")
	testza.AssertEqual(t, []string{"ns-002"}, u.client.sh.Favorites())
	u.press("Escape")
	p.press("Ctrl+W")
	testza.AssertFalse(t, p.w.CloseRequested(), "that is not its key any more")
	p.press("Alt+X")
	p.shut()

	// What is set here holds over what comes later.
	u.client.setTheme(u.w, "dark")
	settings(t, `{"schemaVersion":1,"theme":"light","fontSize":15}`)
	u.until("klados' own columns", func() bool { return u.titles()[0] == "Name" })
	testza.AssertEqual(t, look.Dark.Bg, u.w.Theme().Cfg.ColorBackground)
	testza.AssertLen(t, u.client.sh.Favorites(), 0)
}

func TestShots_Settings(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	settings(t, `{"schemaVersion":1,"theme":"dark"}`)
	u := start(t, m)
	for _, c := range []struct {
		name          string
		width, height int
		size          int
		theme         string
	}{{"dark", 1280, 800, 16, "dark"}, {"light-narrow", 560, 800, 16, "light"}, {"light-150", 1100, 800, 24, "light"}, {"dark-200", 1280, 800, 32, "dark"}} {
		testza.AssertNoError(t, u.client.b.SaveSetting("", "theme", c.theme))
		testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", c.size))
		u.client.dress(u.w)
		u.client.resize(c.width, c.height)
		for _, page := range []string{"General", "Appearance", "Volume browser", "Keys"} {
			u.client.openSettings("", page)
			u.client.shot("settings-"+c.name+"-"+page, 1)
		}
	}
}

// A cluster that is read-only for what is kept for its name says so, whatever is set.
func TestSettings_ReadOnlyForAHeldName(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	desktop(t, `{"schemaVersion":1,"kubeconfigPaths":["/nowhere/work.yaml"],"heldContextNames":["prod"],"heldContexts":{"prod":{"doubt":["/nowhere/work.yaml"]}},"legacyContexts":{"prod":{"cluster":{"readOnly":true}}}}`)
	u := start(t, m)
	u.sees("group", "Kept for prod, from before contexts had ids: read-only…")
	u.click("button", "What to do with prod")
	u.types("settings")
	u.press("Enter")
	u.sees("group", "It is read-only all the same…")
	u.click("button", "Settings of: prod")
	u.types("staging")
	u.press("Enter")
	u.sees("button", "Settings of: staging")
	u.misses("group", "It is read-only all the same…")
}

func TestSettings_Licences(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	u.click("button", "Settings")
	u.click("item", "Open source licences")
	u.sees("heading", "Open source licences")
	u.sees("textarea", "Open source licences")
	u.click("item", "General")
	u.sees("item", "Keys")
}

func TestSettings_SayWhereTheLogIs(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	u.client.svc.LogFile = "/state/klados-native.log"
	u.click("button", "Settings")
	u.sees("text", "What you change here holds in this client, over the config.json of the desktop app, which stays as it is. The log, for a bug report, is in /state/klados-native.log…")
}
