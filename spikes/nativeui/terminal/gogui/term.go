package gogui

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

// Options configure a Terminal widget.
type Options struct {
	// ID is the focus ID of the widget's root (unique per window).
	ID string
	// FontSize in logical pixels (default 13, today's terminal).
	FontSize float32
	// Input receives what the widget sends to the program: keys, pastes,
	// mouse and focus reports. Called on the UI goroutine; it must not
	// block (hand the bytes to a writer goroutine).
	Input func([]byte)
	// OnResize is told the new grid size after the widget resized the
	// terminal (send it to the program: a PTY window size, an exec resize).
	OnResize func(cols, rows int)
	// OnOpenLink is called for Ctrl+click on an OSC 8 hyperlink or a URL.
	OnOpenLink func(uri string)
	// BandRows is how many rows share one canvas (default 8): a change
	// redraws only the bands it touches.
	BandRows int
	// CursorBlink is the user's preference (today's terminal blinks); a
	// program's DECSCUSR overrides it.
	CursorBlink bool
	Colors      *Colors
}

// Terminal is the terminal widget. Create it once per session and call
// View from the window's view function.
type Terminal struct {
	T   *terminal.Terminal
	opt Options
	c   *Colors
	p   painter

	window *gui.Window
	wake   atomic.Bool

	// layout
	originX, originY float32
	width, height    float32
	sbW              float32

	// view: follow the screen, or a scrolled-back top row
	follow  bool
	viewTop int64

	// snapshot of the visible rows, refreshed from damage in View
	snap      []terminal.RowView
	snapTop   int64
	snapCols  int
	bandVer   []uint64
	damage    []bool
	cursor    terminal.CursorInfo
	modes     terminal.Modes
	first     int64 // FirstRow
	screenTop int64
	selRows   [][2]int
	matchRows [][]span
	curMatch  int

	focused   bool
	hoverLink uint16
	blinkOff  bool // the blinking cursor is in its hidden phase
	blinking  bool // a blink timer is scheduled
	blinkGen  int
	lastSync  bool

	// mouse
	clicks       int
	lastClick    time.Time
	lastX, lastY float32
	dragging     bool
	dragMoved    bool
	mouseDown    terminal.MouseButton
	wheelAcc     float32

	search searchBar

	// Readout figures.
	LastDraw  time.Duration // the last band's OnDraw
	LastBands int           // bands redrawn by the last frame
	drawStart time.Time
}

// New makes a widget for a terminal.
func New(t *terminal.Terminal, opt Options) *Terminal {
	if opt.ID == "" {
		opt.ID = "terminal"
	}
	if opt.FontSize == 0 {
		opt.FontSize = 13
	}
	if opt.BandRows <= 0 {
		opt.BandRows = 8
	}
	c := opt.Colors
	if c == nil {
		cc := DarkColors
		c = &cc
	}
	w := &Terminal{T: t, opt: opt, c: c, sbW: 10, follow: true, curMatch: -1}
	w.p.c = c
	return w
}

// ID is the widget's focus ID.
func (w *Terminal) ID() string { return w.opt.ID }

// Wake asks for a frame after output was written to the terminal; safe
// from any goroutine and cheap to call per read (wake-ups coalesce until
// the frame runs).
func (w *Terminal) Wake() {
	win := w.window
	if win == nil || !w.wake.CompareAndSwap(false, true) {
		return
	}
	win.QueueCommand(func(win *gui.Window) {
		w.wake.Store(false)
		win.UpdateWindow()
	})
}

func (w *Terminal) metrics(win *gui.Window) {
	w.p.style = gui.TextStyle{Family: gui.CurrentTheme().TextStyleCodeSmall.Family, Size: w.opt.FontSize, Color: rgb(w.c.Fg)}
	tm := win.TextMeasurer()
	if tm == nil {
		w.p.cellW = w.opt.FontSize * 0.6
		w.p.cellH = w.opt.FontSize * 1.2
	} else {
		w.p.cellW = tm.TextWidth("MMMMMMMMMM", w.p.style) / 10
		w.p.cellH = float32(math.Ceil(float64(tm.FontHeight(w.p.style) * 1.15)))
		w.p.ascent = (w.p.cellH - tm.FontHeight(w.p.style)) / 2
	}
	w.p.scale = 1
}

// CellSize is the cell size in logical pixels.
func (w *Terminal) CellSize() (float32, float32) { return w.p.cellW, w.p.cellH }

// View returns the widget: the search bar when open, the row bands with an
// overlay (scrollbar, IME preedit) stacked on top.
func (w *Terminal) View(win *gui.Window) gui.View {
	w.window = win
	if w.p.style.Size == 0 {
		w.metrics(win)
	}
	if s := win.BackingScale; s > 0 {
		w.p.scale = s
	}
	focused := win.IsFocus(w.opt.ID)
	if focused != w.focused {
		w.focused = focused
		if b := w.T.EncodeFocus(focused); b != nil {
			w.send(b)
		}
		w.markAll()
	}
	w.refresh()
	w.scheduleBlink()

	rows := len(w.snap)
	nb := (rows + w.opt.BandRows - 1) / w.opt.BandRows
	bands := make([]gui.View, 0, nb+1)
	for b := 0; b < nb; b++ {
		b := b
		h := float32(min(w.opt.BandRows, rows-b*w.opt.BandRows)) * w.p.cellH
		bands = append(bands, gui.DrawCanvas(gui.DrawCanvasCfg{
			ID:      gui.ScopeIDN(w.opt.ID, "band", b),
			Sizing:  gui.FillFixed,
			Height:  h,
			Version: w.bandVer[b],
			Clip:    true,
			OnDraw:  func(dc *gui.DrawContext) { w.drawBand(dc, b) },
		}))
	}
	// The rest of the height below the last full row.
	bands = append(bands, gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:      w.opt.ID + "-rest",
		Sizing:  gui.FillFill,
		Version: 1,
		OnDraw:  func(dc *gui.DrawContext) { dc.FilledRect(0, 0, dc.Width, dc.Height, rgb(w.c.Bg)) },
	}))
	grid := gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Color:   rgb(w.c.Bg),
		Clip:    true,
		Content: bands,
	})
	input := gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:            w.opt.ID + "-input",
		Sizing:        gui.FillFill,
		Version:       w.overlayVersion(),
		Clip:          true,
		OnDraw:        w.drawOverlay,
		OnAnyClick:    w.onPress,
		OnMouseMove:   w.onMouseMove,
		OnMouseScroll: w.onScroll,
		OnMouseLeave:  w.onMouseLeave,
	})
	content := []gui.View{}
	if w.search.open {
		content = append(content, w.searchBarView(win))
	}
	content = append(content, gui.Stack(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Content: []gui.View{grid, input},
	}))
	return gui.Column(gui.ContainerCfg{
		ID:               w.opt.ID,
		Focusable:        true,
		AcceptsTextInput: true,
		Sizing:           gui.FillFill,
		Padding:          gui.PaddingNone,
		Spacing:          gui.NoSpacing,
		Clip:             true,
		Color:            rgb(w.c.Bg),
		A11YRole:         gui.AccessRoleTextArea,
		A11YCfg:          gui.A11YCfg{A11YLabel: "Terminal"},
		OnKeyDown:        w.onKeyDown,
		OnChar:           w.onChar,
		AmendLayout:      w.amendLayout,
		Content:          content,
	})
}

// SetFontSize changes the font size (today's −/+ buttons); the grid
// re-measures and the terminal resizes to the cells that now fit.
func (w *Terminal) SetFontSize(px float32) {
	w.opt.FontSize = min(max(px, 8), 24)
	w.p.style.Size = 0
	w.width, w.height = 0, 0
	w.markAll()
	w.Wake()
}

// FontSize is the current font size.
func (w *Terminal) FontSize() float32 { return w.opt.FontSize }

func (w *Terminal) wantsBlink() bool {
	if !w.focused || !w.cursor.Visible {
		return false
	}
	if w.cursor.Set {
		return w.cursor.Blink
	}
	return w.opt.CursorBlink
}

// scheduleBlink toggles the cursor's phase every 530 ms while it blinks;
// each toggle redraws one band.
func (w *Terminal) scheduleBlink() {
	if !w.wantsBlink() {
		if w.blinkOff {
			w.blinkOff = false
			w.markCursorBand()
		}
		return
	}
	if w.blinking {
		return
	}
	w.blinking = true
	gen := w.blinkGen
	time.AfterFunc(530*time.Millisecond, func() {
		win := w.window
		if win == nil {
			return
		}
		win.QueueCommand(func(win *gui.Window) {
			w.blinking = false
			if gen != w.blinkGen {
				return
			}
			w.blinkOff = !w.blinkOff
			w.markCursorBand()
			win.UpdateWindow()
		})
	})
}

// resetBlink shows the cursor again after input or output moved it.
func (w *Terminal) resetBlink() {
	w.blinkGen++
	w.blinking = false
	if w.blinkOff {
		w.blinkOff = false
		w.markCursorBand()
	}
}

func (w *Terminal) markCursorBand() {
	row := int(w.screenTop + int64(w.cursor.Y) - w.snapTop)
	if b := row / w.opt.BandRows; row >= 0 && b < len(w.bandVer) {
		w.bandVer[b]++
	}
}

// amendLayout learns the grid area's size and resizes the terminal to fit
// whole cells.
func (w *Terminal) amendLayout(ctx gui.EventCtx) {
	l := ctx.Layout
	if l == nil || len(l.Children) == 0 {
		return
	}
	stack := l.Children[len(l.Children)-1]
	if stack.Shape == nil {
		return
	}
	sh := stack.Shape
	w.originX, w.originY = sh.X, sh.Y
	if sh.Width != w.width || sh.Height != w.height {
		w.width, w.height = sh.Width, sh.Height
		cols := max(2, int((sh.Width-w.sbW)/w.p.cellW))
		rows := max(1, int(sh.Height/w.p.cellH))
		if c, r := w.T.Size(); c != cols || r != rows {
			w.T.Resize(cols, rows)
			if w.opt.OnResize != nil {
				w.opt.OnResize(cols, rows)
			}
			// The new size takes effect in the next frame's view.
			ctx.Window.QueueCommand(func(win *gui.Window) { win.UpdateWindow() })
		}
	}
	if w.focused && ctx.Window.IMEComposing() {
		x, y := w.cursorPoint()
		ctx.Window.IMESetRect(w.originX+x, w.originY+y, w.p.cellW, w.p.cellH)
	}
}

func (w *Terminal) cursorPoint() (float32, float32) {
	row := w.screenTop + int64(w.cursor.Y) - w.snapTop
	return w.p.colX(w.cursor.X), float32(row) * w.p.cellH
}

func (w *Terminal) markAll() {
	for i := range w.bandVer {
		w.bandVer[i]++
	}
	w.snapCols = -1
}

// refresh copies the rows that changed since the last frame into the
// snapshot and bumps the versions of their bands. Only it holds the
// terminal's lock; drawing reads the snapshot.
func (w *Terminal) refresh() {
	t := w.T
	t.Lock()
	defer t.Unlock()
	sync := t.Synchronized()
	if sync {
		// A synchronized update is in progress: keep the last frame and
		// look again shortly (the mode expires after a second).
		if !w.lastSync {
			w.lastSync = true
		}
		time.AfterFunc(20*time.Millisecond, w.Wake)
		if len(w.snap) == t.Rows() {
			return
		}
	}
	w.lastSync = false
	rows, cols := t.Rows(), t.Cols()
	w.first, w.screenTop = t.FirstRow(), t.ScreenTop()
	if w.follow {
		w.viewTop = w.screenTop
	}
	w.viewTop = min(max(w.viewTop, w.first), w.screenTop)
	if w.viewTop == w.screenTop {
		w.follow = true
	}
	damage, full := t.TakeDamage(w.damage)
	w.damage = damage
	if len(w.snap) != rows || w.snapCols != cols || w.snapTop != w.viewTop {
		full = true
		w.snap = make([]terminal.RowView, rows)
		nb := (rows + w.opt.BandRows - 1) / w.opt.BandRows
		if len(w.bandVer) != nb {
			old := w.bandVer
			w.bandVer = make([]uint64, nb)
			copy(w.bandVer, old)
		}
	}
	cur := t.Cursor()
	if cur != w.cursor {
		// The cursor's old and new rows change.
		w.markScreenRow(damage, w.cursor.Y)
		w.markScreenRow(damage, cur.Y)
		w.cursor = cur
		w.blinkGen++
		w.blinking = false
		w.blinkOff = false
	}
	w.modes = t.Modes()
	w.p.reverse = w.modes.ReverseVideo
	w.p.palette = t.Palette()
	w.snapTop, w.snapCols = w.viewTop, cols
	w.selRows = resize2(w.selRows, rows)
	w.matchRows = resizeM(w.matchRows, rows)
	matches, current := t.SearchMatches(), t.SearchCurrent()
	bands := 0
	for i := 0; i < rows; i++ {
		abs := w.viewTop + int64(i)
		y := int(abs - w.screenTop)
		if !full && (y < 0 || y >= rows || !damage[y]) {
			continue
		}
		t.CopyRow(abs, &w.snap[i])
		c0, c1, _ := t.SelectionCols(abs)
		w.selRows[i] = [2]int{c0, c1}
		w.matchRows[i] = rowMatches(w.matchRows[i][:0], matches, current, abs, cols)
		w.bandVer[i/w.opt.BandRows]++
		bands++
	}
	w.curMatch = current
	w.LastBands = bands
}

func (w *Terminal) markScreenRow(d []bool, y int) {
	if y >= 0 && y < len(d) {
		d[y] = true
	}
}

func resize2(s [][2]int, n int) [][2]int {
	if cap(s) < n {
		return make([][2]int, n)
	}
	return s[:n]
}

func resizeM(s [][]span, n int) [][]span {
	if cap(s) < n {
		return make([][]span, n)
	}
	return s[:n]
}

// rowMatches cuts the search matches that cover absolute row abs into
// column spans.
func rowMatches(dst []span, ms []terminal.Match, current int, abs int64, cols int) []span {
	// Matches are in row order; find the first that can reach abs.
	lo, hi := 0, len(ms)
	for lo < hi {
		m := (lo + hi) / 2
		if ms[m].End.Row < abs {
			lo = m + 1
		} else {
			hi = m
		}
	}
	for i := lo; i < len(ms) && ms[i].Start.Row <= abs; i++ {
		m := ms[i]
		from, to := 0, cols
		if m.Start.Row == abs {
			from = m.Start.Col
		}
		if m.End.Row == abs {
			to = m.End.Col + 1
		}
		dst = append(dst, span{from: from, to: to, current: i == current})
	}
	return dst
}

func (w *Terminal) drawBand(dc *gui.DrawContext, b int) {
	start := time.Now()
	dc.FilledRect(0, 0, dc.Width, dc.Height, rgb(w.c.Bg))
	from := b * w.opt.BandRows
	to := min(from+w.opt.BandRows, len(w.snap))
	curRow := int(w.screenTop + int64(w.cursor.Y) - w.snapTop)
	for i := from; i < to; i++ {
		d := rowDeco{cursor: -1, hoverLink: w.hoverLink, matches: w.matchRows[i]}
		if sel := w.selRows[i]; sel[1] > sel[0] {
			d.selFrom, d.selTo = sel[0], sel[1]
		}
		if i == curRow && w.cursor.Visible && w.follow && !(w.blinkOff && w.focused) {
			d.cursor, d.cursorStyle, d.cursorHollow = w.cursor.X, w.cursor.Style, !w.focused
		}
		w.p.drawRow(dc, float32(i-from)*w.p.cellH, &w.snap[i], d)
	}
	w.LastDraw = time.Since(start)
}

func (w *Terminal) overlayVersion() uint64 {
	v := uint64(w.viewTop-w.first)<<20 ^ uint64(w.screenTop-w.first)<<1
	if w.window != nil && w.window.IMEComposing() {
		v ^= uint64(len(w.window.IMECompText())) << 40
		v ^= 1 << 62
	}
	return v
}

// drawOverlay paints what lies over the grid: the scrollbar and the IME
// preedit.
func (w *Terminal) drawOverlay(dc *gui.DrawContext) {
	if y0, h, ok := w.thumb(dc.Height); ok {
		dc.FilledRect(dc.Width-w.sbW, 0, w.sbW, dc.Height, rgb(w.c.Scrollbar))
		dc.FilledRoundedRect(dc.Width-w.sbW+2, y0, w.sbW-4, h, 3, rgb(w.c.ScrollThumb))
	}
	if !w.follow {
		st := w.p.style
		st.Color = rgb(w.c.Muted)
		label := "scrolled back · Shift+End"
		tw := dc.TextWidth(label, st)
		dc.FilledRoundedRect(dc.Width-w.sbW-tw-16, 4, tw+12, w.p.cellH+4, 4, rgb(w.c.Surface))
		dc.Text(dc.Width-w.sbW-tw-10, 6+w.p.ascent, label, st)
	}
	win := w.window
	if win != nil && w.focused && win.IMEComposing() {
		if pre := win.IMECompText(); pre != "" {
			x, y := w.cursorPoint()
			st := w.p.style
			wd := dc.TextWidth(pre, st)
			dc.FilledRect(x, y, wd, w.p.cellH, rgb(w.c.Surface))
			dc.Text(x, y+w.p.ascent, pre, st)
			dc.FilledRect(x, y+w.p.cellH-2, wd, 1, rgb(w.c.Fg))
		}
	}
}

// thumb is the scrollbar thumb over the kept rows.
func (w *Terminal) thumb(track float32) (y0, h float32, ok bool) {
	total := float32(w.screenTop - w.first + int64(len(w.snap)))
	visible := float32(len(w.snap))
	if total <= visible || track <= 0 {
		return 0, 0, false
	}
	h = max(24, track*visible/total)
	y0 = (track - h) * float32(w.viewTop-w.first) / max(1, total-visible)
	return y0, h, true
}

// ScrollTo shows absolute row top at the top (clamped); a top at or past
// the screen follows output again.
func (w *Terminal) ScrollTo(top int64) {
	w.viewTop = top
	w.follow = false
	w.Wake()
}

// ScrollRows scrolls by n rows (negative: back).
func (w *Terminal) ScrollRows(n int) {
	top := w.viewTop + int64(n)
	if top >= w.screenTop {
		w.follow = true
		w.viewTop = w.screenTop
	} else {
		w.ScrollTo(top)
	}
	w.Wake()
}

// Following reports that the view shows the live screen.
func (w *Terminal) Following() bool { return w.follow }

// ScrollState is the first kept row, the view's top row and the screen's
// top row (all absolute), for a scripted test.
func (w *Terminal) ScrollState() (first, top, screen int64) { return w.first, w.viewTop, w.screenTop }

func (w *Terminal) send(b []byte) {
	if w.opt.Input != nil && len(b) > 0 {
		w.opt.Input(b)
	}
}
