package logview

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/ui/term"
)

// shownCells is how much of a line a screen reader gets: some are megabytes long.
const shownCells = 8192

// Shown are the lines in view as one text, for a screen reader: whole, also where
// they go on beyond an edge. Its offsets count characters (runes). It stays as it
// is when the view goes on.
type Shown struct {
	Text  string
	lines []shownLine
}

// shownLine is a line whose first character is at, with one line break behind it.
type shownLine struct {
	d     *decoded
	at    int
	cells int
}

// Shown is what is in view now.
func (v *View) Shown() *Shown {
	s, out, at := &Shown{}, strings.Builder{}, 0
	for _, r := range v.Rows() {
		if r.Line == nil || len(s.lines) > 0 && s.lines[len(s.lines)-1].d == r.Line {
			continue
		}
		l := shownLine{d: r.Line, at: at, cells: min(len(r.Line.cells), shownCells)}
		s.lines = append(s.lines, l)
		for i := range l.cells {
			text := l.d.text(i)
			out.WriteString(text)
			at += utf8.RuneCountInString(text)
		}
		out.WriteByte('\n')
		at++
	}
	s.Text = out.String()
	return s
}

// text is that of a cell, none for the second half of a wide one, and a line break
// before that of a field.
func (d *decoded) text(i int) string {
	if d.cells[i].Attr&term.AttrWideCont != 0 {
		return ""
	}
	text := (&term.RowView{Cells: d.cells, Clusters: d.clusters}).Text(i)
	if d.isField(i) {
		return "\n" + text
	}
	return text
}

func (d *decoded) isField(i int) bool {
	_, ok := slices.BinarySearch(d.fields, i)
	return ok
}

// Pos is where a character is, the cell after the last one for a line break;
// false if there is no line.
func (s *Shown) Pos(char int) (Pos, bool) {
	if len(s.lines) == 0 {
		return Pos{}, false
	}
	i, found := slices.BinarySearchFunc(s.lines, char, func(l shownLine, char int) int { return l.at - char })
	if !found {
		i = max(i-1, 0)
	}
	l := s.lines[i]
	for cell, at := 0, l.at; cell < l.cells; cell++ {
		if at += utf8.RuneCountInString(l.d.text(cell)); at > char {
			return Pos{l.d.num, cell}, true
		}
	}
	return Pos{l.d.num, l.cells}, true
}

// Char is the character at a place, false if its line is not in the text.
func (s *Shown) Char(p Pos) (int, bool) {
	for _, l := range s.lines {
		if l.d.num != p.Line {
			continue
		}
		at := l.at
		for cell := range min(p.Cell, l.cells) {
			at += utf8.RuneCountInString(l.d.text(cell))
		}
		return at, true
	}
	return 0, false
}

// Row is the row of its line that a character is on, with the line break if it is
// the last one.
func (s *Shown) Row(char int) (from, to int) {
	p, ok := s.Pos(char)
	if !ok {
		return 0, 0
	}
	i := slices.IndexFunc(s.lines, func(l shownLine) bool { return l.d.num == p.Line })
	l := s.lines[i]
	sub, on := slices.BinarySearch(l.d.starts, p.Cell)
	if !on {
		sub--
	}
	begin, end := l.d.starts[sub], l.d.end(sub)
	from, _ = s.Char(Pos{p.Line, begin})
	to, _ = s.Char(Pos{p.Line, end})
	if l.d.isField(begin) {
		from++
	}
	if end >= l.cells || l.d.isField(end) {
		to++
	}
	return from, to
}

// Spot is the column and the row of the view where a place is drawn, false if its
// line is not in view.
func (v *View) Spot(p Pos) (col, row int, ok bool) {
	rows := v.Rows()
	for i := range rows {
		r := &rows[i]
		if r.Line != nil && r.Line.num == p.Line && p.Cell >= r.Line.starts[r.Sub] && (p.Cell < r.Line.end(r.Sub) || r.Sub == len(r.Line.starts)-1) {
			return p.Cell + r.shift, i, true
		}
	}
	return 0, 0, false
}

// Selection is what is selected, from where the user began to where they are; false
// for nothing, and for a line that they only walked to.
func (v *View) Selection() (from, to Pos, ok bool) {
	from, to = v.sel.a, v.sel.b
	if !v.sel.active || v.sel.lines && from.Line == to.Line {
		return from, to, false
	}
	switch down := !to.before(from); {
	case v.sel.lines && down:
		from.Cell, to.Cell = 0, toTheEnd
	case v.sel.lines:
		from.Cell, to.Cell = toTheEnd, 0
	case down:
		to.Cell++ // the last cell is in it
	default:
		from.Cell++
	}
	return from, to, true
}
