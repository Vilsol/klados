package editor

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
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
	Rows   Rows
	View   Viewport
	Search Search
	// Diags are sorted by From; edits shift them until the next
	// validation replaces them.
	Diags []Diagnostic
	// Refused are problems that the linter does not know of: what a cluster
	// said about the text. They shift like Diags, and stay until the owner
	// takes them away.
	Refused []Diagnostic
	// LintErr is the linter's error for the current text (too large).
	LintErr error
	// LintTime is how long the last lint took.
	LintTime time.Duration

	linter  Linter
	lintMu  sync.Mutex
	lintGen uint64
	lintRes *lintResult

	shown *Shown // nil until somebody listens
}

// Linter checks a snapshot of the text; it runs on a goroutine, never on
// the UI thread.
type Linter func(text string) ([]Diagnostic, error)

type lintResult struct {
	gen, version uint64
	diags        []Diagnostic
	err          error
	took         time.Duration
}

// SetLinter installs (or with nil removes) the linter.
func (s *Session) SetLinter(l Linter) {
	s.linter = l
	s.Diags, s.LintErr = nil, nil
}

// Lint starts checking the current text in the background; notify runs
// (on the worker) when the result is ready for PollLint. A newer Lint
// supersedes an unfinished one.
func (s *Session) Lint(notify func()) {
	if s.linter == nil {
		return
	}
	s.lintMu.Lock()
	s.lintGen++
	gen := s.lintGen
	s.lintMu.Unlock()
	r, version, l := s.Doc.Text(), s.Doc.TextVersion(), s.linter
	go func() {
		start := time.Now()
		ds, err := caught.Do(context.Background(), "checking a text", func() ([]Diagnostic, error) { return l(r.String()) })
		res := &lintResult{gen: gen, version: version, diags: ds, err: err, took: time.Since(start)}
		s.lintMu.Lock()
		if gen == s.lintGen {
			s.lintRes = res
		}
		s.lintMu.Unlock()
		if notify != nil {
			notify()
		}
	}()
}

// PollLint applies a finished result when it is for the current text;
// it reports whether the diagnostics changed.
func (s *Session) PollLint() bool {
	s.lintMu.Lock()
	res := s.lintRes
	s.lintRes = nil
	s.lintMu.Unlock()
	if res == nil || res.version != s.Doc.TextVersion() {
		return false
	}
	s.Diags, s.LintErr, s.LintTime = res.diags, res.err, res.took
	return true
}

// NewSession opens text in a new session.
func NewSession(s string) *Session {
	ss := &Session{Doc: NewDoc(s)}
	ss.HL = yamlsyn.NewHighlighter(ss.Doc.Text())
	ss.Rows.reset(ss.Doc.Text(), ss.Doc.Tab)
	ss.Doc.Observe(func(old, new text.Rope, c Change) {
		if c.From == 0 && c.OldTo == old.Len() && c.NewTo == new.Len() && old.Len() > 0 {
			ss.HL.Reset(new) // a whole new text: nothing to keep
			ss.Rows.reset(new, ss.Doc.Tab)
		} else {
			ss.HL.Edit(old, new, c.From, c.OldTo, c.NewTo)
			ss.Rows.edit(old, new, c)
		}
		ss.Diags, ss.Refused = shiftDiags(ss.Diags, c), shiftDiags(ss.Refused, c)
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

// RevealPrimary scrolls so the primary caret is visible, and opens what is
// folded over it.
func (s *Session) RevealPrimary() {
	h := s.Doc.Primary().Head
	s.Show(h)
	row, r, i := s.locate(h)
	s.View.Reveal(row, r.String(), i, s.Doc.Tab)
}

// CenterPrimary scrolls so that the primary caret is in the middle, unless it
// shows already some rows away from the edges.
func (s *Session) CenterPrimary() {
	v := &s.View
	row, _ := s.Caret(s.Doc.Primary().Head)
	if y, near := v.LineY(row), 2*v.LineHeight; y < near || y+near > v.Height-near {
		v.ScrollY = (float64(row)+0.5)*float64(v.LineHeight) - float64(v.Height)/2
		v.Clamp(s.Rows.Count())
	}
}

// locate is the row that shows off, and off's place in it.
func (s *Session) locate(off int) (row int, r Row, i int) {
	line, col := s.Doc.Text().Pos(off)
	row = s.Rows.Of(line, col)
	r = s.Rows.At(row)
	if r.Line != line {
		return row, r, r.To - r.From // hidden
	}
	return row, r, col - r.From
}

// Caret is where off is drawn: its row, and the x in the text area.
func (s *Session) Caret(off int) (row int, x float32) {
	row, r, i := s.locate(off)
	return row, s.View.X(r.String(), i, s.Doc.Tab)
}

// OffsetAt is the offset nearest to a point of the text area.
func (s *Session) OffsetAt(x, y float32) int {
	r := s.Rows.At(s.View.LineAt(y, s.Rows.Count()))
	return s.offsetIn(r, s.View.OffsetInLine(r.String(), x, s.Doc.Tab))
}

// offsetIn is byte i of a row in the text. The end of a row that is not the
// last of its line is the start of the next one, so it counts as before the
// row's last cluster.
func (s *Session) offsetIn(r Row, i int) int {
	if t := r.String(); i >= len(t) && !r.Last() {
		i = text.PrevGrapheme(t, len(t))
	}
	return s.Doc.Text().LineStart(r.Line) + r.From + i
}

// Move moves the selections as Doc.Move does, but by rows, and over what is
// folded.
func (s *Session) Move(m Motion, extend bool) {
	page := s.View.PageLines()
	if m != Up && m != Down && m != PageUp && m != PageDown {
		s.Doc.Move(m, extend, page)
		s.skipFolds(m)
		return
	}
	by := map[Motion]int{Up: -1, Down: 1, PageUp: -page, PageDown: page}[m]
	sels := cloneSels(s.Doc.sels)
	for i, sel := range sels {
		row, r, at := s.locate(sel.Head)
		goal := sel.Goal
		if goal < 0 {
			goal = text.DisplayCol(r.String(), at, s.Doc.Tab)
		}
		var head int
		switch row += by; {
		case row < 0:
			head = 0
		case row >= s.Rows.Count():
			head = s.Doc.Text().Len()
		default:
			r = s.Rows.At(row)
			head = s.offsetIn(r, text.OffsetOfCol(r.String(), goal, s.Doc.Tab))
		}
		sels[i] = Selection{Anchor: head, Head: head, Goal: goal}
		if extend {
			sels[i].Anchor = sel.Anchor
		}
	}
	s.Doc.SetSelections(sels, s.Doc.primary)
}

// skipFolds takes a head that went into a fold out on the side it was going
// to: a step does not open folds.
func (s *Session) skipFolds(m Motion) {
	r := s.Doc.Text()
	sels, moved := cloneSels(s.Doc.sels), false
	for i, sel := range sels {
		line := r.LineOf(sel.Head)
		if !s.Rows.hidden(line) || m == DocEnd {
			continue
		}
		head := s.heading(line)
		if m == Right || m == WordRight {
			for ; line < r.Lines()-1 && s.Rows.hidden(line); line++ {
			}
			if !s.Rows.hidden(line) {
				head = r.LineStart(line)
			}
		}
		moved = true
		if sel.Empty() {
			sels[i].Anchor = head
		}
		sels[i].Head = head
	}
	if moved {
		s.Doc.SetSelections(sels, s.Doc.primary)
	}
}

// Problems are Diags and Refused, sorted by From.
func (s *Session) Problems() []Diagnostic {
	if len(s.Refused) == 0 {
		return s.Diags
	}
	out := slices.Concat(s.Diags, s.Refused)
	slices.SortStableFunc(out, func(a, b Diagnostic) int { return a.From - b.From })
	return out
}

// LineProblem is a Diagnostic about a line of r, counted from 1, or about all of
// it if there is no such line.
func LineProblem(r text.Rope, line int, says string) Diagnostic {
	says = Brief(says)
	if line < 1 || line > r.Lines() {
		return Diagnostic{Message: says}
	}
	t, start := r.Line(line-1), r.LineStart(line-1)
	return Diagnostic{From: start + text.Indent(t), To: start + len(t), Message: says}
}

// Brief cuts what is said of a text, which may have a name of megabytes in it.
func Brief(says string) string {
	const most = 300
	if len(says) <= most {
		return says
	}
	return strings.ToValidUTF8(says[:most], "") + "…"
}

// SetScalar replaces the value of the key at path (as KeyPath prints it,
// "metadata.resourceVersion") with value, as one undoable edit that leaves
// the rest of the text exactly as typed; false when no line has that key
// with a value on the same line. The conflict Refresh uses it to move the
// user's text onto the latest resourceVersion.
func (s *Session) SetScalar(path, value string) bool {
	r := s.Doc.Text()
	s.HL.Ensure(r.Lines()-1, 0)
	found := false
	r.EachLine(0, func(line int, lt string) bool {
		toks := s.HL.TokensOf(line, lt, nil)
		for i, t := range toks {
			if t.Kind != yamlsyn.Key || i+1 >= len(toks) || lt[toks[i+1].Start:toks[i+1].End] != ":" {
				continue
			}
			start := r.LineStart(line)
			if s.HL.KeyPath(start+t.Start).String() != path {
				break
			}
			from, to := start+toks[i+1].End, start+len(lt)
			if i+2 < len(toks) {
				from = start + toks[i+2].Start
				to = start + toks[i+2].End
				if toks[i+2].Kind == yamlsyn.Comment {
					to = from
					value += " "
				}
			} else {
				value = " " + value
			}
			s.Doc.Replace(from, to, value, "set-value")
			found = true
			return false
		}
		return true
	})
	return found
}
