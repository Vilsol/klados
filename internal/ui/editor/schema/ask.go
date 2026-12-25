package schema

import (
	"unicode/utf16"

	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// Question is what an editor of the web app asks (frontend/src/lib/yaml/help.ts): "lint",
// what is wrong with Text, or of the place between Text and Rest "complete", what can
// stand there, and "hover", what the field is.
type Question struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Rest string `json:"rest"`
}

// Answer has Marks, or Offers for the word that has Before and After around the place,
// or Says.
type Answer struct {
	Marks  []Mark              `json:"marks,omitempty"`
	Before string              `json:"before,omitempty"`
	After  string              `json:"after,omitempty"`
	Offers []editor.Completion `json:"offers,omitempty"`
	Says   string              `json:"says,omitempty"`
}

// Mark is a Diagnostic: its line, from 1, and in it the columns in UTF-16, as a browser
// counts them.
type Mark struct {
	Line    int    `json:"line"`
	From    int    `json:"from"`
	To      int    `json:"to"`
	Text    string `json:"text"`
	Warning bool   `json:"warning,omitempty"`
}

// Of answers it, for a text that has these.
func (q Question) Of(help editor.Completer, lint editor.Linter) (a Answer) {
	if q.Type == "lint" {
		found, _ := lint(q.Text)
		a.Marks = marks(q.Text, found)
		return a
	}
	all, at := q.Text+q.Rest, len(q.Text)
	s := editor.NewSession(all)
	if q.Type == "hover" {
		a.Says = help.Hover(s, at)
	} else if list := help.Complete(s, at); len(list.Items) > 0 {
		a.Before, a.After, a.Offers = all[list.From:at], all[at:list.To], list.Items
	}
	return a
}

func marks(t string, found []editor.Diagnostic) (out []Mark) {
	r := text.New(t)
	for _, d := range found {
		n, from := r.Pos(d.From)
		line := r.Line(n)
		units := func(col int) (n int) {
			for _, c := range line[:min(col, len(line))] {
				n += utf16.RuneLen(c)
			}
			return n
		}
		out = append(out, Mark{Line: n + 1, From: units(from), To: units(from + d.To - d.From), Text: d.Message, Warning: d.Severity == editor.SevWarning})
	}
	return out
}

// LintValue is the Linter of a text that is a value with that schema, of any type, and
// need not be an object.
func (s *Schema) LintValue(t string) ([]editor.Diagnostic, error) {
	docs, wrong := yamledit.CheckValue(t)
	return Validate(text.New(t), docs, wrong, func(string, string) *Schema { return s }), nil
}

// LintObject is the Linter of a text that is one object with that schema.
func (s *Schema) LintObject(t string) ([]editor.Diagnostic, error) {
	docs, wrong := yamledit.CheckOne(t)
	return Validate(text.New(t), docs, wrong, func(string, string) *Schema { return s }), nil
}
