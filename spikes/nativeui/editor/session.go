package editor

import (
	"sync"
	"time"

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
	// LintErr is the linter's error for the current text (too large).
	LintErr error
	// LintTime is how long the last lint took.
	LintTime time.Duration

	linter  Linter
	lintMu  sync.Mutex
	lintGen uint64
	lintRes *lintResult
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
		ds, err := l(r.String())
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
