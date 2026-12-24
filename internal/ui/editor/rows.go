package editor

import (
	"math"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Rows places the lines of a text on the rows of a view. A line has one row,
// none inside a fold, and more than one when it is wrapped. With neither, line
// and row are the same, and Rows holds nothing.
type Rows struct {
	r    text.Rope
	tab  int
	cols int // 0: lines are not wrapped
	// folds are sorted by line. One inside another is kept, and is there again
	// when the outer one opens.
	folds []fold
	// starts[i] is the first row of line i, and of the line after it when i is
	// hidden; it has one entry more than there are lines. Nil when every line
	// is one row.
	starts []int32
	// lens are the lengths of the lines in bytes, a line with a tab as the
	// longest there is: a line no longer than cols fits a row.
	lens []int32

	// lines and ends are of the lines asked for lately: the text of a long one
	// is a copy, and to wrap one again costs its length.
	lines map[int]string
	ends  map[int][]int
}

// fold hides the lines after line up to last.
type fold struct{ line, last int }

// Row is one row: the bytes From to To of Text, which is all of the line.
type Row struct {
	Line     int
	Text     string
	From, To int
	// Hides is how many lines under it are folded.
	Hides int
}

// String is what the row shows.
func (r Row) String() string { return r.Text[r.From:r.To] }

// First and Last tell the rows of a wrapped line apart.
func (r Row) First() bool { return r.From == 0 }
func (r Row) Last() bool  { return r.To == len(r.Text) }

const cached = 1024

func (l *Rows) reset(r text.Rope, tab int) {
	l.r, l.tab = r, tab
	l.folds, l.lens = nil, nil
	l.lines, l.ends = map[int]string{}, map[int][]int{}
	l.build()
}

// edit carries the folds and the lengths of the lines through a change. A fold
// opens when what it hides may not be the same lines any more.
func (l *Rows) edit(old, now text.Rope, c Change) {
	first, last := old.LineOf(c.From), old.LineOf(c.OldTo)
	delta := now.Lines() - old.Lines()
	kept := l.folds[:0]
	for _, f := range l.folds {
		switch {
		case c.OldTo <= old.LineStart(f.line):
			f.line, f.last = f.line+delta, f.last+delta
		case delta == 0, c.From >= old.LineEnd(f.last):
		case first > f.line && last <= f.last:
			f.last += delta
		default:
			continue
		}
		if f.last > f.line {
			kept = append(kept, f)
		}
	}
	l.folds = kept
	if l.lens != nil {
		lens := make([]int32, 0, last-first+1+max(delta, 0))
		for line := first; line <= last+delta; line++ {
			lens = append(lens, wrapLen(now.Line(line)))
		}
		l.lens = slices.Replace(l.lens, first, last+1, lens...)
	}
	l.r = now
	clear(l.lines)
	clear(l.ends)
	l.build()
}

// wrapLen is the length of a line for Rows.lens.
func wrapLen(s string) int32 {
	if strings.IndexByte(s, '\t') >= 0 {
		return math.MaxInt32
	}
	return int32(min(len(s), math.MaxInt32))
}

// Wrap wraps lines at cols columns, or with 0 no longer. It reports whether
// that changed anything.
func (l *Rows) Wrap(cols int) bool {
	if cols == l.cols {
		return false
	}
	l.cols = cols
	clear(l.ends)
	l.build()
	return true
}

func (l *Rows) build() {
	n := l.r.Lines()
	if len(l.folds) == 0 && l.cols == 0 {
		l.starts = nil
		return
	}
	if l.cols > 0 && l.lens == nil {
		l.lens = make([]int32, 0, n)
		l.r.EachLine(0, func(_ int, s string) bool {
			l.lens = append(l.lens, wrapLen(s))
			return true
		})
	}
	l.starts = slices.Grow(l.starts[:0], n+1)[:n+1]
	row, folds, hidden := 0, l.folds, -1
	for i := range n {
		l.starts[i] = int32(row)
		if i > hidden {
			row++
			if l.cols > 0 && int(l.lens[i]) > l.cols {
				t := l.r.Line(i)
				for at := text.RowEnd(t, 0, l.cols, l.tab); at < len(t); row++ {
					at = text.RowEnd(t, at, l.cols, l.tab)
				}
			}
		}
		for len(folds) > 0 && folds[0].line <= i {
			if i > hidden {
				hidden = folds[0].last
			}
			folds = folds[1:]
		}
	}
	l.starts[n] = int32(row)
}

// line is the text of a line.
func (l *Rows) line(i int) string {
	s, ok := l.lines[i]
	if !ok {
		if len(l.lines) >= cached {
			clear(l.lines)
		}
		s = l.r.Line(i)
		l.lines[i] = s
	}
	return s
}

// wrap is where each row of a line ends.
func (l *Rows) wrap(line int) []int {
	if l.cols == 0 || int(l.lens[line]) <= l.cols {
		return nil
	}
	ends, ok := l.ends[line]
	if !ok {
		if len(l.ends) >= cached {
			clear(l.ends)
		}
		s := l.r.Line(line)
		for at := 0; at < len(s); {
			at = text.RowEnd(s, at, l.cols, l.tab)
			ends = append(ends, at)
		}
		l.ends[line] = ends
	}
	return ends
}

// Count is the number of rows.
func (l *Rows) Count() int {
	if l.starts == nil {
		return l.r.Lines()
	}
	return int(l.starts[len(l.starts)-1])
}

// Each calls fn for the rows first to last, those there are.
func (l *Rows) Each(first, last int, fn func(row int, r Row)) {
	first, last = max(first, 0), min(last, l.Count()-1)
	if first > last {
		return
	}
	line := l.lineOf(first)
	for row := l.start(line); row <= last; line++ {
		if l.hidden(line) {
			continue
		}
		r := Row{Line: line, Text: l.line(line)}
		if i := l.folded(line); i >= 0 {
			r.Hides = l.folds[i].last - line
		}
		ends := l.wrap(line)
		if len(ends) == 0 {
			r.To = len(r.Text)
			fn(row, r)
			row++
			continue
		}
		for _, end := range ends {
			r.To = end
			if row >= first && row <= last {
				fn(row, r)
			}
			r.From = end
			row++
		}
	}
}

// At is one row, the nearest there is.
func (l *Rows) At(row int) (r Row) {
	row = max(0, min(row, l.Count()-1))
	l.Each(row, row, func(_ int, found Row) { r = found })
	return r
}

// Of is the row that shows byte col of a line: for a hidden line the last row
// of the line it is folded into.
func (l *Rows) Of(line, col int) int {
	if l.hidden(line) {
		return l.start(line) - 1
	}
	row := l.start(line)
	ends := l.wrap(line)
	i, on := slices.BinarySearch(ends, col)
	if on {
		i++ // the end of one row is the start of the next
	}
	return row + max(0, min(i, len(ends)-1))
}

func (l *Rows) start(line int) int {
	if l.starts == nil {
		return line
	}
	return int(l.starts[line])
}

// lineOf is the line a row shows.
func (l *Rows) lineOf(row int) int {
	if l.starts == nil {
		return row
	}
	// The last line that starts at row or before: hidden ones start with the
	// line after them.
	i, _ := slices.BinarySearch(l.starts, int32(row+1))
	return i - 1
}

func (l *Rows) hidden(line int) bool {
	return l.starts != nil && l.starts[line] == l.starts[line+1]
}

// folded is the index of the fold that a line heads, or -1.
func (l *Rows) folded(line int) int {
	i, ok := slices.BinarySearchFunc(l.folds, line, func(f fold, line int) int { return f.line - line })
	if !ok {
		return -1
	}
	return i
}

// Fold hides or shows again what is under a line; false if nothing is.
func (s *Session) Fold(line int, hide bool) bool {
	l := &s.Rows
	i := l.folded(line)
	switch {
	case hide && i < 0:
		last := s.HL.Body(line)
		if last == line {
			return false
		}
		i, _ = slices.BinarySearchFunc(l.folds, line, func(f fold, line int) int { return f.line - line })
		l.folds = slices.Insert(l.folds, i, fold{line, last})
	case !hide && i >= 0:
		l.folds = slices.Delete(l.folds, i, i+1)
	default:
		return false
	}
	l.build()
	s.caretsOut()
	return true
}

// Folded reports whether what is under line is hidden.
func (s *Session) Folded(line int) bool { return s.Rows.folded(line) >= 0 }

// Hides is how many lines are folded under a line.
func (s *Session) Hides(line int) int { return s.Rows.At(s.Rows.Of(line, 0)).Hides }

// FoldAround hides what is under the line of off, or if nothing is, of the
// nearest line above that it belongs to.
func (s *Session) FoldAround(off int) bool {
	r := s.Doc.Text()
	at := r.LineOf(off)
	outer := math.MaxInt
	for line := at; line >= 0; line-- {
		// What it belongs to is indented less than all between, or as much
		// when it is a "- " item.
		t := r.Line(line)
		in := text.Indent(t)
		if in == len(t) && line != at || in > outer {
			continue
		}
		outer = in
		if !s.Folded(line) && s.HL.Body(line) >= max(at, line+1) {
			return s.Fold(line, true)
		}
		if in == 0 && !strings.HasPrefix(t, "-") {
			break
		}
	}
	return false
}

// FoldAll hides what is under every line that is not itself under another.
func (s *Session) FoldAll() {
	l := &s.Rows
	l.folds = nil
	for line := 0; line < l.r.Lines(); line++ {
		if last := s.HL.Body(line); last > line {
			l.folds = append(l.folds, fold{line, last})
			line = last
		}
	}
	l.build()
	s.caretsOut()
}

// UnfoldAll shows everything.
func (s *Session) UnfoldAll() {
	s.Rows.folds = nil
	s.Rows.build()
}

// Show opens every fold that hides off.
func (s *Session) Show(off int) {
	l := &s.Rows
	line := l.r.LineOf(off)
	if !l.hidden(line) {
		return
	}
	l.folds = slices.DeleteFunc(l.folds, func(f fold) bool { return f.line < line && line <= f.last })
	l.build()
}

// caretsOut moves carets that a fold just hid to the end of its first line.
func (s *Session) caretsOut() {
	sels, moved := cloneSels(s.Doc.sels), false
	for i, sel := range sels {
		if line := s.Rows.r.LineOf(sel.Head); sel.Empty() && s.Rows.hidden(line) {
			sels[i], moved = Caret(s.heading(line)), true
		}
	}
	if moved {
		s.Doc.SetSelections(sels, s.Doc.primary)
	}
}

// heading is the end of the line that a hidden line is folded into.
func (s *Session) heading(hidden int) int {
	return s.Rows.r.LineEnd(s.Rows.lineOf(s.Rows.start(hidden) - 1))
}
