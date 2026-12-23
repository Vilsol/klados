package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const settingsManifest = `{"schemaVersion": 1, "name": "tuned", "version": "1.0.0", "displayName": "Tuned", "minHostVersion": "0.1.0",
	"permissions": {"storage": true},
	"extensions": {"ui": ["ui/"], "settings": {"schema": {"type": "object", "required": ["unit"], "properties": {
		"unit": {"type": "string", "enum": ["GiB", "MiB"], "default": "GiB"},
		"every": {"type": "integer", "maximum": 60},
		"token": {"type": "string", "pattern": "^tok-"}}}}}}`

const settingsForm = `schema: ui/1.0
slot: settings
id: main
label: Settings
blocks:
  - text: "The token is ${string(host.settings.?token.orValue('hidden'))}"
  - form:
      id: main
      inputs:
        - {id: unit, label: Unit, type: text}
        - {id: every, label: Every, type: number}
        - {id: useToken, label: Use a token, type: toggle, default: "true"}
        - {id: token, label: Token, type: text, sensitive: true, when: input.useToken}
      submit: {label: Save, saveSettings: true}
`

// A plugin's settings form is about no cluster: it opens without one, begins with
// what is saved, and is saved through the plugin's schema, with what that has
// against it at the field. A secret setting never comes back.
func TestSettingsPanelEndToEnd(t *testing.T) {
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "none"))
	xdg.Reload()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "tuned")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(settingsManifest), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "settings.yaml"), []byte(settingsForm), 0o600))

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)

	req := realtime.PanelRequest{Plugin: "tuned", Slot: "settings", TemplateID: "main", Caps: realtime.RendererCaps{Model: "model/1.0"}}
	other := req
	other.Context = "k0000000000"
	_, err = deps.Panels.Open(ctx, other, func() {})
	testza.AssertContains(t, err.Error(), "is about no cluster")
	view := localPanel(ctx, t, deps.Panels, req)
	st := view.until(realtime.PanelLive, `"value":"GiB"`)

	rev, clicks := uint32(0), 0
	save := func(values map[string]any, input string) (res services.ActionResult) {
		t.Helper()
		rev++
		view.input(realtime.PanelInput{Form: "main", Rev: rev, Values: values})
		st = view.until(realtime.PanelLive, fmt.Sprintf(`"inputRev":%d`, rev))
		// A second click right after the first is no other one.
		realtimetest.Eventually(t, "it is no double click", func() bool {
			clicks++
			res = deps.Plugin.RunAction(ctx, services.ActionRequest{
				Invocation: fmt.Sprintf("settings-invocation-%d", clicks), Plugin: "tuned", Slot: "settings", Template: "main", Revision: st.Revision, Action: "1:submit:save", Input: []byte(input),
			})
			return res.Refusal != services.RefusedBusy
		})
		return res
	}
	saved := func() string {
		t.Helper()
		s, err := deps.Plugin.GetPluginSettings("tuned")
		testza.AssertNoError(t, err)
		return s
	}

	res := save(map[string]any{"unit": "TiB", "every": int64(99), "useToken": true, "token": "s3cret"}, `{"unit":"TiB","every":99,"useToken":true,"token":"s3cret"}`)
	testza.AssertEqual(t, services.RefusedInput, res.Refusal, res.Message)
	testza.AssertContains(t, res.FieldErrors["unit"], "must be one of 'GiB', 'MiB'")
	testza.AssertContains(t, res.FieldErrors["every"], "maximum")
	testza.AssertEqual(t, "This is not a value that the setting can have.", res.FieldErrors["token"])
	testza.AssertEqual(t, "{}", saved())

	testza.AssertNoError(t, deps.Plugin.SetPluginSettings("tuned", `{"unit":"GiB","kept":[1]}`))
	res = save(map[string]any{"unit": "MiB", "every": int64(5), "token": "tok-s3cret"}, `{"unit":"MiB","every":5,"useToken":true,"token":"tok-s3cret"}`)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Saved the settings of tuned (Tuned)", res.Success.Toast)
	testza.AssertEqual(t, `{"every":5,"kept":[1],"token":"tok-s3cret","unit":"MiB","useToken":true}`, saved())
	testza.AssertNotContains(t, string(view.last.Model), "s3cret")
	again := localPanel(ctx, t, deps.Panels, req).until(realtime.PanelLive, "Saved. Type to replace it.")
	testza.AssertContains(t, string(again.Model), "The token is hidden")
	testza.AssertNotContains(t, string(again.Model), "s3cret")
	shown, err := deps.Plugin.PluginSettingsForUser("tuned")
	testza.AssertNoError(t, err)
	testza.AssertNotContains(t, shown, "s3cret")

	// Left empty it stays; hidden it goes.
	res = save(map[string]any{"token": ""}, `{"unit":"GiB","every":5,"useToken":true,"token":""}`)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	testza.AssertContains(t, saved(), `"token":"tok-s3cret","unit":"GiB"`)
	res = save(map[string]any{"useToken": false}, `{"unit":"GiB","every":5,"useToken":false}`)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, `{"every":5,"kept":[1],"unit":"GiB","useToken":false}`, saved())
}
