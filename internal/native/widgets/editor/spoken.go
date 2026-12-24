package editor

import (
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/editor"
)

// spoken is the text for a screen reader, as core.Shown gives it.
type spoken struct{ e *Editor }

func (s spoken) shown() *core.Shown        { return s.e.S.Shown() }
func (s spoken) Len() int                  { return s.shown().Len() }
func (s spoken) Range(from, to int) string { return s.shown().Slice(from, to) }
func (s spoken) Line(at int) (int, int)    { return s.shown().Row(at) }

func (s spoken) Caret() (caret, anchor int) {
	p := s.e.S.Doc.Primary()
	return s.shown().Char(p.Head), s.shown().Char(p.Anchor)
}

func (s spoken) Select(caret, anchor int) bool {
	return s.e.change(s.e.window, func() bool {
		s.e.S.Doc.SelectRange(s.shown().Byte(anchor), s.shown().Byte(caret))
		s.e.S.RevealPrimary()
		return true
	})
}

func (s spoken) Bounds(at int) (x, y, w, h float32) {
	e := s.e
	row, x := e.S.Caret(s.shown().Byte(at))
	if next, end := e.S.Caret(s.shown().Byte(at + 1)); next == row {
		w = end - x
	}
	return e.x + e.left() + x, e.y + e.S.View.LineY(row), w, e.S.View.LineHeight
}

func (s spoken) At(x, y float32) int { return s.shown().Char(s.e.offsetAt(x-s.e.x, y-s.e.y)) }

func (s spoken) Replace(from, to int, text string) bool {
	e, was := s.e, s.e.S.Doc.TextVersion()
	if !e.editable {
		return false
	}
	e.change(e.window, func() bool {
		e.S.Doc.Replace(s.shown().Byte(from), s.shown().Byte(to), text, "replace")
		return true
	})
	return e.S.Doc.TextVersion() != was
}

func (s spoken) Changed() []gui.A11yTextChange {
	c, ok := s.shown().Changed(gui.A11yTextMax)
	if !ok {
		return nil
	}
	return []gui.A11yTextChange{{At: c.At, Removed: c.Removed, Inserted: c.Inserted, Old: c.Old, New: c.New}}
}

// says describes the text: first what cannot be heard of the line that the caret
// is on.
func (e *Editor) says(here string) string {
	says := strconv.Itoa(e.S.Doc.Text().Lines()) + " lines"
	if e.lines != nil {
		says = Counted(e.lines)
	}
	if e.editable {
		says += ". Escape, then Tab, leaves the text"
	}
	if here != "" {
		return here + ". " + says
	}
	return says
}

// here is what a user sees of the line that the caret is on and does not hear when
// it is read: what is wrong with it, that lines are folded under it, or whose it is
// in a comparison.
func (e *Editor) here() string {
	line := e.S.Doc.Text().LineOf(e.S.Doc.Primary().Head)
	if p := e.problemOn(line); p != nil {
		return title(p.Severity.String()) + ": " + core.Brief(p.Message)
	}
	switch {
	case e.S.Folded(line):
		return strconv.Itoa(e.S.Hides(line)) + " lines folded"
	case line >= len(e.lines):
	case e.lines[line].Old == 0 && e.lines[line].New > 0:
		return "Added"
	case e.lines[line].New == 0 && e.lines[line].Old > 0:
		return "Removed"
	}
	return ""
}

// tellHere has a screen reader say here when that changes under the user's hands.
func (e *Editor) tellHere(w *gui.Window, here string) {
	if here != e.told && e.focused && e.toldIn {
		w.Announce(here)
	}
	e.told, e.toldIn = here, e.focused
}

func title(s string) string { return string(s[0]-'a'+'A') + s[1:] }

// problemOn is what is wrong with a line, nil for nothing.
func (e *Editor) problemOn(line int) *core.Diagnostic {
	r := e.S.Doc.Text()
	for _, p := range e.S.Problems() {
		if p.To > 0 && r.LineOf(p.From) <= line && line <= r.LineOf(p.To) {
			return &p
		}
	}
	return nil
}

// offerID is the ID of the completion that Enter would take.
func (e *Editor) offerID() string {
	if e.popup == nil || len(e.popup.Filtered) == 0 {
		return ""
	}
	return e.id("offer-" + e.popup.Filtered[e.popup.Selected].Label)
}
