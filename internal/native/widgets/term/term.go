package term

import (
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/term"
)

// bandRows is how many rows share a canvas.
const bandRows = 8

// FontSize is that of a new terminal, as in the web app.
const FontSize = 13

// Options of a Terminal.
type Options struct {
	// ID is unique in the window, and that of what has the keyboard.
	ID string
	// Label says what it is a terminal of, and Says, for a screen reader, what
	// there is to know about its program, before the line the cursor is in.
	Label string
	Says  func() string
	// Input receives what the widget sends to the program: keys, pastes,
	// mouse and focus reports. It must not block.
	Input func([]byte)
	// OnResize is told the size of the grid after it changed.
	OnResize func(cols, rows int)
	// OnOpenLink is called for Ctrl+click on an OSC 8 hyperlink or a URL, if it
	// is one of the web.
	OnOpenLink func(w *gui.Window, uri string)
	// CursorBlink is the user's preference, which a program overrides.
	CursorBlink bool
}

// Terminal is the widget of one session.
type Terminal struct {
	T    *core.Terminal
	opt  Options
	p    Painter
	size float32 // of the font

	window atomic.Pointer[gui.Window]
	wake   atomic.Bool
	bar    look.Bar

	// layout
	originX, originY float32
	width, height    float32

	// view: follow the screen, or a scrolled-back top row
	follow  bool
	viewTop int64

	// snapshot of the visible rows, refreshed from damage in View
	snap      []core.RowView
	snapTop   int64
	snapCols  int
	is        look.Drawing
	bandVer   []uint64
	damage    []bool
	cursor    core.CursorInfo
	modes     core.Modes
	first     int64 // FirstRow
	screenTop int64
	selRows   [][2]int
	matchRows [][]Span

	// Over: there is no program any more, so no key is for it.
	Over bool
	// leaves: Ctrl+Shift+M was pressed, so that Tab takes the keyboard away.
	leaves bool

	focused   bool
	hoverLink uint16
	hoverURI  string      // where a Ctrl+click goes
	last      *gui.Window // that it was drawn in
	blinkOff  bool        // the blinking cursor is in its hidden phase
	blinking  bool        // a blink timer is scheduled
	blinkGen  int
	preedited string
	overs     uint64 // counts the changes of what lies over the grid

	// mouse
	clicks       int
	lastClick    time.Time
	lastX, lastY float32
	drag         *drag // nil for none
	mouseDown    core.MouseButton
	wheelAcc     float32

	search searchBar

	// Bands is how many were drawn again for the last frame, for tests.
	Bands int

	changes uint64 // of the snapshot
	spoken  spoken
}

// New is the widget for a terminal.
func New(t *core.Terminal, opt Options) *Terminal {
	w := &Terminal{T: t, opt: opt, size: FontSize, follow: true, is: look.NewDrawing()}
	w.spoken.w = w
	w.bar = look.Bar{
		ID: opt.ID + ":vbar",
		Range: func() (size, content, pos float64) {
			return float64(len(w.snap)), float64(w.screenTop - w.first + int64(len(w.snap))), float64(w.viewTop - w.first)
		},
		Scroll: func(_ *gui.Window, pos float64) { w.ScrollTo(w.first + int64(pos+0.5)) },
		Wheel:  w.onScroll,
	}
	return w
}

// ID is the widget's focus ID.
func (w *Terminal) ID() string { return w.opt.ID }

// SetID is for a terminal that goes to another part of the window. It is new
// there: all keys are the program's.
func (w *Terminal) SetID(id string) {
	if id != w.opt.ID {
		w.opt.ID, w.bar.ID, w.leaves = id, id+":vbar", false
	}
}

// SetLabel is for a program whose name is learned later.
func (w *Terminal) SetLabel(label string) { w.opt.Label = label }

// Wake asks for a frame after output was written to the terminal; safe
// from any goroutine and cheap to call per read (wake-ups coalesce until
// the frame runs).
func (w *Terminal) Wake() {
	win := w.window.Load()
	if win == nil || !w.wake.CompareAndSwap(false, true) {
		return
	}
	win.QueueCommand(func(win *gui.Window) {
		w.wake.Store(false)
		win.InvalidateLayout()
	})
}

// Hide says that nobody sees the terminal in a window until View is called again:
// what comes meanwhile asks for no frame there.
func (w *Terminal) Hide(win *gui.Window) { w.window.CompareAndSwap(win, nil) }

// Grabs says whether all keys are the program's: the terminal has the keyboard,
// and the user has not asked for the way out.
func (w *Terminal) Grabs(win *gui.Window) bool {
	return win.IsFocus(w.opt.ID) && !w.leaves && !w.Over
}

// Leaves says whether Tab takes the keyboard away.
func (w *Terminal) Leaves() bool { return w.leaves || w.Over }

// CellSize is the cell size in logical pixels.
func (w *Terminal) CellSize() (float32, float32) { return w.p.CellW, w.p.CellH }

// View is the widget, as large as there is room.
func (w *Terminal) View(win *gui.Window) gui.View {
	if w.window.Store(win); w.last != win {
		// What was to wake the other one may never run, and nothing is drawn here.
		w.wake.Store(false)
		w.last = win
		w.width, w.height = 0, 0
		w.markAll()
	}
	if theme := w.p.theme; w.p.Setup(win, w.size) {
		if w.p.theme != theme {
			w.T.SetTheme(*w.p.palette, w.p.fg, w.p.bg, hex(w.p.c.Accent))
		}
		w.width, w.height = 0, 0
		w.markAll()
	}
	focused := win.IsFocus(w.opt.ID)
	if focused != w.focused {
		w.focused, w.leaves = focused, false
		if b := w.T.EncodeFocus(focused); b != nil {
			w.send(b)
		}
		w.markAll()
	}
	w.refresh()
	w.scheduleBlink()

	rows := len(w.snap)
	bands := make([]gui.View, 0, len(w.bandVer))
	for b := range (rows + bandRows - 1) / bandRows {
		bands = append(bands, gui.DrawCanvas(gui.DrawCanvasCfg{
			ID: w.id("band-" + strconv.Itoa(b)), Sizing: gui.FillFixed, Height: float32(min(bandRows, rows-b*bandRows)) * w.p.CellH,
			Version: w.is.Version(w.bandVer[b]), Clip: true, OnDraw: func(dc *gui.DrawContext) { w.drawBand(dc, b) },
		}))
	}
	plain := gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Color: w.p.c.Bg, Clip: true}
	grid, stack, row := plain, plain, plain
	grid.Content = bands
	stack.Content = []gui.View{gui.Column(grid), gui.DrawCanvas(gui.DrawCanvasCfg{
		ID: w.id("over"), Sizing: gui.FillFill, Version: w.overlayVersion(win), Clip: true, OnDraw: w.drawOverlay,
		OnAnyClick: w.onPress, OnMouseMove: w.onMouseMove, OnMouseScroll: w.onScroll, OnMouseLeave: w.onMouseLeave,
	})}
	row.Content = []gui.View{gui.Stack(stack), w.bar.View(w.p.c, func() uint64 {
		return uint64(w.viewTop-w.first)<<32 ^ uint64(w.screenTop-w.first)<<8 ^ uint64(rows)
	})}
	root := plain
	root.ID, root.Focusable, root.AcceptsTextInput = w.opt.ID, true, true
	root.A11YRole, root.A11YCfg = gui.AccessRoleTerminal, gui.A11YCfg{A11YLabel: w.opt.Label, A11YDescription: w.says()}
	root.A11YText = &w.spoken
	root.OnKeyDown, root.OnChar, root.AmendLayout = w.onKeyDown, w.onChar, w.amendLayout
	if w.search.open {
		root.Content = append(root.Content, w.searchBarView())
	}
	root.Content = append(root.Content, gui.Row(row))
	return gui.Column(root)
}

// says is the line the cursor is in, after what there is to know about the
// program.
func (w *Terminal) says() string {
	says := ""
	if w.opt.Says != nil {
		says = w.opt.Says()
	}
	row := int(w.screenTop + int64(w.cursor.Y) - w.snapTop)
	if row < 0 || row >= len(w.snap) {
		return says
	}
	var line strings.Builder
	rv := &w.snap[row]
	for x, c := range rv.Cells {
		if c.Attr&core.AttrWideCont == 0 {
			line.WriteString(rv.Text(x))
		}
	}
	if text := strings.TrimSpace(line.String()); text != "" && says != "" {
		return says + ". " + text
	} else if text != "" {
		return text
	}
	return says
}

func (w *Terminal) id(part string) string { return w.opt.ID + ":" + part }

// SetFontSize changes the size of the font (8 to 24); the terminal gets as many
// cells as then fit.
func (w *Terminal) SetFontSize(px float32) {
	w.size = min(max(px, 8), 24)
	w.Wake()
}

// FontSize is the current one.
func (w *Terminal) FontSize() float32 { return w.size }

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
	gen, win := w.blinkGen, w.window.Load()
	time.AfterFunc(530*time.Millisecond, func() {
		win.QueueCommand(func(win *gui.Window) {
			w.blinking = false
			if gen != w.blinkGen {
				return
			}
			w.blinkOff = !w.blinkOff
			w.markCursorBand()
			win.InvalidateLayout()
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
	if b := row / bandRows; row >= 0 && b < len(w.bandVer) {
		w.bandVer[b]++
	}
}

// amendLayout learns the grid area's size and resizes the terminal to fit
// whole cells.
func (w *Terminal) amendLayout(ctx gui.EventCtx) {
	rows := ctx.Layout.Children
	sh := rows[len(rows)-1].Children[0].Shape
	w.originX, w.originY = sh.X, sh.Y
	if sh.Width != w.width || sh.Height != w.height {
		w.width, w.height = sh.Width, sh.Height
		cols := max(2, int(sh.Width/w.p.CellW))
		rows := max(1, int(sh.Height/w.p.CellH))
		if c, r := w.T.Size(); c != cols || r != rows {
			w.T.Resize(cols, rows)
			if w.opt.OnResize != nil {
				w.opt.OnResize(cols, rows)
			}
			// The new size takes effect in the next frame's view.
			ctx.Window.QueueCommand(func(win *gui.Window) { win.InvalidateLayout() })
		}
	}
	if w.focused && ctx.Window.IMEComposing() {
		x, y := w.cursorPoint()
		ctx.Window.IMESetRect(w.originX+x, w.originY+y, w.p.CellW, w.p.CellH)
	}
}

func (w *Terminal) cursorPoint() (float32, float32) {
	row := w.screenTop + int64(w.cursor.Y) - w.snapTop
	return w.p.colX(w.cursor.X), float32(row) * w.p.CellH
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
	if t.Synchronized() {
		// A synchronized update is in progress: keep the last frame and
		// look again shortly (the mode expires after a second).
		time.AfterFunc(20*time.Millisecond, w.Wake)
		if len(w.snap) == t.Rows() {
			return
		}
	}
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
		w.snap = make([]core.RowView, rows)
		if n := (rows + bandRows - 1) / bandRows; n > len(w.bandVer) {
			w.bandVer = append(w.bandVer, make([]uint64, n-len(w.bandVer))...)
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
	w.p.Reverse = w.modes.ReverseVideo
	w.p.palette = t.Palette()
	w.snapTop, w.snapCols = w.viewTop, cols
	w.selRows = slices.Grow(w.selRows[:0], rows)[:rows]
	w.matchRows = slices.Grow(w.matchRows[:0], rows)[:rows]
	matches, current := t.SearchMatches(), t.SearchCurrent()
	drawn := map[int]bool{}
	for i := range rows {
		abs := w.viewTop + int64(i)
		y := int(abs - w.screenTop)
		if !full && (y < 0 || y >= rows || !damage[y]) {
			continue
		}
		t.CopyRow(abs, &w.snap[i])
		c0, c1, _ := t.SelectionCols(abs)
		w.selRows[i] = [2]int{c0, c1}
		w.matchRows[i] = rowMatches(w.matchRows[i][:0], matches, current, abs, cols)
		if b := i / bandRows; !drawn[b] {
			drawn[b] = true
			w.bandVer[b]++
		}
	}
	if w.Bands = len(drawn); w.Bands > 0 {
		w.changes++
	}
}

func (w *Terminal) markScreenRow(d []bool, y int) {
	if y >= 0 && y < len(d) {
		d[y] = true
	}
}

// rowMatches cuts the search matches that cover absolute row abs into
// column spans.
func rowMatches(dst []Span, ms []core.Match, current int, abs int64, cols int) []Span {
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
		dst = append(dst, Span{From: from, To: to, Now: i == current})
	}
	return dst
}

func (w *Terminal) drawBand(dc *gui.DrawContext, b int) {
	from := b * bandRows
	curRow := int(w.screenTop + int64(w.cursor.Y) - w.snapTop)
	for i := from; i < min(from+bandRows, len(w.snap)); i++ {
		d := Deco{Cursor: -1, HoverLink: w.hoverLink, Matches: w.matchRows[i], SelFrom: w.selRows[i][0], SelTo: w.selRows[i][1]}
		if i == curRow && w.cursor.Visible && w.follow && !(w.blinkOff && w.focused) {
			d.Cursor, d.CursorStyle, d.Hollow = w.cursor.X, w.cursor.Style, !w.focused
		}
		w.p.Row(dc, float32(i-from)*w.p.CellH, &w.snap[i], d)
	}
}

func (w *Terminal) overlayVersion(win *gui.Window) uint64 {
	v := uint64(0)
	if !w.follow {
		v = 1
	}
	if pre := w.preedit(win); pre != w.preedited {
		w.preedited = pre
		w.overs++
	}
	return w.is.Version(v, w.overs, uint64(w.cursor.X), uint64(w.cursor.Y))
}

// preedit is what an input method composes at the cursor.
func (w *Terminal) preedit(win *gui.Window) string {
	if !w.focused || !win.IMEComposing() {
		return ""
	}
	return win.IMECompText()
}

// drawOverlay draws what lies over the grid.
func (w *Terminal) drawOverlay(dc *gui.DrawContext) {
	pad := look.SpaceS.Px()
	if !w.follow {
		st := w.p.style
		st.Color = w.p.c.Muted
		label := "Scrolled back. Shift+End goes on"
		tw := dc.TextWidth(label, st)
		dc.FilledRoundedRect(dc.Width-tw-2*pad-look.SpaceXS.Px(), look.SpaceXS.Px(), tw+2*pad, w.p.CellH+4, look.BadgeRadius.Px(), w.p.c.Surface)
		dc.Text(dc.Width-tw-pad-look.SpaceXS.Px(), look.SpaceXS.Px()+2+w.p.ascent, label, st)
	}
	if w.hoverURI != "" {
		st := w.p.style
		st.Color = w.p.c.Fg
		label := "Ctrl+click opens " + w.hoverURI
		if room := int((dc.Width-2*pad-look.SpaceXS.Px())/w.p.CellW) - 1; len(label) > room {
			label = label[:max(room, 0)] + "…"
		}
		y := dc.Height - w.p.CellH - look.SpaceM.Px()
		dc.FilledRoundedRect(look.SpaceXS.Px(), y, dc.TextWidth(label, st)+2*pad, w.p.CellH+4, look.BadgeRadius.Px(), w.p.c.Surface)
		dc.Text(look.SpaceXS.Px()+pad, y+2+w.p.ascent, label, st)
	}
	if w.preedited != "" {
		x, y := w.cursorPoint()
		st := w.p.style
		wd := dc.TextWidth(w.preedited, st)
		dc.FilledRect(x, y, wd, w.p.CellH, w.p.c.Surface)
		dc.Text(x, y+w.p.ascent, w.preedited, st)
		dc.FilledRect(x, y+w.p.CellH-2, wd, 1, w.p.c.Fg)
	}
}

// ScrollTo shows absolute row top at the top, or as near as there is; from the
// screen on it follows the output again.
func (w *Terminal) ScrollTo(top int64) {
	w.viewTop = min(max(top, w.first), w.screenTop)
	w.follow = w.viewTop == w.screenTop
	w.Wake()
}

// ScrollRows scrolls by n rows (negative: back).
func (w *Terminal) ScrollRows(n int) { w.ScrollTo(w.viewTop + int64(n)) }

// Following reports that the view shows the live screen.
func (w *Terminal) Following() bool { return w.follow }

// ScrollState is the first kept row, the view's top row and the screen's top row.
func (w *Terminal) ScrollState() (first, top, screen int64) { return w.first, w.viewTop, w.screenTop }

func (w *Terminal) send(b []byte) {
	if w.opt.Input != nil && len(b) > 0 {
		w.opt.Input(b)
	}
}
