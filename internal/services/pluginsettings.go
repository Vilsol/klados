package services

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

// settingsSlot is where a template is about the plugin's settings, and so about
// no cluster: its panel has no context.
const settingsSlot = "settings"

// settingsAction is what is left of checkAction for an action of that slot. It
// can change nothing but the settings.
func settingsAction(c *checkedAction) error {
	if c.mutates || c.effect.run == nil || !slices.Contains([]string{"saveSettings", "copy", "external"}, c.act.Kind) {
		return refusal(RefusedUnsupported, "a plugin's settings page cannot do that: %s", c.effect.what)
	}
	if !c.act.Form.OK() {
		return formRefusal(c.act.Form)
	}
	return nil
}

func saveSettings(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	return ActionOutcome{Did: "Saved the settings of " + pluginLabel(c.manifest)}, s.mergePluginSettings(c.plugin, c.act.Form.Values, secretSettings(c.shown.Template))
}

func secretSettings(t *ui.Template) []string {
	return (&ui.Set{Templates: []*ui.Template{t}}).SecretSettings()
}

// mergePluginSettings puts what a form has into the settings. A setting whose
// input is hidden goes; one that the form has no input for stays, and so does a
// secret one that the user left empty, as the form does not show what is saved.
func (s *PluginService) mergePluginSettings(name string, values map[string]any, secret []string) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	raw, err := s.GetPluginSettings(name)
	if err != nil {
		return err
	}
	settings := map[string]any{}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&settings); err != nil || settings == nil {
		return refusal(RefusedInput, "the settings that are saved are no JSON object, so nothing was changed")
	}
	for id, v := range values {
		switch {
		case v == nil:
			delete(settings, id)
		case v == "" && slices.Contains(secret, id):
		default:
			settings[id] = v
		}
	}
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	err = s.SetPluginSettings(name, string(b))
	if invalid, ok := errors.AsType[*jsonschema.ValidationError](err); ok {
		return invalidSettings(invalid, values, secret)
	}
	return err
}

// SettingsRefusal is why SetPluginSettings did not store settings, in words for a
// user.
func SettingsRefusal(err error) error {
	if invalid, ok := errors.AsType[*jsonschema.ValidationError](err); ok {
		return invalidSettings(invalid, nil, nil)
	}
	return err
}

// invalidSettings says what the plugin's schema has against the settings, at the
// inputs that they came from. Of a secret one it says only that.
func invalidSettings(err *jsonschema.ValidationError, values map[string]any, secret []string) error {
	fields, rest := map[string]string{}, []string{}
	say := func(id, why string) {
		if slices.Contains(secret, id) {
			why = "This is not a value that the setting can have."
		}
		if _, ok := values[id]; ok {
			fields[id] = why
		} else {
			rest = append(rest, id+": "+why)
		}
	}
	english := message.NewPrinter(language.English)
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		for _, c := range e.Causes {
			walk(c)
		}
		switch missing, ok := e.ErrorKind.(*kind.Required); {
		case len(e.Causes) > 0:
		case ok && len(e.InstanceLocation) == 0:
			for _, id := range missing.Missing {
				say(id, "This field is required.")
			}
		case len(e.InstanceLocation) > 0:
			id, why := e.InstanceLocation[0], e.ErrorKind.LocalizedString(english)
			if _, ok := values[id]; ok {
				why = "The plugin's settings do not allow this: " + why
			}
			say(id, why)
		default:
			rest = append(rest, e.ErrorKind.LocalizedString(english))
		}
	}
	walk(err)
	msg := "The settings are not in order."
	if len(rest) > 0 {
		slices.Sort(rest)
		msg = "The plugin's settings do not allow this: " + strings.Join(rest, "; ")
	}
	return &ActionRefusal{Code: RefusedInput, Message: msg, Fields: fields}
}

// ShownSettings are the settings of a plugin as its templates may read them:
// without the secret ones, of which only the names come back.
func (s *PluginService) ShownSettings(name string, set *ui.Set) (settings map[string]any, secrets []string) {
	raw, err := s.GetPluginSettings(name)
	if err != nil || json.Unmarshal([]byte(raw), &settings) != nil {
		return nil, nil
	}
	for _, id := range set.SecretSettings() {
		if v, ok := settings[id]; ok && v != nil && v != "" {
			secrets = append(secrets, id)
		}
		delete(settings, id)
	}
	return settings, secrets
}

// PluginSettingsForUser is GetPluginSettings for a frontend, without the secret
// settings.
func (s *PluginService) PluginSettingsForUser(name string) (string, error) {
	if s.registry == nil {
		return s.GetPluginSettings(name)
	}
	lp := s.registry.GetLoadedPlugin(name)
	if lp == nil || len(lp.UI.SecretSettings()) == 0 {
		return s.GetPluginSettings(name)
	}
	settings, _ := s.ShownSettings(name, lp.UI)
	b, err := json.Marshal(settings)
	return string(b), err
}

// SettingDefaults are those that the plugin's schema has for its settings.
func SettingDefaults(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	out := map[string]any{}
	for id, p := range properties {
		if p, ok := p.(map[string]any); ok && p["default"] != nil {
			out[id] = p["default"]
		}
	}
	return out
}
