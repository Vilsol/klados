package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// pluginFiles are those of the test plugin "notes", by their paths.
type pluginFiles map[string]string

func notes(version, permissions string, more pluginFiles) pluginFiles {
	out := pluginFiles{"manifest.json": `{"schemaVersion": 1, "name": "notes", "version": "` + version + `", "displayName": "Notes of \u202eklados", "description": "Keeps notes.", "minHostVersion": "1.0.0",
		"permissions": {` + permissions + `}, "extensions": {"ui": ["ui/"]}}`, "ui/hello.yaml": "schema: ui/1.0\nslot: command\nid: hello\naction: {label: Say hello, copy: \"'hello'\"}\n"}
	for name, text := range more {
		out[name] = text
	}
	return out
}

func (f pluginFiles) write(t testing.TB, dir string) string {
	t.Helper()
	for name, text := range f {
		path := filepath.Join(dir, name)
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
		testza.AssertNoError(t, os.WriteFile(path, []byte(text), 0o600))
	}
	return dir
}

// installed is a machine with plugins in its folder.
func installed(t testing.TB, m *uitest.Machine, plugins map[string]pluginFiles) *uitest.Machine {
	t.Helper()
	m.Plugins = true
	for name, files := range plugins {
		files.write(t, filepath.Join(xdg.DataHome, "klados", "plugins", name))
	}
	return m
}

func (u *user) toPlugins() {
	u.Helper()
	u.press("Ctrl+K")
	u.types("manage plugins")
	u.press("Enter")
	u.isAt("group", "Plugins")
}

func TestPluginsAreOffByDefault(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"notes": notes("1.0.0", "", nil)})
	m.Plugins = false
	u := start(t, m)
	u.toPlugins()
	u.sees("text", "This preview loads no plugins unless it is started with --plugins.")
	u.misses("group", "Plugin notes")
}

// The life of a plugin, as its user has it.
func TestAUserManagesAPlugin(t *testing.T) {
	m := installed(t, uitest.New(t, two()), nil)
	u := start(t, m)
	question := "Install the plugin notes 1.0.0?"
	u.check("a file asks first, and Cancel has the keyboard", func(u *user) {
		u.toPlugins()
		u.sees("text", "No plugins are installed.")
		u.desk.openFrom = notes("1.0.0", `"storage": true`, nil).write(t, t.TempDir())
		u.click("button", "Install a plugin from a file")
		u.sees("dialog", question)
		u.isAt("button", "Cancel")
		all := u.outline()
		testza.AssertContains(t, all, "klados asks before a plugin runs for the first time.")
		testza.AssertContains(t, all, `group "The plugin says"`)
		testza.AssertNotContains(t, all, "\u202e")
	})
	u.check("a no leaves nothing", func(u *user) {
		u.press("Enter")
		u.misses("dialog", question)
		u.isAt("button", "Install a plugin from a file")
		_, err := os.Stat(filepath.Join(xdg.DataHome, "klados", "plugins", "notes"))
		testza.AssertTrue(t, os.IsNotExist(err))
	})
	u.check("nobody agrees with a key that is still down", func(u *user) {
		u.click("button", "Install a plugin from a file")
		u.hasRead("Agree and install")
		u.press("Tab")
		u.isAt("button", "Agree and install")
		u.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyEnter, KeyRepeat: true})
		u.settle()
		u.sees("dialog", question)
	})
	u.check("a yes installs it", func(u *user) {
		u.press("Enter")
		u.reads("group", "Plugin notes", "Active")
		u.sees("group", "Installed the plugin notes 1.0.0")
	})
	u.check("an upgrade that asks for more says what is new", func(u *user) {
		u.desk.openFrom = notes("1.1.0", `"storage": true, "resources": [{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]}]`, nil).write(t, t.TempDir())
		u.click("button", "Install a plugin from a file")
		u.sees("dialog", "Upgrade the plugin notes from 1.0.0 to 1.1.0?")
		u.sees("text", "It asks for more than you agreed to.")
		testza.AssertContains(t, u.outline(), "(new)")
		u.agrees("Agree and upgrade")
		u.sees("group", "Upgraded the plugin notes from 1.0.0 to 1.1.0")
	})
	u.check("what it may do is on its card", func(u *user) {
		u.click("button", "What notes may do")
		u.sees("text", "On every cluster, with your own access, it may:")
	})
	u.check("off and on again", func(u *user) {
		u.click("button", "Disable notes")
		u.reads("group", "Plugin notes", "Disabled")
		u.click("button", "Enable notes")
		u.reads("group", "Plugin notes", "Active")
		u.click("button", "Reload notes")
		u.reads("group", "Plugin notes", "Active")
	})
	u.check("uninstalled only by a yes", func(u *user) {
		u.click("button", "Uninstall notes")
		u.isAt("button", "Cancel")
		u.press("Escape")
		u.reads("group", "Plugin notes", "Active")
		u.click("button", "Uninstall notes")
		u.agrees("Uninstall")
		u.misses("group", "Plugin notes")
		u.sees("text", "No plugins are installed.")
	})
}

// What does not run says why.
func TestPluginsThatDoNotRun(t *testing.T) {
	js := pluginFiles{"manifest.json": `{"schemaVersion": 1, "name": "parts", "version": "1.0.0", "displayName": "Parts", "minHostVersion": "1.0.0", "permissions": {}, "extensions": {"statusBar": [{"id": "a", "label": "A", "component": "a.js"}]}}`, "a.js": "export default null"}
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"notes": notes("1.0.0", `"storage": true`, nil), "parts": js, "broken": {"manifest.json": "{"}})
	theirs, err := plugin.Own("notes")
	testza.AssertNoError(t, err)
	u := start(t, m)
	u.toPlugins()
	u.sees("group", "1 plugin is switched off because of an error. The message on each one says what to do; reload it once that is done.")
	u.reads("group", "Plugin broken", "Error")
	u.sees("text", "A part of its UI is JavaScript, which this client does not run. That is missing here; the desktop app has it, if you trust it there.")
	u.sees("text", "Another klados on this computer has this plugin open. Until that one closes, the plugin reads here what it stored there, stores nothing, and changes no cluster by itself.")
	theirs.Release()
	u.misses("text", "Another klados on this computer has this plugin open. Until that one closes, the plugin reads here what it stored there, stores nothing, and changes no cluster by itself.")

	u.click("button", "Look at what parts may do, and agree")
	u.agrees("Agree")
	u.misses("button", "Look at what parts may do, and agree")
	kept, _ := plugin.NewConsents(filepath.Join(xdg.ConfigHome, "klados")).Get("parts")
	testza.AssertTrue(t, kept.Confirmed)
	testza.AssertNotEqual(t, "", kept.Components, "what the user trusts in the desktop app stays trusted there")
}

// Pictures of the page and of the question, with NATIVE_SCREENSHOTS=<dir>.
func TestScreensOfPlugins(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS is not set")
	}
	danger := `"storage": true, "exec": true, "resources": [{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get", "list"]}, {"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["get", "patch"]}]`
	for _, size := range []struct {
		name  string
		width int
	}{{"wide", 1200}, {"narrow", 560}} {
		m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"notes": notes("1.0.0", danger, nil), "broken": {"manifest.json": "{"}})
		theirs, err := plugin.Own("notes")
		testza.AssertNoError(t, err)
		r := open(t, m, size.width, 760)
		u := sit(t, r.w)
		u.client = r
		u.toPlugins()
		u.click("button", "What notes may do")
		for _, theme := range []string{"dark", "light"} {
			r.shot("plugins-"+size.name+"-"+theme, 1)
			u.desk.openFrom = notes("2.0.0", danger+`, "logs": true`, nil).write(t, t.TempDir())
			u.click("button", "Install a plugin from a file")
			u.hasRead("Agree and upgrade")
			r.shot("plugins-question-"+size.name+"-"+theme, 1)
			u.press("Escape")
			r.w.SetTheme(look.ThemeLight)
			u.settle()
		}
		theirs.Release()
		r.close()
	}
}
