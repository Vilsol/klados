package editor

import (
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
	"github.com/Vilsol/klados/spikes/nativeui/editor/yamlsyn"
)

// Severity of a diagnostic.
type Severity int

// Severities, most severe first.
const (
	SevError Severity = iota
	SevWarning
	SevInfo
)

func (s Severity) String() string { return [...]string{"error", "warning", "info"}[s] }

// Diagnostic is a problem in a range of the text: a YAML syntax error or a
// schema violation.
type Diagnostic struct {
	From, To int
	Severity Severity
	Message  string
}

// Session is everything one editor instance shows, kept in step: the
// document, its highlighter, the viewport, the search bar's state and the
// diagnostics. A widget owns one Session and maps input and drawing onto
// it; all of it is toolkit-agnostic and tested without a window.
type Session struct {
	Doc    *Doc
	HL     *yamlsyn.Highlighter
	View   Viewport
	Search Search
	// Diags are sorted by From; edits shift them until the next
	// validation replaces them.
	Diags []Diagnostic
}

// NewSession opens text in a new session.
func NewSession(s string) *Session {
	ss := &Session{Doc: NewDoc(s)}
	ss.HL = yamlsyn.NewHighlighter(ss.Doc.Text())
	ss.Doc.Observe(func(old, new text.Rope, c Change) {
		if c.From == 0 && c.OldTo == old.Len() && c.NewTo == new.Len() && old.Len() > 0 {
			ss.HL.Reset(new) // a whole new text: nothing to keep
		} else {
			ss.HL.Edit(old, new, c.From, c.OldTo, c.NewTo)
		}
		ss.Diags = shiftDiags(ss.Diags, c)
	})
	return ss
}

func shiftDiags(ds []Diagnostic, c Change) []Diagnostic {
	if len(ds) == 0 {
		return ds
	}
	out := make([]Diagnostic, 0, len(ds))
	delta := c.Delta()
	for _, d := range ds {
		switch {
		case d.To <= c.From:
		case d.From >= c.OldTo:
			d.From += delta
			d.To += delta
		default:
			d.From = min(d.From, c.From)
			d.To = max(d.From, min(d.To+delta, c.NewTo))
		}
		out = append(out, d)
	}
	return out
}

// RevealPrimary scrolls so the primary caret is visible.
func (s *Session) RevealPrimary() {
	h := s.Doc.Primary().Head
	r := s.Doc.Text()
	line := r.LineOf(h)
	start := r.LineStart(line)
	s.View.Reveal(line, r.Line(line), h-start, s.Doc.Tab)
}

// DiagsOnLine returns the diagnostics touching line.
func (s *Session) DiagsOnLine(line int) []Diagnostic {
	r := s.Doc.Text()
	a, b := r.LineStart(line), r.LineEnd(line)
	var out []Diagnostic
	for _, d := range s.Diags {
		if d.From <= b && d.To >= a {
			out = append(out, d)
		}
		if d.From > b {
			break
		}
	}
	return out
}
