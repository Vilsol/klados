package term

import "time"

// Rows are addressed absolutely: row FirstRow() is the oldest scrollback
// row still kept, ScreenTop() the screen's first row, EndRow() one past
// the screen's last. A row keeps its number while output scrolls it up
// into the scrollback; numbers change only on resize, reset and erase of
// the scrollback. The accessors below expect the caller to hold the lock
// (Lock/Unlock), as a widget does for one frame's reads.

// Size returns the grid size (takes the lock).
func (t *Terminal) Size() (cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cols, t.rows
}

// Cols and Rows are the grid size.
func (t *Terminal) Cols() int { return t.cols }
func (t *Terminal) Rows() int { return t.rows }

// FirstRow is the absolute number of the oldest kept row.
func (t *Terminal) FirstRow() int64 { return t.sb.evicted }

// ScreenTop is the absolute number of the screen's first row.
func (t *Terminal) ScreenTop() int64 { return t.sb.end() }

// EndRow is one past the last row.
func (t *Terminal) EndRow() int64 { return t.sb.end() + int64(t.rows) }

// ScrollbackLines is the number of logical lines in the scrollback.
func (t *Terminal) ScrollbackLines() int { return t.sb.Len() }

// ScrollbackBytes is the memory the scrollback accounts for.
func (t *Terminal) ScrollbackBytes() int { return t.sb.bytes }

// RowView is a copy of one row for drawing.
type RowView struct {
	Cells    []Cell
	Wrapped  bool
	Clusters map[int]string // multi-rune grapheme clusters by column; nil if none
}

// Text returns the text of column x.
func (rv *RowView) Text(x int) string {
	c := rv.Cells[x]
	if c.Attr&AttrCluster != 0 {
		if s, ok := rv.Clusters[x]; ok {
			return s
		}
	}
	if c.R == 0 {
		return " "
	}
	return string(c.R)
}

type decoded struct {
	cols     int
	cells    []Cell
	clusters map[int]string
	starts   []int
}

// decode returns a scrollback line's cells wrapped at the current width,
// from a small cache (drawing a scrolled-back screen decodes each line
// once).
func (t *Terminal) decode(k int) *decoded {
	l := t.sb.at(k)
	if t.decCache == nil || len(t.decCache) > 4096 {
		t.decCache = map[int64]*decoded{}
	}
	if d, ok := t.decCache[l.start]; ok && d.cols == t.cols {
		return d
	}
	d := &decoded{cols: t.cols, clusters: map[int]string{}}
	d.cells = l.Cells(nil, d.clusters)
	d.starts = wrapCells(d.cells, t.cols)
	t.decCache[l.start] = d
	return d
}

// CopyRow copies absolute row abs into rv (cells padded to Cols); false
// when the row is not kept.
func (t *Terminal) CopyRow(abs int64, rv *RowView) bool {
	rv.Wrapped = false
	clear(rv.Clusters)
	if cap(rv.Cells) < t.cols {
		rv.Cells = make([]Cell, t.cols)
	}
	rv.Cells = rv.Cells[:t.cols]
	top := t.sb.end()
	if abs >= top {
		y := int(abs - top)
		if y >= t.rows {
			return false
		}
		l := t.scr.lines[y]
		copy(rv.Cells, l.Cells)
		rv.Wrapped = l.Wrapped
		for x, s := range l.clusters {
			if rv.Clusters == nil {
				rv.Clusters = map[int]string{}
			}
			rv.Clusters[x] = s
		}
		return true
	}
	k, sub, ok := t.sb.find(abs)
	if !ok {
		return false
	}
	d := t.decode(k)
	clear(rv.Cells)
	if sub >= len(d.starts) {
		return true // a row the line had at push time but not at this width
	}
	s := d.starts[sub]
	e := len(d.cells)
	if sub+1 < len(d.starts) {
		e = d.starts[sub+1]
		rv.Wrapped = true
	} else if k == t.sb.Len()-1 && t.sb.open {
		rv.Wrapped = true // continues on the screen's first row
	}
	copy(rv.Cells, d.cells[s:e])
	for x, cl := range d.clusters {
		if x >= s && x < e {
			if rv.Clusters == nil {
				rv.Clusters = map[int]string{}
			}
			rv.Clusters[x-s] = cl
		}
	}
	return true
}

// CursorInfo is the cursor's state.
type CursorInfo struct {
	X, Y    int // screen position
	Visible bool
	Style   CursorStyle
	Blink   bool
	Set     bool // chosen by the program (DECSCUSR); otherwise the user's preference applies
}

// Cursor returns the cursor.
func (t *Terminal) Cursor() CursorInfo {
	return CursorInfo{X: t.cur.x, Y: t.cur.y, Visible: t.cursorVisible, Style: t.cursorStyle, Blink: t.cursorBlink, Set: t.cursorSet}
}

// Modes are the input-related modes a program set.
type Modes struct {
	AppCursor, AppKeypad   bool
	BracketedPaste         bool
	FocusEvents            bool
	AltScreen, AltScroll   bool
	ReverseVideo           bool
	Mouse                  MouseMode
	MouseEncoding          MouseEncoding
	Autowrap, Insert, Orig bool
}

// Modes returns the current modes.
func (t *Terminal) Modes() Modes {
	return Modes{
		AppCursor: t.appCursor, AppKeypad: t.appKeypad, BracketedPaste: t.bracketedPaste,
		FocusEvents: t.focusEvent, AltScreen: t.altActive, AltScroll: t.altScroll,
		ReverseVideo: t.reverseVideo, Mouse: t.mouse, MouseEncoding: t.mouseEnc,
		Autowrap: t.autowrap, Insert: t.insert, Orig: t.cur.origin,
	}
}

// Title is the window title the program set (OSC 0/2).
func (t *Terminal) Title() string { return t.title }

// Cwd is the working directory a shell reported (OSC 7).
func (t *Terminal) Cwd() string { return t.cwd }

// Palette is the current 256-colour palette (OSC 4 may change it).
func (t *Terminal) Palette() *Palette { return &t.palette }

// SetTheme changes the colours: those by number, in place of what a program
// made of them, and what the terminal answers when asked for its own.
func (t *Terminal) SetTheme(p Palette, fg, bg, cursor uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.theme, t.palette = p, p
	t.opt.DefaultFg, t.opt.DefaultBg, t.opt.CursorColor = fg, bg, cursor
	t.allDirty = true
}

// Synchronized reports that the program is inside a synchronized update
// (mode 2026): a renderer should keep showing the previous frame. It
// expires after a second, so a program that never ends it cannot freeze
// the display.
func (t *Terminal) Synchronized() bool {
	return !t.syncUntil.IsZero() && time.Now().Before(t.syncUntil)
}
