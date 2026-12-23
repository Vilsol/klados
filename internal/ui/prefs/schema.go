package prefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// Schema is the form for the settings of a plugin that has a JSON schema for them
// and no template, as the web app makes one of it (SchemaForm.svelte): a field for
// each property. A change is stored at once, with all the others, and one after the
// other. The plugin's schema decides whether it is: until then what was changed is
// here alone, as one property may need another one.
type Schema struct {
	*Model
	// Wrong is why what is on the page is not stored, "" if it is.
	Wrong string

	values map[string]any
	// needs are the values of properties that must be there.
	needs          map[string]any
	save           func(values string, done func(error))
	sending, again bool
}

type property struct {
	Type, Title, Description, Format string
	Default                          any
	Enum                             []any
	Minimum, Maximum                 *float64
	Items                            struct{ Type string }
}

// NewSchema is the page of that name, over what is stored.
func NewSchema(page, schema, stored string, save func(values string, done func(error)), changed func()) (*Schema, error) {
	var of struct {
		Properties map[string]property
		Required   []string
	}
	if err := json.Unmarshal([]byte(schema), &of); err != nil {
		return nil, fmt.Errorf("the schema of its settings cannot be read: %w", err)
	}
	s := &Schema{values: map[string]any{}, needs: map[string]any{}, save: save}
	if err := json.Unmarshal([]byte(stored), &s.values); err != nil || s.values == nil {
		return nil, errors.New("what the plugin stored are no settings")
	}
	s.Model = New(s, changed)
	s.all = nil
	for _, key := range slices.Sorted(maps.Keys(of.Properties)) {
		p := of.Properties[key].setting(page, key)
		if slices.Contains(of.Required, key) && p.Default != nil {
			s.needs[key] = p.Default
		}
		s.all = append(s.all, p)
	}
	return s, nil
}

func (p property) setting(page, key string) Setting {
	s := Setting{Path: key, Page: page, Title: p.Title, Help: p.Description, Default: p.Default}
	if p.Title == "" {
		s.Title = key
	}
	switch {
	case p.Type == "boolean":
		if s.Choices = onOff; s.Default == nil {
			s.Default = false
		}
	case p.Enum != nil:
		for _, v := range p.Enum {
			s.Choices = append(s.Choices, Choice{Value: v, Label: Print(v)})
		}
	case p.Type == "integer":
		s.Parse, s.Step = p.number(func(text string) (any, float64, error) {
			n, err := strconv.Atoi(text)
			return n, float64(n), err
		}, "whole number"), 1
	case p.Type == "number":
		s.Parse = p.number(func(text string) (any, float64, error) {
			n, err := strconv.ParseFloat(text, 64)
			return n, n, err
		}, "number")
	case p.Type == "string" && p.Format == "color":
		s.Parse, s.Hint = color, "#2563eb"
	case p.Type == "array" && p.Items.Type == "string":
		s.Parse = func(text string) (any, error) { return split(text), nil }
		s.Hint = "One, or several with a comma between them"
	case p.Type == "array" || p.Type == "object":
		s.Parse = func(string) (any, error) {
			return nil, errors.New("Klados has no field for this. The plugin needs a form of its own")
		}
	}
	return s
}

func (p property) number(parse func(string) (any, float64, error), what string) func(string) (any, error) {
	return func(text string) (any, error) {
		v, n, err := parse(text)
		switch {
		case err != nil:
			return nil, fmt.Errorf("That is no %s", what)
		case p.Minimum != nil && n < *p.Minimum:
			return nil, fmt.Errorf("It is at least %s", Print(*p.Minimum))
		case p.Maximum != nil && n > *p.Maximum:
			return nil, fmt.Errorf("It is at most %s", Print(*p.Maximum))
		}
		return v, nil
	}
}

// Setting, SaveSetting and ResetSetting are the Store of the Model.
func (s *Schema) Setting(_ cluster.ContextID, path string) config.Value {
	v, ok := s.values[path]
	if !ok {
		return config.Value{}
	}
	text, _ := json.Marshal(v)
	return config.Value{Now: text}
}

func (s *Schema) SaveSetting(id cluster.ContextID, path string, value any) error {
	if value == nil {
		s.ResetSetting(id, path)
		return nil
	}
	s.values[path] = value
	s.send()
	return nil
}

func (s *Schema) ResetSetting(_ cluster.ContextID, path string) {
	delete(s.values, path)
	s.send()
}

func (s *Schema) send() {
	if s.sending {
		s.again = true
		return
	}
	all := maps.Clone(s.needs)
	maps.Copy(all, s.values)
	text, err := json.Marshal(all)
	if err != nil {
		s.Wrong = err.Error()
		return
	}
	s.sending = true
	s.save(string(text), func(err error) {
		if s.sending = false; s.again {
			s.again = false
			s.send()
			return
		}
		if s.Wrong = ""; err != nil {
			s.Wrong = err.Error()
		}
		s.changed()
	})
}
