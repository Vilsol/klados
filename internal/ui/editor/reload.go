package editor

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/diff"
	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Reload replaces the text by a newer version of it, and keeps what the reader
// had: the line they look at in its place on screen, the folds, and the
// selection, each where the lines it is about are still there.
func (s *Session) Reload(newer string) {
	if old := s.Doc.Text().String(); old != newer {
		s.renew(newer, linesOf(old, newer), s.Doc.Load)
	}
}

// Rebase is Reload as a step that can be undone.
func (s *Session) Rebase(newer string) {
	if old := s.Doc.Text().String(); old != newer {
		s.renew(newer, linesOf(old, newer), func(t string) { s.Doc.SetText(t, "rebase") })
	}
}

// Reformat is Rebase for a text that has the same lines, but for their spaces.
func (s *Session) Reformat(newer string) {
	if s.Doc.Text().String() != newer {
		s.renew(newer, func(line int) (int, bool) { return line, true }, func(t string) { s.Doc.SetText(t, "format") })
	}
}

func linesOf(old, newer string) func(int) (int, bool) {
	return lineMap(diff.Lines(strings.Split(old, "\n"), strings.Split(newer, "\n")))
}

// renew has set make newer the text. to is lineMap.
func (s *Session) renew(newer string, to func(line int) (now int, same bool), set func(string)) {

	// The first line on screen that is still there stays where it is.
	v := &s.View
	stays, above := Row{Line: -1}, 0.0
	first, last := v.VisibleLines(s.Rows.Count())
	s.Rows.Each(first, last, func(row int, r Row) {
		if _, same := to(r.Line); same && stays.Line < 0 {
			stays, above = r, v.ScrollY-float64(row)*float64(v.LineHeight)
		}
	})
	if stays.Line < 0 && first <= last {
		stays, above = s.Rows.At(first), 0
	}

	type place struct {
		line, col int
		same      bool
	}
	find := func(off int) place {
		line, col := s.Doc.Text().Pos(off)
		at, same := to(line)
		if same {
			col -= text.Indent(s.Doc.Text().Line(line))
		}
		return place{at, col, same}
	}
	type ends struct{ anchor, head place }
	var sels []ends
	for _, sel := range s.Doc.sels {
		sels = append(sels, ends{find(sel.Anchor), find(sel.Head)})
	}
	folds, primary := s.Rows.folds, s.Doc.primary

	set(newer)
	for _, f := range folds {
		if line, same := to(f.line); same {
			if last := s.HL.Body(line); last > line {
				s.Rows.folds = append(s.Rows.folds, fold{line, last})
			}
		}
	}
	s.Rows.build()

	kept := make([]Selection, len(sels))
	r := s.Doc.Text()
	offset := func(p place) int {
		if p.same {
			p.col += text.Indent(r.Line(p.line))
		}
		return r.Offset(p.line, p.col)
	}
	for i, sel := range sels {
		kept[i] = Caret(offset(sel.head))
		if sel.anchor.same && sel.head.same {
			kept[i].Anchor = offset(sel.anchor)
		}
	}
	s.Doc.SetSelections(kept, primary)

	if stays.Line >= 0 {
		line, _ := to(stays.Line)
		row := s.Rows.Of(line, min(stays.From, r.LineEnd(line)-r.LineStart(line)))
		v.ScrollY = float64(row)*float64(v.LineHeight) + above
		v.Clamp(s.Rows.Count())
	}
}

// lineMap tells for a line of the old text which line of the new one it is
// now, and whether it is the same; if not, it is the one in its place.
func lineMap(edits []diff.Edit) func(line int) (now int, same bool) {
	return func(line int) (int, bool) {
		i, _ := slices.BinarySearchFunc(edits, line, func(e diff.Edit, line int) int {
			if e.A1 <= line {
				return -1
			}
			return 1
		})
		if i == len(edits) {
			return 0, false
		}
		e := edits[i]
		if e.Op == diff.Equal {
			return e.B0 + line - e.A0, true
		}
		// Removed: what came for it, if anything did, comes next.
		if i+1 < len(edits) && edits[i+1].Op == diff.Insert {
			in := edits[i+1]
			return min(in.B0+line-e.A0, in.B1-1), false
		}
		return max(e.B0-1, 0), false
	}
}
