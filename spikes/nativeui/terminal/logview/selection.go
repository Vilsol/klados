package logview

import (
	"strings"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

// Pos is a place in the log: a line and a cell of its decoded row
// (timestamp prefix included, as shown).
type Pos struct {
	Line int64
	Cell int
}

func (a Pos) before(b Pos) bool { return a.Line < b.Line || a.Line == b.Line && a.Cell < b.Cell }

type selection struct {
	active bool
	lines  bool // whole lines (triple click, Shift+click on lines)
	a, b   Pos
}

// StartSelection begins a selection; lines selects whole lines.
func (v *View) StartSelection(p Pos, lines bool) {
	v.sel = selection{active: true, lines: lines, a: p, b: p}
}

// ExtendSelection moves the selection's free end.
func (v *View) ExtendSelection(p Pos) {
	if v.sel.active {
		v.sel.b = p
	}
}

// ClearSelection drops it.
func (v *View) ClearSelection() { v.sel.active = false }

// HasSelection reports one.
func (v *View) HasSelection() bool { return v.sel.active }

// SelectAll selects every shown line.
func (v *View) SelectAll() {
	n := v.VisibleLen()
	if n == 0 {
		return
	}
	v.sel = selection{active: true, lines: true, a: Pos{v.visibleAt(0), 0}, b: Pos{v.visibleAt(n - 1), 1 << 30}}
}

func (v *View) bounds() (Pos, Pos) {
	a, b := v.sel.a, v.sel.b
	if b.before(a) {
		a, b = b, a
	}
	if v.sel.lines {
		a.Cell, b.Cell = 0, 1<<30
	}
	return a, b
}

// SelectionCells returns the selected cells [from, to) of a row in row
// columns.
func (v *View) SelectionCells(r Row) (int, int, bool) {
	if !v.sel.active || r.Line < 0 {
		return 0, 0, false
	}
	a, b := v.bounds()
	if r.Line < a.Line || r.Line > b.Line {
		return 0, 0, false
	}
	d := v.decode(r.Line)
	e := len(d.cells)
	if r.Sub+1 < len(d.starts) {
		e = d.starts[r.Sub+1]
	}
	from, to := r.Start, e
	if r.Line == a.Line {
		from = max(from, a.Cell)
	}
	if r.Line == b.Line {
		to = min(to, b.Cell+1)
	}
	if r.Line < b.Line || v.sel.lines {
		to = max(to, e)
	}
	shift := r.Indent - r.Start
	if !v.Wrap && r.Sub == 0 {
		shift = -r.Start - v.ScrollX
	}
	if to <= from {
		return 0, 0, false
	}
	return from + shift, to + shift, true
}

// SelectedText returns the selection as text, one line per log line, with
// the timestamp prefix when it is shown.
func (v *View) SelectedText() string {
	if !v.sel.active {
		return ""
	}
	a, b := v.bounds()
	var out strings.Builder
	k := v.visibleIndex(a.Line)
	for ; k < v.VisibleLen(); k++ {
		n := v.visibleAt(k)
		if n > b.Line {
			break
		}
		d := v.decode(n)
		from, to := 0, len(d.cells)
		if n == a.Line {
			from = min(a.Cell, to)
		}
		if n == b.Line {
			to = min(to, b.Cell+1)
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		for x := from; x < to; x++ {
			c := d.cells[x]
			switch {
			case c.Attr&terminal.AttrWideCont != 0:
			case d.clusters[x] != "":
				out.WriteString(d.clusters[x])
			case c.R == 0:
				out.WriteByte(' ')
			default:
				out.WriteRune(c.R)
			}
		}
	}
	return out.String()
}

// Text returns every shown line (the export/copy-all of today's panel).
func (v *View) Text() string {
	var out strings.Builder
	for k := 0; k < v.VisibleLen(); k++ {
		l, ok := v.S.Line(v.visibleAt(k))
		if !ok {
			continue
		}
		if v.Timestamps && !l.TS.IsZero() {
			out.WriteString(l.TS.Format("2006-01-02T15:04:05.000000000Z "))
		}
		out.WriteString(l.Text)
		out.WriteByte('\n')
	}
	return out.String()
}

// PosAt maps a drawn row and a column to a position.
func (v *View) PosAt(r Row, col int) Pos {
	if r.Line < 0 {
		vis := v.VisibleLen()
		if vis == 0 {
			return Pos{}
		}
		return Pos{v.visibleAt(vis - 1), 1 << 30}
	}
	cell := col - r.Indent + r.Start
	if !v.Wrap && r.Sub == 0 {
		cell = col + r.Start + v.ScrollX
	}
	return Pos{r.Line, max(cell, 0)}
}
