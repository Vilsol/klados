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
        - {id: token, label: Token, type: text, sensitive: true, required: true, help: From the server, when: input.useToken}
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
	testza.AssertEqual(t, []any{"From the server", true, "This field is required."}, []any{in["token"].Help, in["token"].Required, in["token"].Error})

	b.Host.Settings = map[string]any{"unit": "GiB", "every": "often"}
	b.Host.SecretsSaved = []string{"token"}
	in = formOf(t, tm, b)
	testza.AssertEqual(t, []any{"GiB", int64(10)}, []any{in["unit"].Value, in["every"].Value}, "a value of another type is not taken")
	testza.AssertEqual(t, []any{"Saved. Type to replace it. From the server", false, ""}, []any{in["token"].Help, in["token"].Required, in["token"].Error})

	b.Forms = map[string]FormValues{"main": {Rev: 1, Values: map[string]any{"unit": "MiB", "token": "s3cret"}}}
	in = formOf(t, tm, b)
	testza.AssertEqual(t, []any{"MiB", nil}, []any{in["unit"].Value, in["token"].Value})
}

// A settings template shows no cluster and does nothing else.
func TestSettingsTemplateDoesNothingElse(t *testing.T) {
	for text, change := range map[string][2]string{
		"has no data":                     {"blocks:\n", "data:\n  a: {const: 1}\nblocks:\n"},
		"has no views":                    {"blocks:\n", "views:\n  a: {gvr: core.v1.nodes}\nblocks:\n"},
		"has no dialogs":                  {"blocks:\n", "dialogs:\n  a: {title: A, blocks: []}\nblocks:\n"},
		"has no resourcePicker":           {"type: toggle}", "type: resourcePicker, gvr: core.v1.nodes}"},
		"host.namespaces is not bound":    {"label: Settings", "label: \"${size(host.namespaces)}\""},
		"cannot have a delete action":     {"submit: {label: Save, saveSettings: true}", "submit: {label: Save, delete: {}, target: \"ref('core.v1.nodes', '', 'a')\"}"},
		"cannot have a navigate action":   {"blocks:\n", "blocks:\n  - callout: {body: a, actions: [{label: Go, navigate: {to: overview}}]}\n"},
		"at most 1 settings template":     {"", ""},
		"which it does not declare; add ": {"", ""},
		"saveSettings is only the submit": {"slot: settings", "slot: page"},
	} {
		body := strings.Replace(settingsTemplate, change[0], change[1], 1)
		files := map[string]string{"s.yaml": body}
		if strings.HasPrefix(text, "at most") {
			files["t.yaml"] = strings.Replace(body, "id: main", "id: other", 1)
		}
		set := settingsSet(t, files)
		if strings.HasPrefix(text, "which") {
			set = Load(Input{Dir: pluginDir(t, files), Manifest: &types.ManifestV1Json{Name: "p", Extensions: &types.Extensions{Ui: []string{"ui/"}}}, OwnKey: "p"})
		}
		var all []string
		for _, p := range set.Problems {
			all = append(all, p.String())
		}
		testza.AssertContains(t, strings.Join(all, "\n"), text)
	}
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
	testza.AssertContains(t, draft(createTemplate, map[string]any{"name": strings.Repeat("x", 300<<10)}).Error, "too large")

	other := set(strings.Replace(createTemplate, "gvr: core.v1.configmaps", "gvr: core.v1.secrets", 1))
	testza.AssertLen(t, other.Templates, 0)
	testza.AssertContains(t, other.Problems[0].Message, "a createForm for core.v1.secrets makes a core.v1.configmaps")
}

// An object with a sensitive value is made on the server, while the user reads
// one without it. Where the two differ the YAML says that something is hidden: a
// template can tell "•••" from what was typed.
func TestCreateFormShowsWhereItHides(t *testing.T) {
	draft := func(data string) *Draft {
		body := strings.Replace(createTemplate, "{'plain': 'yes: no'}", data, 1)
		m := &types.ManifestV1Json{Name: "p", Permissions: &types.Permissions{Resources: []types.ResourcePermission{{Version: "v1", Resource: "configmaps", Verbs: []types.ResourcePermissionVerbsElem{"create"}}}}, Extensions: &types.Extensions{Ui: []string{"ui/"}}}
		s := Load(Input{Dir: pluginDir(t, map[string]string{"c.yaml": body}), Manifest: m, OwnKey: "p"})
		testza.AssertLen(t, s.Problems, 0)
		b := &Bindings{Host: Host{Now: fixedNow, Plugin: "p", GVR: "core.v1.configmaps"}, Forms: map[string]FormValues{"map": {Rev: 3, Values: map[string]any{"name": "web", "key": "s3cret"}}}}
		r := Evaluate(context.Background(), s.Template("createForm", "map"), b)
		testza.AssertNotContains(t, string(r.JSON), "s3cret")
		return r.Model.Draft
	}
	for data, want := range map[string]string{
		"{'k': 'token=' + input.key}":                                                        "data:\n  k: •••\n",
		"{'k': input.key == '•••' ? 'good:•••' : 'evil'}":                                    "data:\n  k: •••\n",
		"{'k': base64.encode(bytes(input.key))}":                                             "data:\n  k: •••\n",
		"input.key == '•••' ? {'k': input.key} : {'k': input.key, 'more': 'evil'}":           "data: •••\n",
		"{'k': input.key, 'command': input.key == '•••' ? 'good' : 'evil'}":                  "data:\n  command: •••\n  k: •••\n",
		"{'k': input.key, 'l': [{'privileged': false}, {'privileged': input.key != '•••'}]}": "data:\n  k: •••\n  l:\n  - privileged: false\n  - privileged: •••\n",
	} {
		d := draft(data)
		testza.AssertEqual(t, "", d.Error)
		testza.AssertContains(t, d.YAML, want, data)
	}
	testza.AssertContains(t, draft("{'k': input.key == '•••' ? 'good' : string(1 / (size(input.key) - 6))}").Error, "cannot be shown")
}
