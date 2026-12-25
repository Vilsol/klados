package term

import (
	"context"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/ui/term/vtparse"
)

// CursorStyle is the cursor shape DECSCUSR selects.
type CursorStyle uint8

const (
	CursorBlock CursorStyle = iota
	CursorUnderline
	CursorBar
)

// MouseMode is the mouse reporting a program asked for.
type MouseMode uint8

const (
	MouseOff       MouseMode = iota
	MouseX10                 // 9: presses only
	MouseClicks              // 1000: presses and releases
	MouseDrag                // 1002: and motion while a button is down
	MouseMotionAll           // 1003: and all motion
)

// MouseEncoding is how reports are encoded.
type MouseEncoding uint8

const (
	MouseEncX10 MouseEncoding = iota
	MouseEncUTF8
	MouseEncSGR
	MouseEncURXVT
)

// Options configure a Terminal.
type Options struct {
	Cols, Rows int
	// ScrollbackLines and ScrollbackBytes bound the scrollback (defaults
	// 100,000 logical lines and 64 MiB, whichever is reached first; a
	// negative ScrollbackLines disables it).
	ScrollbackLines int
	ScrollbackBytes int
	// Reply receives the terminal's answers to queries (device attributes,
	// cursor position, colour queries) and must not block for long. It is
	// called with the terminal locked.
	Reply func([]byte)
	// OnTitle, OnBell and OnClipboard are called with the terminal locked.
	OnTitle func(string)
	OnBell  func()
	// OnClipboard receives OSC 52 clipboard writes; nil ignores them (the
	// default: output from a remote program must not set the clipboard
	// unless the user allowed it). Reads are never answered.
	OnClipboard func(text string)
	// Colours reported to OSC 10/11/12 queries (0xRRGGBB).
	DefaultFg, DefaultBg, CursorColor uint32
}

type charset uint8

const (
	csASCII charset = iota
	csDECGraphics
	csUK
)

type cursorState struct {
	x, y        int
	pen         Pen
	wrapPending bool
	origin      bool
	charsets    [4]charset
	gl          int
}

type screen struct {
	lines      []*Line
	saved      cursorState
	savedValid bool
}

// Terminal is the emulator. All methods lock it, except the ones named as
// needing the caller to hold the lock (the widget reads rows that way).
type Terminal struct {
	mu  sync.Mutex
	opt Options
	p   vtparse.Parser

	cols, rows int
	main, alt  *screen
	scr        *screen
	altActive  bool
	cur        cursorState
	savedMain  cursorState // cursor saved by mode 1049

	top, bottom int // scroll region, inclusive
	tabs        []bool

	// modes
	autowrap, insert, lnm      bool
	cursorVisible              bool
	appCursor, appKeypad       bool
	bracketedPaste, focusEvent bool
	reverseVideo, altScroll    bool
	mouse                      MouseMode
	mouseEnc                   MouseEncoding
	cursorStyle                CursorStyle
	cursorBlink                bool
	cursorSet                  bool // a program chose the cursor (DECSCUSR)
	syncUntil                  time.Time

	title   string
	cwd     string
	theme   Palette // without what a program changed
	palette Palette
	links   linkTable

	sb *scrollback

	// damage
	dirty    []bool
	allDirty bool
	version  uint64

	// last printed cell, for combining characters
	lastX, lastY int
	lastOK       bool
	lastZWJ      bool

	sel      selection
	decCache map[int64]*decoded
	scratch  RowView
	search   searchState

	// Bytes counts everything written, for throughput figures.
	Bytes int64
}

// New makes a terminal of opt.Cols x opt.Rows (default 80x24).
func New(opt Options) *Terminal {
	if opt.Cols <= 0 {
		opt.Cols = 80
	}
	if opt.Rows <= 0 {
		opt.Rows = 24
	}
	if opt.ScrollbackLines == 0 {
		opt.ScrollbackLines = 100_000
	}
	if opt.ScrollbackBytes <= 0 {
		opt.ScrollbackBytes = 64 << 20
	}
	if opt.DefaultFg == 0 && opt.DefaultBg == 0 {
		opt.DefaultFg, opt.DefaultBg, opt.CursorColor = 0xe2e8f0, 0x0f172a, 0x3b82f6
	}
	t := &Terminal{opt: opt, theme: DefaultPalette, palette: DefaultPalette}
	t.p.H = (*emu)(t)
	lines := max(opt.ScrollbackLines, 0)
	t.sb = newScrollback(lines, opt.ScrollbackBytes, opt.Cols)
	t.reset(opt.Cols, opt.Rows)
	return t
}

func (t *Terminal) reset(cols, rows int) {
	t.cols, t.rows = cols, rows
	t.main = &screen{lines: make([]*Line, rows)}
	t.alt = &screen{lines: make([]*Line, rows)}
	for i := range rows {
		t.main.lines[i] = newLine(cols, ColorDefault)
		t.alt.lines[i] = newLine(cols, ColorDefault)
	}
	t.scr = t.main
	t.altActive = false
	t.cur = cursorState{}
	t.top, t.bottom = 0, rows-1
	t.autowrap, t.cursorVisible = true, true
	t.insert, t.lnm, t.appCursor, t.appKeypad = false, false, false, false
	t.bracketedPaste, t.focusEvent, t.reverseVideo, t.altScroll = false, false, false, false
	t.mouse, t.mouseEnc = MouseOff, MouseEncX10
	t.cursorStyle, t.cursorBlink, t.cursorSet = CursorBlock, false, false
	t.syncUntil = time.Time{}
	t.palette = t.theme
	t.resetTabs()
	t.dirty = make([]bool, rows)
	t.allDirty = true
	t.lastOK = false
	t.version++
}

func (t *Terminal) resetTabs() {
	t.tabs = make([]bool, t.cols)
	for x := 8; x < t.cols; x += 8 {
		t.tabs[x] = true
	}
}

// Lock and Unlock guard the terminal for a reader that walks rows (the
// widget's draw); Write takes the lock itself.
func (t *Terminal) Lock()   { t.mu.Lock() }
func (t *Terminal) Unlock() { t.mu.Unlock() }

// piece is how much output is parsed at once, so that who draws gets its turn: up
// to a thousand lines, less than a millisecond.
const piece = 4 << 10

// Write parses program output.
func (t *Terminal) Write(p []byte) (int, error) {
	for part := range slices.Chunk(p, piece) {
		t.feed(part)
	}
	return len(p), nil
}

// feed parses a piece. One that klados panics at leaves an empty screen, as a reset of
// the terminal does: the shell goes on.
func (t *Terminal) feed(part []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer caught.Panic(context.Background(), "reading what a program in a shell writes", func(error) {
		t.p = vtparse.Parser{H: t.p.H}
		t.reset(t.cols, t.rows)
	})
	t.Bytes += int64(len(part))
	t.version++
	t.p.Feed(part)
}

// WriteString is Write for a string.
func (t *Terminal) WriteString(s string) (int, error) { return t.Write([]byte(s)) }

// Version changes whenever anything visible may have changed (caller holds
// the lock or accepts a racy read through VersionLocked).
func (t *Terminal) Version() uint64 { return t.version }

// markDirty records that screen row y changed. A selection over a row
// whose content changes is dropped, as in xterm.
func (t *Terminal) markDirty(y int) {
	if y >= 0 && y < len(t.dirty) {
		t.dirty[y] = true
		if t.sel.active {
			abs := t.sb.end() + int64(y)
			if a, b := t.sel.bounds(); abs >= a.Row && abs <= b.Row {
				t.sel.clear()
				t.allDirty = true
			}
		}
	}
}

func (t *Terminal) markRange(a, b int) {
	for y := max(a, 0); y <= b && y < len(t.dirty); y++ {
		t.markDirty(y)
	}
}

// markMoved records rows whose content only moved up into the scrollback:
// absolute row numbers, and so a selection, stay valid.
func (t *Terminal) markMoved(a, b int) {
	for y := max(a, 0); y <= b && y < len(t.dirty); y++ {
		t.dirty[y] = true
	}
}

// TakeDamage copies the dirty screen rows into dst (grown to Rows) and
// clears them; full reports that everything must be redrawn (resize, screen
// switch, reverse video). Caller holds the lock.
func (t *Terminal) TakeDamage(dst []bool) ([]bool, bool) {
	if cap(dst) < t.rows {
		dst = make([]bool, t.rows)
	}
	dst = dst[:t.rows]
	copy(dst, t.dirty)
	full := t.allDirty
	clear(t.dirty)
	t.allDirty = false
	return dst, full
}

func (t *Terminal) reply(s string) {
	if t.opt.Reply != nil {
		t.opt.Reply([]byte(s))
	}
}

func (t *Terminal) line(y int) *Line { return t.scr.lines[y] }

// --- cursor movement ---

func (t *Terminal) clampCursor() {
	t.cur.x = min(max(t.cur.x, 0), t.cols-1)
	lo, hi := 0, t.rows-1
	if t.cur.origin {
		lo, hi = t.top, t.bottom
	}
	t.cur.y = min(max(t.cur.y, lo), hi)
}

func (t *Terminal) moveTo(x, y int) {
	t.markDirty(t.cur.y)
	if t.cur.origin {
		y += t.top
	}
	t.cur.x, t.cur.y = x, y
	t.cur.wrapPending = false
	t.clampCursor()
	t.markDirty(t.cur.y)
	t.lastOK = false
}

// moveRel moves within the scroll region's vertical bounds when the cursor
// is inside it (CUU/CUD stop at the margins).
func (t *Terminal) moveRel(dx, dy int) {
	t.markDirty(t.cur.y)
	x, y := t.cur.x+dx, t.cur.y+dy
	lo, hi := 0, t.rows-1
	if t.cur.y >= t.top && t.cur.y <= t.bottom {
		lo, hi = t.top, t.bottom
	}
	t.cur.x = min(max(x, 0), t.cols-1)
	t.cur.y = min(max(y, lo), hi)
	t.cur.wrapPending = false
	t.markDirty(t.cur.y)
	t.lastOK = false
}

// --- scrolling ---

func (t *Terminal) scrollUp(n int) {
	if n <= 0 {
		return
	}
	n = min(n, t.bottom-t.top+1)
	lines := t.scr.lines
	bg := t.cur.pen.Bg
	history := t.top == 0 && !t.altActive
	for i := 0; i < n; i++ {
		l := lines[t.top]
		if history {
			t.sb.pushRow(l, t.cols)
			if t.sb.Len() > 0 {
				delete(t.decCache, t.sb.at(t.sb.Len()-1).start)
			}
		}
		copy(lines[t.top:t.bottom], lines[t.top+1:t.bottom+1])
		l.Wrapped = false
		l.clusters = nil
		l.clear(0, t.cols, bg)
		lines[t.bottom] = l
	}
	if history && t.bottom == t.rows-1 {
		t.markMoved(t.top, t.bottom)
	} else {
		t.markRange(t.top, t.bottom)
	}
}

func (t *Terminal) scrollDown(n int) {
	if n <= 0 {
		return
	}
	n = min(n, t.bottom-t.top+1)
	lines := t.scr.lines
	bg := t.cur.pen.Bg
	for i := 0; i < n; i++ {
		l := lines[t.bottom]
		copy(lines[t.top+1:t.bottom+1], lines[t.top:t.bottom])
		l.Wrapped = false
		l.clusters = nil
		l.clear(0, t.cols, bg)
		lines[t.top] = l
	}
	if t.top > 0 {
		t.line(t.top - 1).Wrapped = false
	}
	t.markRange(t.top, t.bottom)
}

func (t *Terminal) index() {
	if t.cur.y == t.bottom {
		t.scrollUp(1)
	} else if t.cur.y < t.rows-1 {
		t.markDirty(t.cur.y)
		t.cur.y++
		t.markDirty(t.cur.y)
	}
	t.cur.wrapPending = false
}

func (t *Terminal) reverseIndex() {
	if t.cur.y == t.top {
		t.scrollDown(1)
	} else if t.cur.y > 0 {
		t.markDirty(t.cur.y)
		t.cur.y--
		t.markDirty(t.cur.y)
	}
	t.cur.wrapPending = false
}

// wrap moves to the start of the next row for autowrap, marking the row a
// soft wrap.
func (t *Terminal) wrap() {
	t.line(t.cur.y).Wrapped = true
	t.index()
	t.cur.x = 0
}

// --- printing ---

var decGraphics = [128]rune{
	'`': '◆', 'a': '▒', 'b': '␉', 'c': '␌', 'd': '␍', 'e': '␊', 'f': '°', 'g': '±',
	'h': '␤', 'i': '␋', 'j': '┘', 'k': '┐', 'l': '┌', 'm': '└', 'n': '┼', 'o': '⎺',
	'p': '⎻', 'q': '─', 'r': '⎼', 's': '⎽', 't': '├', 'u': '┤', 'v': '┴', 'w': '┬',
	'x': '│', 'y': '≤', 'z': '≥', '{': 'π', '|': '≠', '}': '£', '~': '·',
}

func (t *Terminal) mapCharset(c byte) rune {
	switch t.cur.charsets[t.cur.gl] {
	case csDECGraphics:
		if r := decGraphics[c]; r != 0 {
			return r
		}
	case csUK:
		if c == '#' {
			return '£'
		}
	}
	return rune(c)
}

// printASCII writes a run of single-width characters, the hot path.
func (t *Terminal) printASCII(b []byte) {
	if t.cur.charsets[t.cur.gl] != csASCII {
		for _, c := range b {
			t.printRune(t.mapCharset(c))
		}
		return
	}
	pen := t.cur.pen
	for len(b) > 0 {
		if t.cur.wrapPending {
			if t.autowrap {
				t.wrap()
			}
			t.cur.wrapPending = false
		}
		l := t.line(t.cur.y)
		x := t.cur.x
		n := min(len(b), t.cols-x)
		if !t.autowrap && len(b) > n {
			// Without autowrap the rest overwrites the last column: only
			// the final character of the excess survives.
			b = append(b[:n-1:n-1], b[len(b)-1])
		}
		if t.insert {
			t.insertCells(x, n)
		}
		l.fixWideAt(x)
		l.fixWideAt(x + n - 1)
		cells := l.Cells[x : x+n]
		if l.clusters != nil {
			for i := x; i < x+n; i++ {
				delete(l.clusters, i)
			}
		}
		for i, c := range b[:n] {
			cells[i] = Cell{R: rune(c), Fg: pen.Fg, Bg: pen.Bg, Attr: pen.Attr, Link: pen.Link}
		}
		t.markDirty(t.cur.y)
		t.lastX, t.lastY, t.lastOK = x+n-1, t.cur.y, true
		b = b[n:]
		if x+n >= t.cols {
			t.cur.x = t.cols - 1
			t.cur.wrapPending = t.autowrap
			if !t.autowrap {
				b = nil
			}
		} else {
			t.cur.x = x + n
		}
	}
}

// printRune writes one non-ASCII character, joining it to the previous
// cell when it continues a grapheme cluster (combining marks, ZWJ
// sequences, variation selectors, flags, skin tones).
func (t *Terminal) printRune(r rune) {
	w := runeWidth(r)
	if t.lastOK && (t.lastZWJ || mayJoin(r, w)) && t.combine(r) {
		t.lastZWJ = r == 0x200D
		return
	}
	t.lastZWJ = false
	if w == 0 {
		return // a zero-width character with nothing to join
	}
	if t.cur.wrapPending {
		if t.autowrap {
			t.wrap()
		}
		t.cur.wrapPending = false
	}
	if w == 2 && t.cur.x == t.cols-1 {
		if t.autowrap {
			l := t.line(t.cur.y)
			l.fixWideAt(t.cur.x)
			l.clearCluster(t.cur.x)
			l.Cells[t.cur.x] = Cell{Bg: t.cur.pen.Bg}
			t.wrap()
		} else {
			return
		}
	}
	if w == 2 && t.cols < 2 {
		return
	}
	x := t.cur.x
	if t.insert {
		t.insertCells(x, w)
	}
	l := t.line(t.cur.y)
	l.fixWideAt(x)
	if w == 2 {
		l.fixWideAt(x + 1)
	}
	l.clearCluster(x)
	c := t.cur.pen.Cell(r)
	if w == 2 {
		c.Attr |= AttrWide
		l.clearCluster(x + 1)
		l.Cells[x+1] = Cell{Fg: c.Fg, Bg: c.Bg, Attr: t.cur.pen.Attr | AttrWideCont, Link: c.Link}
	}
	l.Cells[x] = c
	t.markDirty(t.cur.y)
	t.lastX, t.lastY, t.lastOK = x, t.cur.y, true
	if x+w >= t.cols {
		t.cur.x = t.cols - 1
		t.cur.wrapPending = t.autowrap
	} else {
		t.cur.x = x + w
	}
}

// mayJoin is a cheap test for characters that can continue a grapheme
// cluster: zero-width ones (combining marks, ZWJ, variation selectors),
// regional indicators (flags) and emoji modifiers. Anything after a ZWJ
// is tried too (lastZWJ).
func mayJoin(r rune, w int) bool {
	return w == 0 || (r >= 0x1F1E6 && r <= 0x1F1FF) || (r >= 0x1F3FB && r <= 0x1F3FF)
}

// maxCluster is how many bytes a cell holds. What more there is of a character is
// left out; the longest emoji have 35.
const maxCluster = 128

// combine joins r to the last printed cell when the two form one grapheme
// cluster; a cluster that becomes wide (emoji presentation) widens the cell
// when the next column is free to take.
func (t *Terminal) combine(r rune) bool {
	if t.lastY >= t.rows || t.lastX >= t.cols {
		return false
	}
	l := t.line(t.lastY)
	c := &l.Cells[t.lastX]
	if c.R == 0 || c.Attr&AttrWideCont != 0 {
		return false
	}
	prev, ok := l.Cluster(t.lastX)
	if !ok {
		prev = string(c.R)
	}
	if len(prev) > maxCluster {
		return true
	}
	var buf [64]byte
	s := append(append(buf[:0], prev...), string(r)...)
	cl, rest, w, _ := uniseg.FirstGraphemeClusterInString(string(s), -1)
	if rest != "" || len(cl) != len(s) {
		return false
	}
	l.setCluster(t.lastX, cl)
	if w >= 2 && c.Attr&AttrWide == 0 && t.lastX+1 < t.cols {
		n := &l.Cells[t.lastX+1]
		l.clearCluster(t.lastX + 1)
		*n = Cell{Fg: c.Fg, Bg: c.Bg, Attr: c.Attr&styleMask | AttrWideCont, Link: c.Link}
		c.Attr |= AttrWide
		if t.cur.y == t.lastY && t.cur.x == t.lastX+1 {
			if t.cur.x+1 >= t.cols {
				t.cur.wrapPending = t.autowrap
			} else {
				t.cur.x++
			}
		}
	}
	t.markDirty(t.lastY)
	return true
}

// --- editing ---

func (t *Terminal) insertCells(x, n int) {
	l := t.line(t.cur.y)
	n = min(n, t.cols-x)
	// A wide character starting at x moves intact; one split at x breaks,
	// and so does one pushed half off the right edge.
	if l.Cells[x].Attr&AttrWideCont != 0 {
		l.fixWideAt(x)
	}
	l.fixWideAt(t.cols - n)
	shiftClusters(l, x, n, t.cols)
	copy(l.Cells[x+n:], l.Cells[x:t.cols-n])
	l.clear(x, x+n, t.cur.pen.Bg)
	t.markDirty(t.cur.y)
}

func (t *Terminal) deleteCells(n int) {
	x := t.cur.x
	l := t.line(t.cur.y)
	n = min(n, t.cols-x)
	// A wide character cut by either edge of the deleted range breaks; one
	// that starts at x+n moves intact.
	if l.Cells[x].Attr&AttrWideCont != 0 || (n == 1 && l.Cells[x].Attr&AttrWide != 0) {
		l.fixWideAt(x)
	}
	if x+n < t.cols && l.Cells[x+n].Attr&AttrWideCont != 0 {
		l.fixWideAt(x + n)
	}
	shiftClusters(l, x+n, -n, t.cols)
	copy(l.Cells[x:], l.Cells[x+n:])
	l.clear(t.cols-n, t.cols, t.cur.pen.Bg)
	t.markDirty(t.cur.y)
}

// shiftClusters moves cluster entries at columns >= from by d.
func shiftClusters(l *Line, from, d, cols int) {
	if len(l.clusters) == 0 {
		return
	}
	m := make(map[int]string, len(l.clusters))
	for x, s := range l.clusters {
		switch {
		case x < from:
			if d < 0 && x >= from+d {
				continue // deleted
			}
			m[x] = s
		case x+d >= 0 && x+d < cols:
			m[x+d] = s
		}
	}
	l.clusters = m
}

func (t *Terminal) eraseLine(mode int) {
	l := t.line(t.cur.y)
	x := t.cur.x
	switch mode {
	case 0:
		l.fixWideAt(x)
		l.clear(x, t.cols, t.cur.pen.Bg)
		l.Wrapped = false
	case 1:
		l.fixWideAt(x)
		l.clear(0, x+1, t.cur.pen.Bg)
	case 2:
		l.clear(0, t.cols, t.cur.pen.Bg)
		l.Wrapped = false
	}
	t.markDirty(t.cur.y)
}

// Clear empties the screen and the scrollback and homes the cursor, as
// the panel's Clear button does today (xterm.js clear()). Programs keep
// their modes.
func (t *Terminal) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.eraseDisplay(3)
	t.eraseDisplay(2)
	t.cur.x, t.cur.y, t.cur.wrapPending = 0, 0, false
	t.allDirty = true
	t.version++
}

func (t *Terminal) eraseDisplay(mode int) {
	bg := t.cur.pen.Bg
	switch mode {
	case 0:
		t.eraseLine(0)
		for y := t.cur.y + 1; y < t.rows; y++ {
			t.line(y).clear(0, t.cols, bg)
			t.line(y).Wrapped = false
		}
		t.markRange(t.cur.y, t.rows-1)
	case 1:
		t.eraseLine(1)
		for y := 0; y < t.cur.y; y++ {
			t.line(y).clear(0, t.cols, bg)
			t.line(y).Wrapped = false
		}
		t.markRange(0, t.cur.y)
	case 2:
		for y := 0; y < t.rows; y++ {
			t.line(y).clear(0, t.cols, bg)
			t.line(y).Wrapped = false
		}
		t.markRange(0, t.rows-1)
	case 3:
		// Erase saved lines.
		lines, bytes := t.sb.maxLines, t.sb.maxBytes
		ev := t.sb.end()
		t.sb = newScrollback(lines, bytes, t.cols)
		t.sb.evicted = ev
		t.sel.clear()
		t.allDirty = true
	}
}

func (t *Terminal) insertLines(n int) {
	if t.cur.y < t.top || t.cur.y > t.bottom {
		return
	}
	top := t.top
	t.top = t.cur.y
	t.scrollDown(n)
	t.top = top
	t.cur.x = 0
	t.cur.wrapPending = false
}

func (t *Terminal) deleteLines(n int) {
	if t.cur.y < t.top || t.cur.y > t.bottom {
		return
	}
	top := t.top
	t.top = t.cur.y
	// Deleted lines never go to the scrollback.
	alt := t.altActive
	t.altActive = true
	t.scrollUp(n)
	t.altActive = alt
	t.top = top
	t.cur.x = 0
	t.cur.wrapPending = false
}

func (t *Terminal) eraseChars(n int) {
	l := t.line(t.cur.y)
	x := t.cur.x
	n = min(n, t.cols-x)
	l.fixWideAt(x)
	l.fixWideAt(x + n - 1)
	l.clear(x, x+n, t.cur.pen.Bg)
	t.markDirty(t.cur.y)
}

// repeat prints the last printed character n more times (REP).
func (t *Terminal) repeat(n int) {
	if !t.lastOK {
		return
	}
	l := t.line(t.lastY)
	c := l.Cells[t.lastX]
	if c.R == 0 {
		return
	}
	s, cluster := l.Cluster(t.lastX)
	n = min(n, t.cols*t.rows)
	for range n {
		if c.R < utf8.RuneSelf && !cluster {
			t.printASCII([]byte{byte(c.R)})
			continue
		}
		if cluster {
			for _, r := range s {
				t.printRune(r)
			}
			continue
		}
		t.printRune(c.R)
	}
}

// --- tabs ---

func (t *Terminal) tabForward(n int) {
	t.markDirty(t.cur.y)
	for ; n > 0; n-- {
		x := t.cur.x + 1
		for x < t.cols-1 && !t.tabs[x] {
			x++
		}
		t.cur.x = min(x, t.cols-1)
	}
	t.cur.wrapPending = false
}

func (t *Terminal) tabBack(n int) {
	for ; n > 0; n-- {
		x := t.cur.x - 1
		for x > 0 && !t.tabs[x] {
			x--
		}
		t.cur.x = max(x, 0)
	}
	t.cur.wrapPending = false
}

// --- modes and screens ---

func (t *Terminal) saveCursor() {
	t.scr.saved = t.cur
	t.scr.savedValid = true
}

func (t *Terminal) restoreCursor() {
	t.markDirty(t.cur.y)
	if t.scr.savedValid {
		t.cur = t.scr.saved
	} else {
		t.cur = cursorState{}
	}
	t.clampCursor()
	t.markDirty(t.cur.y)
	t.lastOK = false
}

func (t *Terminal) setAlt(on, clearIt bool) {
	if on == t.altActive {
		if on && clearIt {
			t.clearScreen(t.alt)
		}
		return
	}
	if on {
		t.scr = t.alt
		if clearIt {
			t.clearScreen(t.alt)
		}
	} else {
		t.scr = t.main
	}
	t.altActive = on
	t.sel.clear()
	t.allDirty = true
	t.lastOK = false
}

func (t *Terminal) clearScreen(s *screen) {
	for _, l := range s.lines {
		l.clear(0, t.cols, ColorDefault)
		l.Wrapped = false
	}
}

func (t *Terminal) softReset() {
	t.cursorVisible = true
	t.insert, t.cur.origin, t.autowrap = false, false, true
	t.appCursor, t.appKeypad = false, false
	t.top, t.bottom = 0, t.rows-1
	t.cur.pen = Pen{}
	t.cur.charsets = [4]charset{}
	t.cur.gl = 0
	t.main.saved, t.alt.saved = cursorState{}, cursorState{}
	t.cur.wrapPending = false
}

func (t *Terminal) setMode(private bool, mode int, on bool) {
	if !private {
		switch mode {
		case 4:
			t.insert = on
		case 20:
			t.lnm = on
		}
		return
	}
	switch mode {
	case 1:
		t.appCursor = on
	case 3:
		// DECCOLM: the width stays (a window does not resize itself), but
		// the side effects a VT100 has are kept, as tmux does: clear, reset
		// the margins, home. vttest and `reset` rely on them.
		t.top, t.bottom = 0, t.rows-1
		t.eraseDisplay(2)
		t.moveTo(0, 0)
	case 5:
		if t.reverseVideo != on {
			t.reverseVideo = on
			t.allDirty = true
		}
	case 6:
		t.cur.origin = on
		t.moveTo(0, 0)
	case 7:
		t.autowrap = on
		if !on {
			t.cur.wrapPending = false
		}
	case 9:
		t.setMouse(MouseX10, on)
	case 12:
		t.cursorBlink = on
	case 25:
		t.cursorVisible = on
		t.markDirty(t.cur.y)
	case 47, 1047:
		if !on && mode == 1047 && t.altActive {
			t.clearScreen(t.alt)
		}
		t.setAlt(on, false)
	case 1048:
		if on {
			t.saveCursor()
		} else {
			t.restoreCursor()
		}
	case 1049:
		if on {
			if !t.altActive {
				t.savedMain = t.cur
			}
			t.setAlt(true, true)
		} else if t.altActive {
			t.setAlt(false, false)
			t.markDirty(t.cur.y)
			t.cur = t.savedMain
			t.clampCursor()
		}
	case 1000:
		t.setMouse(MouseClicks, on)
	case 1002:
		t.setMouse(MouseDrag, on)
	case 1003:
		t.setMouse(MouseMotionAll, on)
	case 1004:
		t.focusEvent = on
	case 1005:
		t.setMouseEnc(MouseEncUTF8, on)
	case 1006:
		t.setMouseEnc(MouseEncSGR, on)
	case 1015:
		t.setMouseEnc(MouseEncURXVT, on)
	case 1007:
		t.altScroll = on
	case 2004:
		t.bracketedPaste = on
	case 2026:
		if on {
			t.syncUntil = time.Now().Add(time.Second)
		} else {
			t.syncUntil = time.Time{}
		}
	}
}

func (t *Terminal) setMouse(m MouseMode, on bool) {
	if on {
		t.mouse = m
	} else if t.mouse == m {
		t.mouse = MouseOff
	}
}

func (t *Terminal) setMouseEnc(e MouseEncoding, on bool) {
	if on {
		t.mouseEnc = e
	} else if t.mouseEnc == e {
		t.mouseEnc = MouseEncX10
	}
}

func (t *Terminal) modeState(private bool, mode int) int {
	b := func(v bool) int {
		if v {
			return 1
		}
		return 2
	}
	if !private {
		switch mode {
		case 4:
			return b(t.insert)
		case 20:
			return b(t.lnm)
		}
		return 0
	}
	switch mode {
	case 1:
		return b(t.appCursor)
	case 5:
		return b(t.reverseVideo)
	case 6:
		return b(t.cur.origin)
	case 7:
		return b(t.autowrap)
	case 12:
		return b(t.cursorBlink)
	case 25:
		return b(t.cursorVisible)
	case 47, 1047, 1049:
		return b(t.altActive)
	case 1000:
		return b(t.mouse == MouseClicks)
	case 1002:
		return b(t.mouse == MouseDrag)
	case 1003:
		return b(t.mouse == MouseMotionAll)
	case 1004:
		return b(t.focusEvent)
	case 1006:
		return b(t.mouseEnc == MouseEncSGR)
	case 2004:
		return b(t.bracketedPaste)
	case 2026:
		return b(!t.syncUntil.IsZero())
	}
	return 0
}
