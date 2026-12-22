package editor

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/diff"
)

// Reload replaces the text by a newer version of it, and keeps what the reader
// had: the line they look at in its place on screen, the folds, and the
// selection, each where the lines it is about are still there.
func (s *Session) Reload(newer string) { s.renew(newer, s.Doc.Load) }

// Rebase is Reload as a step that can be undone.
func (s *Session) Rebase(newer string) {
	s.renew(newer, func(t string) { s.Doc.SetText(t, "rebase") })
}

func (s *Session) renew(newer string, set func(string)) {
	old := s.Doc.Text().String()
	if old == newer {
		return
	}
	to := lineMap(diff.Lines(strings.Split(old, "\n"), strings.Split(newer, "\n")))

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
	for i, sel := range sels {
		head := r.Offset(sel.head.line, sel.head.col)
		kept[i] = Caret(head)
		if sel.anchor.same && sel.head.same {
			kept[i].Anchor = r.Offset(sel.anchor.line, sel.anchor.col)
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
