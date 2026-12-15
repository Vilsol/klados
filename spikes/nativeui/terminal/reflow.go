package terminal

// Resize changes the grid. The main screen reflows: soft-wrapped logical
// lines are re-wrapped at the new width, rows that no longer fit move to
// the scrollback, and when the screen grows taller lines come back from
// the scrollback, as in xterm.js and kitty. The cursor keeps its place in
// its logical line. The alternate screen is cut or padded (full-screen
// programs redraw on SIGWINCH). Selection and search results are dropped.
func (t *Terminal) Resize(cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cols, rows = max(cols, 2), max(rows, 1)
	if cols == t.cols && rows == t.rows {
		return
	}
	// The main screen's cursor: the live one, or the one 1049 saved.
	mc := &t.cur
	if t.altActive {
		mc = &t.savedMain
	}
	t.reflowMain(cols, rows, mc)
	if t.main.savedValid && !t.altActive {
		t.main.saved.x = min(t.main.saved.x, cols-1)
		t.main.saved.y = min(t.main.saved.y, rows-1)
	}
	// Alternate screen: cut or pad.
	alt := t.alt.lines
	for _, l := range alt {
		l.resize(cols)
	}
	switch {
	case rows < len(alt):
		alt = alt[:rows]
	default:
		for len(alt) < rows {
			alt = append(alt, newLine(cols, ColorDefault))
		}
	}
	t.alt.lines = alt
	if t.altActive {
		t.scr = t.alt
		t.cur.x, t.cur.y = min(t.cur.x, cols-1), min(t.cur.y, rows-1)
	} else {
		t.scr = t.main
	}
	t.alt.saved.x, t.alt.saved.y = min(t.alt.saved.x, cols-1), min(t.alt.saved.y, rows-1)

	t.cols, t.rows = cols, rows
	t.top, t.bottom = 0, rows-1
	old := t.tabs
	t.resetTabs()
	copy(t.tabs, old)
	t.dirty = make([]bool, rows)
	t.allDirty = true
	t.lastOK = false
	t.sel.clear()
	t.search.invalidate()
	t.decCache = nil
	t.version++
}

// logical is a logical line being reflowed.
type logical struct {
	cells    []Cell
	clusters map[int]string
}

func (lg *logical) addRow(l *Line, n int) {
	base := len(lg.cells)
	lg.cells = append(lg.cells, l.Cells[:n]...)
	for x, s := range l.clusters {
		if x < n {
			if lg.clusters == nil {
				lg.clusters = map[int]string{}
			}
			lg.clusters[base+x] = s
		}
	}
}

func (lg *logical) trimmedLen() int {
	n := len(lg.cells)
	for n > 0 && lg.cells[n-1].Blank() {
		n--
	}
	return n
}

func (t *Terminal) reflowMain(cols, rows int, cur *cursorState) {
	var lines []logical
	curLine, curOff := -1, 0

	// A soft-wrapped line that started in the scrollback continues on the
	// first row: take it back.
	if open, ok := t.sb.popOpen(); ok {
		var lg logical
		lg.clusters = map[int]string{}
		lg.cells = open.Cells(nil, lg.clusters)
		lines = append(lines, lg)
	} else {
		lines = append(lines, logical{})
	}
	for y, l := range t.main.lines {
		lg := &lines[len(lines)-1]
		n := len(l.Cells)
		// A row that wrapped because a wide character did not fit ends in
		// a filler blank that is not part of the text.
		if l.Wrapped && y+1 < len(t.main.lines) && n > 0 && l.Cells[n-1].Blank() &&
			t.main.lines[y+1].Cells[0].Attr&AttrWide != 0 {
			n--
		}
		if y == cur.y {
			curLine, curOff = len(lines)-1, len(lg.cells)+min(cur.x, n)
			if cur.x >= n {
				curOff = len(lg.cells) + cur.x
			}
		}
		lg.addRow(l, n)
		if !l.Wrapped && y+1 < len(t.main.lines) {
			lines = append(lines, logical{})
		}
	}

	// Drop blank lines below the cursor.
	last := len(lines) - 1
	for last > curLine && lines[last].trimmedLen() == 0 {
		last--
	}
	lines = lines[:last+1]

	// Re-wrap.
	var out []*Line
	curRow, curCol, curPend := 0, 0, false
	for i := range lines {
		lg := &lines[i]
		n := lg.trimmedLen()
		if i == curLine {
			n = max(n, min(curOff, len(lg.cells)))
		}
		cells := lg.cells[:n]
		starts := wrapCells(cells, cols)
		for r, s := range starts {
			e := len(cells)
			if r+1 < len(starts) {
				e = starts[r+1]
			}
			nl := newLine(cols, ColorDefault)
			copy(nl.Cells, cells[s:e])
			for x, cl := range lg.clusters {
				if x >= s && x < e {
					if nl.clusters == nil {
						nl.clusters = map[int]string{}
					}
					nl.clusters[x-s] = cl
				}
			}
			nl.Wrapped = r+1 < len(starts)
			if i == curLine && curOff >= s && (curOff < e || r+1 == len(starts)) {
				curRow, curCol = len(out), min(curOff-s, cols-1)
				// Just past a full row: the pending-wrap position.
				curPend = curOff-s >= cols
			}
			out = append(out, nl)
		}
	}
	if curLine < 0 {
		curRow, curCol = min(cur.y, max(len(out)-1, 0)), min(cur.x, cols-1)
	}

	t.sb.setCols(cols)
	// Too many rows: move rows above the cursor to the scrollback, then cut
	// from the bottom.
	if extra := len(out) - rows; extra > 0 {
		up := min(extra, curRow)
		for _, l := range out[:up] {
			t.sb.pushRow(l, cols)
		}
		out = out[up:]
		curRow -= up
		if len(out) > rows {
			out = out[:rows]
		}
	}
	// Room to spare: bring whole lines back from the scrollback.
	for len(out) < rows && t.sb.Len() > 0 && !t.sb.open {
		l := t.sb.at(t.sb.Len() - 1)
		need := int(l.rowsAt(cols))
		if len(out)+need > rows {
			break
		}
		sl := t.sb.popLast()
		clusters := map[int]string{}
		cells := sl.Cells(nil, clusters)
		starts := wrapCells(cells, cols)
		back := make([]*Line, 0, len(starts))
		for r, s := range starts {
			e := len(cells)
			if r+1 < len(starts) {
				e = starts[r+1]
			}
			nl := newLine(cols, ColorDefault)
			copy(nl.Cells, cells[s:e])
			for x, cl := range clusters {
				if x >= s && x < e {
					if nl.clusters == nil {
						nl.clusters = map[int]string{}
					}
					nl.clusters[x-s] = cl
				}
			}
			nl.Wrapped = r+1 < len(starts)
			back = append(back, nl)
		}
		out = append(back, out...)
		curRow += len(back)
	}
	for len(out) < rows {
		out = append(out, newLine(cols, ColorDefault))
	}
	t.main.lines = out
	cur.x, cur.y = curCol, curRow
	cur.wrapPending = curPend && t.autowrap
}
