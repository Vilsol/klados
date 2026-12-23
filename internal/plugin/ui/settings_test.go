package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/types"
)

const settingsTemplate = `schema: ui/1.0
slot: settings
id: main
label: Settings
blocks:
  - form:
      id: main
      inputs:
        - {id: unit, label: Unit, type: select, options: [GiB, MiB]}
        - {id: every, label: Every, type: number, min: 1, max: 60, default: "5"}
        - {id: useToken, label: Use a token, type: toggle}
        - {id: token, label: Token, type: text, sensitive: true, required: true, placeholder: abc, when: input.useToken}
      submit: {label: Save, saveSettings: true}
`

func pluginDir(t testing.TB, templates map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	testza.AssertNoError(t, os.Mkdir(filepath.Join(dir, "ui"), 0o750))
	for name, body := range templates {
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", name), []byte(body), 0o600))
	}
	return dir
}

func settingsSet(t testing.TB, files map[string]string) *Set {
	t.Helper()
	m := &types.ManifestV1Json{Name: "p", Permissions: &types.Permissions{Storage: new(true)}, Extensions: &types.Extensions{Ui: []string{"ui/"}}}
	return Load(Input{Dir: pluginDir(t, files), Manifest: m, OwnKey: "p"})
}

func formOf(t *testing.T, tm *Template, b *Bindings) map[string]*FormInput {
	t.Helper()
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, StatusOK, r.Status, r.Message)
	assertValidModel(t, r.JSON)
	out := map[string]*FormInput{}
	for _, in := range r.Model.Blocks[0].Inputs {
		out[in.ID] = in
	}
	return out
}

// A settings form begins with what is saved, else with what the schema says, else
// with the template's own default. Of a secret setting it only says that there is
// one.
func TestSettingsForm(t *testing.T) {
	set := settingsSet(t, map[string]string{"s.yaml": settingsTemplate})
	testza.AssertLen(t, set.Problems, 0)
	testza.AssertEqual(t, []string{"token"}, set.SecretSettings())
	tm := set.Template("settings", "main")
	b := &Bindings{Host: Host{Now: fixedNow, Plugin: "p"}}
	in := formOf(t, tm, b)
	testza.AssertNil(t, in["unit"].Value)
	testza.AssertEqual(t, int64(5), in["every"].Value)
	testza.AssertNil(t, in["token"])

	b.Host.SettingDefaults = map[string]any{"unit": "MiB", "every": 10.0, "useToken": true}
	in = formOf(t, tm, b)
	testza.AssertEqual(t, []any{"MiB", int64(10), true}, []any{in["unit"].Value, in["every"].Value, in["useToken"].Value})
	testza.AssertEqual(t, []any{"abc", true, "This field is needed."}, []any{in["token"].Placeholder, in["token"].Required, in["token"].Error})

	b.Host.Settings = map[string]any{"unit": "GiB", "every": "often"}
	b.Host.SecretsSaved = []string{"token"}
	in = formOf(t, tm, b)
	testza.AssertEqual(t, []any{"GiB", int64(10)}, []any{in["unit"].Value, in["every"].Value}, "a value of another type is not taken")
	testza.AssertEqual(t, []any{"Saved. Type to replace it.", false, ""}, []any{in["token"].Placeholder, in["token"].Required, in["token"].Error})

	b.Forms = map[string]FormValues{"main": {Rev: 1, Values: map[string]any{"unit": "MiB", "token": "s3cret"}}}
	in = formOf(t, tm, b)
	testza.AssertEqual(t, []any{"MiB", nil}, []any{in["unit"].Value, in["token"].Value})
}

const createTemplate = `schema: ui/1.0
slot: createForm
id: map
label: From a form
gvr: core.v1.configmaps
blocks:
  - form:
      id: map
      inputs:
        - {id: name, label: Name, type: text, required: true, default: "'settings'"}
        - {id: key, label: Key, type: text, sensitive: true}
      submit:
        label: Create
        apply:
          object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.name}, 'data': {'plain': 'yes: no'}}"
`

// The model of a createForm has the object that its inputs come to, as YAML, and
// nothing of what was typed as sensitive.
func TestCreateFormDraft(t *testing.T) {
	set := func(body string) *Set {
		m := &types.ManifestV1Json{Name: "p", Permissions: &types.Permissions{Resources: []types.ResourcePermission{{Version: "v1", Resource: "configmaps", Verbs: []types.ResourcePermissionVerbsElem{"create"}}}}, Extensions: &types.Extensions{Ui: []string{"ui/"}}}
		return Load(Input{Dir: pluginDir(t, map[string]string{"c.yaml": body}), Manifest: m, OwnKey: "p"})
	}
	draft := func(body string, values map[string]any) *Draft {
		s := set(body)
		testza.AssertLen(t, s.Problems, 0)
		b := &Bindings{Host: Host{Now: fixedNow, Plugin: "p", GVR: "core.v1.configmaps"}}
		if values != nil {
			b.Forms = map[string]FormValues{"map": {Rev: 3, Values: values}}
		}
		r := Evaluate(context.Background(), s.Template("createForm", "map"), b)
		testza.AssertEqual(t, StatusOK, r.Status, r.Message)
		assertValidModel(t, r.JSON)
		testza.AssertNotContains(t, string(r.JSON), "s3cret")
		return r.Model.Draft
	}
	const yaml = "apiVersion: v1\ndata:\n  plain: 'yes: no'\nkind: ConfigMap\nmetadata:\n  name: "
	testza.AssertEqual(t, &Draft{GVR: "core.v1.configmaps", YAML: yaml + "settings\n"}, draft(createTemplate, nil))
	testza.AssertEqual(t, &Draft{GVR: "core.v1.configmaps", Rev: 3, YAML: yaml + "web\n"}, draft(createTemplate, map[string]any{"name": "web"}))
	secret := strings.Replace(createTemplate, "'yes: no'", "input.key", 1)
	testza.AssertEqual(t, &Draft{GVR: "core.v1.configmaps", Rev: 3, Masked: true, YAML: strings.Replace(yaml, "'yes: no'", "•••", 1) + "settings\n"}, draft(secret, map[string]any{"key": "s3cret"}))
	broken := strings.Replace(createTemplate, "'yes: no'", "string(1 / size(input.name))", 1)
	testza.AssertContains(t, draft(broken, map[string]any{"name": ""}).Error, "division by zero")
	large := strings.Replace(createTemplate, "'yes: no'", "lists.range(3000).map(i, input.name).join('')", 1)
	testza.AssertContains(t, draft(large, map[string]any{"name": strings.Repeat("x", 900)}).Error, "too large")

	other := set(strings.Replace(createTemplate, "gvr: core.v1.configmaps", "gvr: core.v1.secrets", 1))
	testza.AssertLen(t, other.Templates, 0)
	testza.AssertContains(t, other.Problems[0].Message, "a createForm for core.v1.secrets makes a core.v1.configmaps")
}
