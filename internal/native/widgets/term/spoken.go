package term

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/term"
)

// tellEvery is how often a terminal tells a screen reader what a program wrote.
const tellEvery = 100 * time.Millisecond

// spoken is the rows in view for a screen reader, down to the last one with
// something on it. A program can write faster than any of it can be told, so the
// text is that of a tenth of a second ago at most.
type spoken struct {
	gui.A11yString
	w     *Terminal
	of    uint64 // the version of the rows that it is of
	rows  []spokenRow
	caret int
	pace  Pace
}

// spokenRow is a row with cells of so many characters each, which begins at a
// character.
type spokenRow struct {
	at    int
	chars []uint8
}

func (s *spoken) now() {
	w := s.w
	if s.of == w.changes {
		return
	}
	s.pace.Every = tellEvery
	if s.of != 0 && w.last != nil && !s.pace.Due(w.last) {
		return
	}
	s.of = w.changes
	var out strings.Builder
	at, cursor := 0, int(w.screenTop-w.snapTop)+w.cursor.Y
	last := cursor
	for i := range w.snap {
		if end(&w.snap[i]) > 0 {
			last = max(last, i)
		}
	}
	s.rows, s.caret = s.rows[:0], -1
	for i := range w.snap[:min(last+1, len(w.snap))] {
		rv := &w.snap[i]
		cells := end(rv)
		if i == cursor {
			cells = max(cells, min(w.cursor.X, len(rv.Cells)))
		}
		row := spokenRow{at: at}
		for x, c := range rv.Cells[:cells] {
			if i == cursor && x == w.cursor.X {
				s.caret = at
			}
			text := ""
			if c.Attr&core.AttrWideCont == 0 {
				text = rv.Text(x)
			}
			out.WriteString(text)
			n := utf8.RuneCountInString(text)
			row.chars = append(row.chars, uint8(min(n, 255)))
			at += n
		}
		if i == cursor && s.caret < 0 {
			s.caret = at
		}
		if i < last && !rv.Wrapped {
			out.WriteByte('\n')
			at++
		}
		s.rows = append(s.rows, row)
	}
	s.Set(out.String())
}

// end is the column after the last cell that is not blank.
func end(rv *core.RowView) int {
	n := len(rv.Cells)
	for n > 0 && rv.Cells[n-1].Attr&core.AttrWideCont == 0 && (rv.Cells[n-1].R == 0 || rv.Cells[n-1].R == ' ') {
		n--
	}
	return n
}

func (s *spoken) Len() int                  { s.now(); return s.A11yString.Len() }
func (s *spoken) Range(from, to int) string { s.now(); return s.A11yString.Range(from, to) }
func (s *spoken) Caret() (caret, anchor int) {
	s.now()
	return s.caret, s.caret
}

// row is the row that a character is on.
func (s *spoken) row(at int) int {
	i := len(s.rows) - 1
	for i > 0 && s.rows[i].at > at {
		i--
	}
	return i
}

func (s *spoken) Line(at int) (from, to int) {
	if s.now(); len(s.rows) == 0 {
		return 0, 0
	}
	i := s.row(at)
	if i+1 < len(s.rows) {
		return s.rows[i].at, s.rows[i+1].at
	}
	return s.rows[i].at, s.A11yString.Len()
}

func (s *spoken) Bounds(at int) (x, y, w, h float32) {
	if s.now(); len(s.rows) == 0 {
		return 0, 0, 0, 0
	}
	i := s.row(at)
	col, char := 0, s.rows[i].at
	for ; col < len(s.rows[i].chars) && char+int(s.rows[i].chars[col]) <= at; col++ {
		char += int(s.rows[i].chars[col])
	}
	p := &s.w.p
	return s.w.originX + p.colX(col), s.w.originY + float32(i)*p.CellH, p.CellW, p.CellH
}

func (s *spoken) At(x, y float32) int {
	if s.now(); len(s.rows) == 0 {
		return -1
	}
	row, col := s.w.cellAt(x-s.w.originX, y-s.w.originY)
	r := s.rows[max(0, min(row, len(s.rows)-1))]
	at := r.at
	for _, n := range r.chars[:max(0, min(col, len(r.chars)))] {
		at += int(n)
	}
	return at
}

// The cursor is the program's.
func (s *spoken) Select(int, int) bool          { return false }
func (s *spoken) Replace(int, int, string) bool { return false }

func (s *spoken) Changed() []gui.A11yTextChange { s.now(); return s.A11yString.Changed() }
