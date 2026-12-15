package terminal

import (
	"strings"
)

// SelectMode is how a selection extends: by character, word, logical line,
// or as a rectangle.
type SelectMode uint8

const (
	SelectChar SelectMode = iota
	SelectWord
	SelectLine
	SelectBlock
)

// Pos is a cell: an absolute row (see view.go) and a column.
type Pos struct {
	Row int64
	Col int
}

func (a Pos) before(b Pos) bool { return a.Row < b.Row || a.Row == b.Row && a.Col < b.Col }

type selection struct {
	active       bool
	mode         SelectMode
	anchor, head Pos
	// anchor's word or line bounds, so extending keeps the unit
	aFrom, aTo Pos
}

func (s *selection) clear() { s.active = false }

// bounds returns the selected cells, inclusive, in order.
func (s *selection) bounds() (Pos, Pos) {
	a, b := s.anchor, s.head
	if b.before(a) {
		a, b = b, a
	}
	return a, b
}

// wordChar reports characters that belong to a word for double-click: not
// space and not brackets, quotes or separators, so paths, URLs, image
// references and key=value pairs select whole.
func wordChar(r rune) bool {
	if r == 0 || r == ' ' || r == '\t' {
		return false
	}
	return !strings.ContainsRune("()[]{}<>'\"`,;|│", r)
}

// StartSelection begins a selection at p.
func (t *Terminal) StartSelection(p Pos, mode SelectMode) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p = t.clampPos(p)
	s := &t.sel
	*s = selection{active: true, mode: mode, anchor: p, head: p}
	switch mode {
	case SelectWord:
		s.aFrom, s.aTo = t.wordBounds(p)
		s.anchor, s.head = s.aFrom, s.aTo
	case SelectLine:
		s.aFrom, s.aTo = t.lineBounds(p)
		s.anchor, s.head = s.aFrom, s.aTo
	}
	t.allDirty = true
}

// ExtendSelection moves the selection's free end to p.
func (t *Terminal) ExtendSelection(p Pos) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.sel
	if !s.active {
		return
	}
	p = t.clampPos(p)
	switch s.mode {
	case SelectWord, SelectLine:
		from, to := t.wordBounds(p)
		if s.mode == SelectLine {
			from, to = t.lineBounds(p)
		}
		if from.before(s.aFrom) {
			s.anchor, s.head = s.aTo, from
		} else {
			s.anchor, s.head = s.aFrom, to
		}
	default:
		s.head = p
	}
	t.allDirty = true
}

// SelectAll selects everything kept.
func (t *Terminal) SelectAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sel = selection{active: true, mode: SelectChar, anchor: Pos{t.FirstRow(), 0}, head: Pos{t.EndRow() - 1, t.cols - 1}}
	t.allDirty = true
}

// ClearSelection drops the selection.
func (t *Terminal) ClearSelection() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sel.active {
		t.sel.clear()
		t.allDirty = true
	}
}

// HasSelection reports an active selection (caller holds the lock).
func (t *Terminal) HasSelection() bool { return t.sel.active }

// SelectionCols returns the selected columns [c0, c1) of absolute row
// (caller holds the lock).
func (t *Terminal) SelectionCols(row int64) (int, int, bool) {
	s := &t.sel
	if !s.active {
		return 0, 0, false
	}
	a, b := s.bounds()
	if row < a.Row || row > b.Row {
		return 0, 0, false
	}
	if s.mode == SelectBlock {
		c0, c1 := min(s.anchor.Col, s.head.Col), max(s.anchor.Col, s.head.Col)
		return c0, c1 + 1, true
	}
	c0, c1 := 0, t.cols
	if row == a.Row {
		c0 = a.Col
	}
	if row == b.Row {
		c1 = b.Col + 1
	}
	return c0, min(c1, t.cols), c0 < c1
}

func (t *Terminal) clampPos(p Pos) Pos {
	p.Row = min(max(p.Row, t.FirstRow()), t.EndRow()-1)
	p.Col = min(max(p.Col, 0), t.cols-1)
	return p
}

// rowAt copies a row into the terminal's scratch row view.
func (t *Terminal) rowAt(row int64) *RowView {
	if !t.CopyRow(row, &t.scratch) {
		clear(t.scratch.Cells)
		t.scratch.Wrapped = false
	}
	return &t.scratch
}

func (t *Terminal) wordBounds(p Pos) (Pos, Pos) {
	rv := t.rowAt(p.Row)
	if rv.Cells[p.Col].Attr&AttrWideCont != 0 && p.Col > 0 {
		p.Col--
	}
	in := wordChar(rv.Cells[p.Col].R)
	from, to := p, p
	// Left, crossing soft wraps.
	for {
		rv = t.rowAt(from.Row)
		c := from.Col - 1
		for c >= 0 && sameClass(rv.Cells[c].R, in, rv.Cells[c].Attr) {
			c--
		}
		if c >= 0 || from.Row <= t.FirstRow() {
			from.Col = c + 1
			break
		}
		prev := t.rowAt(from.Row - 1)
		if !prev.Wrapped || !sameClass(prev.Cells[t.cols-1].R, in, prev.Cells[t.cols-1].Attr) {
			from.Col = 0
			break
		}
		from = Pos{from.Row - 1, t.cols}
	}
	for {
		rv = t.rowAt(to.Row)
		c := to.Col + 1
		for c < t.cols && sameClass(rv.Cells[c].R, in, rv.Cells[c].Attr) {
			c++
		}
		if c < t.cols || !rv.Wrapped || to.Row+1 >= t.EndRow() {
			to.Col = c - 1
			break
		}
		next := t.rowAt(to.Row + 1)
		if !sameClass(next.Cells[0].R, in, next.Cells[0].Attr) {
			to.Col = t.cols - 1
			break
		}
		to = Pos{to.Row + 1, -1}
	}
	return from, to
}

func sameClass(r rune, word bool, a Attr) bool {
	if a&AttrWideCont != 0 {
		return true
	}
	return wordChar(r) == word
}

func (t *Terminal) lineBounds(p Pos) (Pos, Pos) {
	from, to := p.Row, p.Row
	for from > t.FirstRow() && t.rowAt(from-1).Wrapped {
		from--
	}
	for to+1 < t.EndRow() && t.rowAt(to).Wrapped {
		to++
	}
	return Pos{from, 0}, Pos{to, t.cols - 1}
}

// SelectedText returns the selection as text: soft-wrapped rows join
// without a newline, trailing blanks of each line are dropped, a block
// selection gives one line per row.
func (t *Terminal) SelectedText() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.sel.active {
		return ""
	}
	a, b := t.sel.bounds()
	var sb strings.Builder
	var line strings.Builder
	for row := a.Row; row <= b.Row; row++ {
		c0, c1, ok := t.SelectionCols(row)
		rv := t.rowAt(row)
		if ok {
			for x := c0; x < c1; x++ {
				if rv.Cells[x].Attr&AttrWideCont != 0 {
					continue
				}
				line.WriteString(rv.Text(x))
			}
		}
		// Trailing blanks go at the end of a logical line, not at a soft
		// wrap (the space before the wrap is part of the text).
		if row == b.Row || t.sel.mode == SelectBlock || !rv.Wrapped {
			sb.WriteString(strings.TrimRight(line.String(), " "))
			line.Reset()
			if row != b.Row {
				sb.WriteByte('\n')
			}
		}
	}
	return strings.TrimRight(sb.String(), "\n")
}
