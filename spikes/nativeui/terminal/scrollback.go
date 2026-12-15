package terminal

import "sort"

// sbLine is one logical line in the scrollback.
type sbLine struct {
	StyledLine
	width    int32 // display columns
	wide     bool  // has wide characters (rows need a wrap simulation)
	pushCols int32 // terminal width when its rows scrolled off
	pushRows int32 // rows it took then
	rows     int32 // rows at the current width
	start    int64 // absolute row of its first row
	bytes    int   // memory accounted for the limit
}

// scrollback keeps logical lines that scrolled off the top of the main
// screen, in a ring bounded by line count and by bytes. Lines are stored
// unwrapped (StyledLine), so a resize re-counts rows instead of rewriting
// lines; rows are numbered absolutely from the first row ever kept, so
// selections and search results keep their place as output scrolls.
type scrollback struct {
	lines    []sbLine // ring
	head, n  int
	maxLines int
	maxBytes int
	bytes    int
	// open: the last line continues on the screen's first row (its last
	// row ended in a soft wrap).
	open    bool
	openB   lineBuilder
	evicted int64 // absolute row of the oldest kept row
	cols    int
}

func newScrollback(maxLines, maxBytes, cols int) *scrollback {
	return &scrollback{maxLines: maxLines, maxBytes: maxBytes, cols: cols}
}

func (s *scrollback) at(k int) *sbLine { return &s.lines[(s.head+k)%len(s.lines)] }

// Len is the number of logical lines kept.
func (s *scrollback) Len() int { return s.n }

// rowsTotal is the number of rows the scrollback shows at the current width.
func (s *scrollback) rowsTotal() int64 {
	if s.n == 0 {
		return 0
	}
	l := s.at(s.n - 1)
	return l.start + int64(l.rows) - s.evicted
}

// end is the absolute row after the scrollback (the screen's first row).
func (s *scrollback) end() int64 { return s.evicted + s.rowsTotal() }

func lineBytes(l *StyledLine) int { return len(l.Text) + 16*len(l.Runs) + 96 }

// pushRow adds a row that scrolled off the screen. A row that continues a
// soft-wrapped line extends the open line.
func (s *scrollback) pushRow(l *Line, cols int) {
	if s.maxLines <= 0 {
		return
	}
	if s.open {
		last := s.at(s.n - 1)
		s.bytes -= last.bytes
		s.openB.addCells(l, usedCells(l))
		last.pushRows++
		last.rows = last.pushRows
		if !l.Wrapped {
			s.openB.trim()
			s.open = false
		}
		last.StyledLine = s.openB.line()
		last.width, last.wide = int32(s.openB.width), s.openB.wide
		last.bytes = lineBytes(&last.StyledLine)
		s.bytes += last.bytes
		if !s.open {
			s.openB.reset()
		}
		s.evict()
		return
	}
	b := &s.openB
	b.reset()
	b.addCells(l, usedCells(l))
	if !l.Wrapped {
		b.trim()
	}
	s.append(sbLine{StyledLine: b.line(), width: int32(b.width), wide: b.wide, pushCols: int32(cols), pushRows: 1, rows: 1})
	s.open = l.Wrapped
	if !s.open {
		b.reset()
	}
}

// usedCells is the row's length without trailing blanks, or all of it for
// a soft-wrapped row (its blanks are part of the logical line).
func usedCells(l *Line) int {
	n := len(l.Cells)
	if l.Wrapped {
		return n
	}
	for n > 0 && l.Cells[n-1].Blank() {
		n--
	}
	return n
}

// append adds a whole logical line.
func (s *scrollback) append(l sbLine) {
	if s.n == len(s.lines) {
		s.grow()
		if s.n == len(s.lines) {
			s.dropHead()
		}
	}
	if s.n > 0 {
		p := s.at(s.n - 1)
		l.start = p.start + int64(p.rows)
	} else {
		l.start = s.evicted
	}
	if l.rows == 0 {
		l.rows = int32(l.rowsAt(s.cols))
	}
	l.bytes = lineBytes(&l.StyledLine)
	*s.at(s.n) = l
	s.n++
	s.bytes += l.bytes
	s.evict()
}

func (s *scrollback) grow() {
	nc := max(64, len(s.lines)*2)
	if nc > s.maxLines {
		nc = s.maxLines
	}
	if nc <= len(s.lines) {
		return
	}
	nl := make([]sbLine, nc)
	for k := 0; k < s.n; k++ {
		nl[k] = *s.at(k)
	}
	s.lines, s.head = nl, 0
}

func (s *scrollback) evict() {
	for s.n > 1 && (s.n > s.maxLines || s.bytes > s.maxBytes) {
		s.dropHead()
	}
}

func (s *scrollback) dropHead() {
	l := s.at(0)
	s.bytes -= l.bytes
	next := l.start + int64(l.rows)
	*l = sbLine{}
	s.head = (s.head + 1) % len(s.lines)
	s.n--
	s.evicted = next
}

// popOpen removes and returns the open line (for reflow, which puts it
// back on the screen it continues on).
func (s *scrollback) popOpen() (sbLine, bool) {
	if !s.open || s.n == 0 {
		return sbLine{}, false
	}
	return s.popLast(), true
}

func (s *scrollback) popLast() sbLine {
	l := *s.at(s.n - 1)
	*s.at(s.n - 1) = sbLine{}
	s.n--
	s.bytes -= l.bytes
	s.open = false
	s.openB.reset()
	return l
}

// setCols renumbers rows for a new width.
func (s *scrollback) setCols(cols int) {
	s.cols = cols
	start := s.evicted
	for k := 0; k < s.n; k++ {
		l := s.at(k)
		l.start = start
		l.rows = int32(l.rowsAt(cols))
		start += int64(l.rows)
	}
}

// rowsAt is how many rows the line takes at a width.
func (l *sbLine) rowsAt(cols int) int {
	if int32(cols) == l.pushCols && l.pushRows > 0 {
		return int(l.pushRows)
	}
	if l.width == 0 {
		return 1
	}
	if !l.wide {
		return int((l.width + int32(cols) - 1) / int32(cols))
	}
	cells := l.Cells(nil, nil)
	return len(wrapCells(cells, cols))
}

// find returns the line holding absolute row r and the row's index in it.
func (s *scrollback) find(r int64) (int, int, bool) {
	if s.n == 0 || r < s.evicted || r >= s.end() {
		return 0, 0, false
	}
	k := sort.Search(s.n, func(k int) bool { return s.at(k).start > r }) - 1
	return k, int(r - s.at(k).start), true
}

// wrapCells splits a logical line's cells into rows of at most cols: a wide
// character that would straddle the edge moves to the next row. It returns
// the start index of each row.
func wrapCells(cells []Cell, cols int) []int {
	starts := []int{0}
	x := 0
	for i := 0; i < len(cells); i++ {
		w := 1
		if cells[i].Attr&AttrWide != 0 {
			w = 2
		}
		if cells[i].Attr&AttrWideCont != 0 {
			continue
		}
		if x+w > cols && x > 0 {
			starts = append(starts, i)
			x = 0
		}
		x += w
	}
	return starts
}
