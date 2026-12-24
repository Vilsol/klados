// Package prefs is the settings page of the native client without its drawing:
// what can be set (All), what holds and where that comes from, and what was typed
// that is no value yet.
//
// config.json is read and never written, as a desktop app that runs beside this
// client saves the whole file. What is changed here lies over it, value by value
// (config.Overlay): a value that nobody changed here is that of config.json, and
// what protects can only be made stricter.
package prefs

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// Scope is what a Setting can be set for.
type Scope int

const (
	Both Scope = iota
	Everywhere
	OneCluster
)

// Choice is one of the values of a Setting.
type Choice struct {
	Value       any
	Label, Help string
}

// Values gives the value that holds at a path, nil for none.
type Values func(path string) any

// Setting is a value of config.json that the user can change. It has Choices, or
// is typed.
type Setting struct {
	// Path is that of a config.Overlay.
	Path string
	// Page is where it is, and Words find it besides its texts.
	Page, Title, Help, Words string
	For                      Scope
	// Default is what holds if nothing is set.
	Default any
	Choices []Choice
	// Parse makes a value of what was typed, nil for nothing, or says what is
	// wrong with it.
	Parse func(text string) (any, error)
	Hint  string
	// Step is by how much Up and Down change a number, 0 for one of another kind.
	Step int
	// Swatches are colours to choose from.
	Swatches []string
	// Pick: it is the id of a context.
	Pick bool
	// When says whether it has a meaning now; nil is always.
	When func(Values) bool
}

// ID names it on the page.
func (s Setting) ID() string { return s.Page + ":" + s.Path }

// Store has the values: backend.Backend.
type Store interface {
	Setting(id cluster.ContextID, path string) config.Value
	SaveSetting(id cluster.ContextID, path string, value any) error
	ResetSetting(id cluster.ContextID, path string)
}

// Model is the page, for all contexts or for one.
type Model struct {
	// Of is the context, "" for all.
	Of cluster.ContextID
	// Query is what is searched for.
	Query string

	store   Store
	changed func()
	all     []Setting
	// typed is what is in a field and no value, by ID, and why has the reasons.
	typed, why map[string]string
}

// New is the page over a store. changed runs after a value is another one.
func New(store Store, changed func()) *Model {
	return &Model{store: store, changed: changed, all: All, typed: map[string]string{}, why: map[string]string{}}
}

// For shows the settings of a context, or, with "", those of all.
func (m *Model) For(id cluster.ContextID) {
	m.Of, m.typed, m.why = id, map[string]string{}, map[string]string{}
}

// Line is a Setting as it is now.
type Line struct {
	Setting
	// On is the index of the choice that holds, -1 for that of all contexts, and
	// Text what is in the field.
	On   int
	Text string
	// Else is what holds for all contexts, for a setting of one that has that, too.
	Else string
	// From says where the value comes from, and Back what it would be in
	// config.json, "" if it is that already.
	From, Back string
	// Locked is why it cannot be weakened, "" if it can.
	Locked string
	// Wrong is why Text is no value.
	Wrong string
}

// Lines are the settings of a page, or, while something is searched for, those of
// all pages that are found.
func (m *Model) Lines(page string) []Line {
	var out []Line
	for _, s := range m.all {
		if (m.Of == "" && s.For == OneCluster) || (m.Of != "" && s.For == Everywhere) || (s.When != nil && !s.When(m.value)) {
			continue
		}
		if m.Query == "" && s.Page != page || !Finds(m.Query, s.Page, s.Title, s.Help, s.Words, s.Path) {
			continue
		}
		out = append(out, m.line(s))
	}
	return out
}

// Finds says whether every word of a query is in one of the texts.
func Finds(query string, texts ...string) bool {
	all := strings.ToLower(strings.Join(texts, "\n"))
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(query)), func(w string) bool { return !strings.Contains(all, w) })
}

func (m *Model) value(path string) any { return decoded(m.store.Setting(m.Of, path).Now) }

func (m *Model) line(s Setting) Line {
	v := m.store.Setting(m.Of, s.Path)
	now, file := set(v.Now), set(v.File)
	l := Line{Setting: s, On: -1, From: "Klados’ own"}
	if s.Default == "" || s.Pick {
		l.From = "Not set"
	}
	if m.Of != "" {
		all := set(m.store.Setting("", s.Path).Now)
		if s.For == Both || s.Path == "readOnly" {
			l.Else, l.From = s.Says(or(all, s.Default)), "As for all clusters"
		}
	}
	switch {
	case v.Own:
		l.From = "Changed here"
		if l.Back = s.Says(file); file == nil {
			l.Back = "not set"
		}
	case file != nil && !reflect.DeepEqual(plain(file), plain(s.Default)):
		l.From = "From config.json"
	}
	if v.Locked {
		l.Locked = "config.json protects with this. Only the desktop app can switch it off"
	}
	if now == nil && l.Else == "" { // there is none for all that it could follow
		now = s.Default
	}
	if s.Choices != nil {
		l.On = slices.IndexFunc(s.Choices, func(c Choice) bool { return now != nil && reflect.DeepEqual(plain(c.Value), plain(now)) })
	} else {
		l.Text = Print(now)
	}
	if text, ok := m.typed[s.ID()]; ok {
		l.Text, l.Wrong = text, m.why[s.ID()]
	}
	return l
}

// Says is a value as the page names it.
func (s Setting) Says(v any) string {
	for _, c := range s.Choices {
		if reflect.DeepEqual(plain(c.Value), plain(v)) {
			return c.Label
		}
	}
	if text := Print(v); text != "" {
		return text
	}
	return "nothing"
}

// Choose takes a choice of a setting, -1 for that of all contexts.
func (m *Model) Choose(s Setting, i int) error {
	if i < 0 {
		return m.save(s, nil)
	}
	return m.save(s, s.Choices[i].Value)
}

// Type takes what is in the field of a setting, which holds as soon as it is a
// value.
func (m *Model) Type(s Setting, text string) {
	m.typed[s.ID()] = text
	v, err := any(nil), error(nil)
	if strings.TrimSpace(text) != "" || s.Pick {
		v, err = s.parse(text)
	}
	if err == nil {
		err = m.save(s, v)
	}
	if err != nil {
		m.why[s.ID()] = err.Error()
		return
	}
	delete(m.why, s.ID())
}

func (s Setting) parse(text string) (any, error) {
	if s.Parse == nil {
		return text, nil
	}
	return s.Parse(strings.TrimSpace(text))
}

// Step makes a number larger or smaller.
func (m *Model) Step(s Setting, by int) {
	n, err := strconv.Atoi(m.line(s).Text)
	if err != nil {
		n, _ = s.Default.(int)
	}
	if v := strconv.Itoa(n + by*s.Step); s.Step != 0 {
		if _, err := s.parse(v); err == nil {
			m.Type(s, v)
		}
	}
}

// Left forgets what is in a field and holds in another form ("16 " or an empty
// one), once the user is somewhere else. What is wrong stays, with the reason.
func (m *Model) Left(id string) {
	if m.why[id] == "" {
		delete(m.typed, id)
	}
}

// Reset goes back to what config.json has.
func (m *Model) Reset(s Setting) {
	delete(m.typed, s.ID())
	delete(m.why, s.ID())
	m.store.ResetSetting(m.Of, s.Path)
	m.changed()
}

func (m *Model) save(s Setting, v any) error {
	if m.Of == "" && set(m.store.Setting("", s.Path).File) == nil && reflect.DeepEqual(plain(v), plain(s.Default)) {
		v = nil // what holds anyway is no change
	}
	err := m.store.SaveSetting(m.Of, s.Path, v)
	if err == nil {
		m.changed()
	}
	return err
}

func decoded(text json.RawMessage) any {
	if text == nil {
		return nil
	}
	var v any
	if json.Unmarshal(text, &v) != nil {
		return nil
	}
	return v
}

// set is a value of config.json, nil also for one that is empty: that is what
// klados writes for nothing.
func set(text json.RawMessage) any {
	v := decoded(text)
	switch v := v.(type) {
	case string:
		if v == "" {
			return nil
		}
	case float64:
		if v == 0 {
			return nil
		}
	case []any:
		if len(v) == 0 {
			return nil
		}
	case map[string]any:
		if len(v) == 0 {
			return nil
		}
	}
	return v
}

func or(v, other any) any {
	if v == nil {
		return other
	}
	return v
}

// plain makes values of a list and of JSON the same.
func plain(v any) any {
	if n, ok := v.(int); ok {
		return float64(n)
	}
	if n, ok := v.(int64); ok {
		return float64(n)
	}
	return v
}

// Print is a value as it is typed.
func Print(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		if len(v) > 0 {
			if _, text := v[0].(string); !text {
				out, _ := json.Marshal(v)
				return string(out)
			}
		}
		var out []string
		for _, x := range v {
			out = append(out, Print(x))
		}
		return strings.Join(out, ", ")
	case map[string]any:
		if v["requests"] != nil || v["limits"] != nil {
			return printResources(v)
		}
		var out []string
		for _, k := range sorted(v) {
			out = append(out, k+"="+Print(v[k]))
		}
		return strings.Join(out, ", ")
	}
	return fmt.Sprint(v)
}
