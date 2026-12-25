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
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// tuned is a plugin with settings, a secret one among them, and a form for
// ConfigMaps.
var tuned = pluginFiles{
	"manifest.json": `{"schemaVersion": 1, "name": "tuned", "version": "1.0.0", "displayName": "Tuned", "minHostVersion": "0.1.0",
		"permissions": {"storage": true, "resources": [{"group": "", "version": "v1", "resource": "configmaps", "verbs": ["create"]}]},
		"extensions": {"ui": ["ui/"], "settings": {"schema": {"type": "object", "properties": {
			"unit": {"type": "string", "enum": ["GiB", "MiB"], "default": "GiB"},
			"every": {"type": "integer", "maximum": 60}, "token": {"type": "string"}}}}}}`,
	"ui/settings.yaml": `schema: ui/1.0
slot: settings
id: main
label: Settings
blocks:
  - form:
      id: main
      inputs:
        - {id: unit, label: Unit, type: text}
        - {id: every, label: Every, type: number}
        - {id: token, label: Token, type: text, sensitive: true}
      submit: {label: Save, saveSettings: true}
`,
	"ui/create.yaml": `schema: ui/1.0
slot: createForm
id: note
label: A note
gvr: core.v1.configmaps
blocks:
  - form:
      id: note
      inputs:
        - {id: name, label: Name, type: text, required: true, default: "'maintenance'"}
      submit: {label: Create note, apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.name, 'namespace': 'ns-000'}}"}}
`,
}

func stored(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(xdg.DataHome, "klados", "plugins", name, "storage.json"))
	if os.IsNotExist(err) {
		return ""
	}
	testza.AssertNoError(t, err)
	return string(data)
}

// The settings of a plugin are its template, without a cluster, in what the plugin
// stored; config.json has nothing of them.
func TestSettings_OfAPlugin(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"tuned": tuned, "kit": kit})
	desktop(t, `{"schemaVersion":1}`)
	u := start(t, m)
	u.toPlugins()
	u.click("button", "Settings of tuned")
	u.sees("heading", "Tuned")
	u.sees("text", "GiB")
	u.sees("item", "Tuned")
	u.misses("item", "Kit")
	u.press("Right")
	u.goTo("textbox", "Every")
	u.types("90")
	u.press("Ctrl+Enter")
	u.until("what the schema has against it", func() bool { return strings.Contains(u.outline(), "The plugin's settings do not allow this") })
	testza.AssertEqual(t, "", stored(t, "tuned"))

	// It is there again after a look at something else, and nothing is lost unasked.
	u.click("item", "General")
	u.sees("group", "Colours")
	u.click("item", "Tuned")
	u.sees("text", "90")
	u.press("Ctrl+Q")
	u.sees("dialog", "Discard what you entered?")
	u.click("button", "Keep editing")
	u.sees("heading", "Tuned")

	u.goTo("textbox", "Every")
	u.press("Ctrl+A", "Backspace")
	u.types("30")
	u.goTo("textbox", "Token")
	u.types("hidden-one")
	u.press("Ctrl+Enter")
	u.until("the settings to be stored", func() bool { return strings.Contains(stored(t, "tuned"), "hidden-one") })
	testza.AssertTrue(t, strings.Contains(stored(t, "tuned"), "30"), stored(t, "tuned"))
	u.until("the form to be saved", func() bool { return !u.client.added.settings.list[0].p.Typed() })

	u.click("textbox", "Search all settings")
	u.types("tuned")
	u.sees("group", "Plugin Tuned")
	u.click("button", "Settings of the plugin Tuned")
	u.sees("text", "30")
	testza.AssertFalse(t, strings.Contains(u.outline(), "hidden-one"))
}

// While another klados owns the plugin its settings are read here, and changed once
// that one is gone.
func TestSettings_OfAPluginThatAnotherKladosHas(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"tuned": tuned})
	owner, err := plugin.Own("tuned")
	testza.AssertNoError(t, err)
	u := start(t, m)
	u.press("Ctrl+,")
	u.click("item", "Tuned")
	const elsewhere = "Another klados on this computer has this plugin open, and keeps its settings…"
	u.sees("group", elsewhere)
	u.goTo("textbox", "Every")
	u.types("30")
	u.press("Ctrl+Enter")
	u.until("the refusal", func() bool { return strings.Contains(u.outline(), "only that one changes what the plugin stored") })
	testza.AssertEqual(t, "", stored(t, "tuned"))
	u.client.shot("plugin-settings-second", 1)
	owner.Release()
	u.misses("group", elsewhere)
	u.goTo("textbox", "Every")
	u.press("Ctrl+A", "Backspace")
	u.types("31")
	u.until("the settings to be stored", func() bool {
		u.press("Ctrl+Enter") // which is refused while the plugin is loaded anew
		return strings.Contains(stored(t, "tuned"), "31")
	})
}

func TestCreate_HasTheFormsOfThePlugins(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"tuned": tuned})
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	testza.AssertLen(t, u.client.createForms("core.v1.pods"), 0)
	u.until("the plugin", func() bool { return len(u.client.createForms("core.v1.configmaps")) == 1 })
	for _, k := range u.client.sh.Snapshot().Kinds {
		if k.GVR == "core.v1.configmaps" {
			u.client.openDraft(u.w, true, k)
		}
	}
	u.sees("button", "Template ConfigMap") // which moves the others
	u.click("button", "A note, a form of the plugin tuned")
	form := func() bool { u.look(); return strings.Contains(u.manifest(), "name: maintenance") }
	u.until("the YAML of the form", form)
	f := u.client.draft
	f.m.Use(0) // the template of the kind may come later
	f.changed(u.w)
	testza.AssertTrue(t, form())
}

func TestShots_PluginSettings(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"tuned": tuned, "kit": kit})
	settings(t, `{"schemaVersion":1,"theme":"light","fontSize":24}`)
	u := start(t, m)
	u.press("Ctrl+,")
	u.click("item", "Tuned")
	u.sees("text", "GiB")
	u.client.shot("plugin-settings-light-150", 1)
	u.toPlugins()
	u.client.shot("plugins-light-150", 1)
	u.click("button", "Go back")
	u.press("Alt+Home")
	u.click("item", "prod")
	u.sees("group", "Kit notice")
	u.client.shot("plugins-around-list-150", 1)
}

// schemed is a plugin that has only a schema for its settings.
var schemed = pluginFiles{
	"manifest.json": `{"schemaVersion": 1, "name": "asked", "version": "1.0.0", "displayName": "Asked", "minHostVersion": "0.1.0", "permissions": {"storage": true},
		"extensions": {"settings": {"schema": {"type": "object", "required": ["url", "token"], "properties": {
			"url": {"type": "string", "title": "Address", "description": "Where it asks."},
			"token": {"type": "string", "minLength": 3, "title": "Token"},
			"every": {"type": "integer", "minimum": 5, "maximum": 60, "default": 30, "title": "Every"},
			"loud": {"type": "boolean", "title": "Loud"}, "colour": {"type": "string", "format": "color"},
			"unit": {"type": "string", "enum": ["GiB", "MiB"], "default": "GiB", "title": "Unit"}}}}}}`,
}

// The settings of a plugin without a template are a form made of their schema.
func TestSettings_OfAPluginWithASchema(t *testing.T) {
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"asked": schemed})
	u := start(t, m)
	u.toPlugins()
	u.click("button", "Settings of asked")
	u.sees("heading", "Asked")
	u.sees("group", "Address")
	u.sees("textbox", "colour")

	u.click("textbox", "Address")
	u.types("http://one")
	u.sees("group", "Not saved: The plugin's settings do not allow this: token: This field is required.")
	testza.AssertEqual(t, "", stored(t, "asked"), "it lacks the token")
	u.press("Ctrl+Q")
	u.sees("dialog", "Discard what you entered?")
	u.click("button", "Keep editing")
	u.click("textbox", "Token")
	u.types("abc")
	u.misses("group", "Not saved…")
	u.click("button", "Loud: On")
	u.click("button", "Unit: MiB")
	u.click("button", "Every: more")
	u.until("what is stored", func() bool {
		return strings.Contains(stored(t, "asked"), `{\"every\":31,\"loud\":true,\"token\":\"abc\",\"unit\":\"MiB\",\"url\":\"http://one\"}`)
	})
	u.click("textbox", "Every")
	u.press("Ctrl+A")
	u.types("9")
	u.until("a 9 is stored", func() bool { return strings.Contains(stored(t, "asked"), `{\"every\":9,`) })
	u.types("9")
	u.sees("text", "It is at most 60")
	testza.AssertNotContains(t, stored(t, "asked"), "99")

	u.press("Escape", "Escape")
	u.press("Ctrl+,")
	u.click("item", "Asked")
	u.sees("text", "9")
}

func TestScreensOfASchema(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"asked": schemed})
			settings(t, `{"theme":"`+theme+`"}`)
			u := start(t, m)
			u.toPlugins()
			u.click("button", "Settings of asked")
			u.click("textbox", "Address")
			u.types("http://one")
			u.sees("group", "Not saved…")
			u.client.shot("schema-"+theme, 1)
		})
	}
}
