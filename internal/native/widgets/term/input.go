package term

import (
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/term"
)

// Keys follow today's xterm.js terminal: Ctrl+Shift+C copies (Ctrl+C too
// while text is selected, otherwise it goes to the program), Ctrl+Shift+V
// and Shift+Insert paste. Added: Ctrl+Shift+F search, Shift+PageUp/Down
// and Shift+Home/End scroll the scrollback, Ctrl+Shift+A selects all. All other
// keys are the program's, until Ctrl+Shift+M: then Tab goes to the next thing in
// the window, and the host has its own keys (Grabs).

func mods(ev *gui.Event) core.Mod {
	var m core.Mod
	if ev.Modifiers.Has(gui.ModShift) {
		m |= core.ModShift
	}
	if ev.Modifiers.Has(gui.ModAlt) {
		m |= core.ModAlt
	}
	if ev.Modifiers.Has(gui.ModCtrl) {
		m |= core.ModCtrl
	}
	if ev.Modifiers.Has(gui.ModSuper) {
		m |= core.ModSuper
	}
	return m
}

var keyMap = map[gui.KeyCode]core.Key{
	gui.KeyEnter: core.KeyEnter, gui.KeyKPEnter: core.KeyEnter, gui.KeyTab: core.KeyTab,
	gui.KeyBackspace: core.KeyBackspace, gui.KeyEscape: core.KeyEscape,
	gui.KeyUp: core.KeyUp, gui.KeyDown: core.KeyDown, gui.KeyLeft: core.KeyLeft, gui.KeyRight: core.KeyRight,
	gui.KeyHome: core.KeyHome, gui.KeyEnd: core.KeyEnd, gui.KeyPageUp: core.KeyPageUp, gui.KeyPageDown: core.KeyPageDown,
	gui.KeyInsert: core.KeyInsert, gui.KeyDelete: core.KeyDelete,
	gui.KeyF1: core.KeyF1, gui.KeyF2: core.KeyF2, gui.KeyF3: core.KeyF3, gui.KeyF4: core.KeyF4,
	gui.KeyF5: core.KeyF5, gui.KeyF6: core.KeyF6, gui.KeyF7: core.KeyF7, gui.KeyF8: core.KeyF8,
	gui.KeyF9: core.KeyF9, gui.KeyF10: core.KeyF10, gui.KeyF11: core.KeyF11, gui.KeyF12: core.KeyF12,
}

func (w *Terminal) onKeyDown(ctx gui.EventCtx) {
	ev := ctx.Event
	win := ctx.Window
	if win.IMEComposing() {
		ctx.Consume()
		return
	}
	m := mods(ev)
	ctrl, shift := m&core.ModCtrl != 0, m&core.ModShift != 0
	switch k := ev.KeyCode; {
	case ctrl && shift && k == gui.KeyC, ctrl && !shift && k == gui.KeyC && w.hasSelection():
		if s := w.T.SelectedText(); s != "" {
			win.SetClipboard(s)
		}
		if !shift {
			w.T.ClearSelection()
		}
		ctx.Consume()
		return
	case ctrl && shift && k == gui.KeyV, shift && k == gui.KeyInsert:
		w.paste(win.GetClipboard())
		ctx.Consume()
		return
	case ctrl && shift && k == gui.KeyF:
		w.openSearch(win)
		ctx.Consume()
		return
	case ctrl && shift && k == gui.KeyA:
		w.T.SelectAll()
		w.Wake()
		ctx.Consume()
		return
	case shift && !ctrl && k == gui.KeyPageUp:
		w.ScrollRows(-max(1, len(w.snap)-1))
		ctx.Consume()
		return
	case shift && !ctrl && k == gui.KeyPageDown:
		w.ScrollRows(max(1, len(w.snap)-1))
		ctx.Consume()
		return
	case shift && !ctrl && k == gui.KeyHome && !w.modes.AltScreen:
		w.ScrollTo(w.first)
		ctx.Consume()
		return
	case shift && !ctrl && k == gui.KeyEnd && !w.modes.AltScreen:
		w.ScrollRows(1 << 30)
		ctx.Consume()
		return
	case ctrl && shift && k == gui.KeyUp:
		w.ScrollRows(-1)
		ctx.Consume()
		return
	case ctrl && shift && k == gui.KeyDown:
		w.ScrollRows(1)
		ctx.Consume()
		return
	}
	if ctrl && shift && ev.KeyCode == gui.KeyM && !w.Over {
		w.leaves = !w.leaves
		w.Wake()
		ctx.Consume()
		return
	}
	if w.Over || w.leaves && ev.KeyCode == gui.KeyTab {
		return
	}
	var out []byte
	if tk, ok := keyMap[ev.KeyCode]; ok {
		out = w.T.EncodeKey(tk, m)
	} else if ctrl {
		// Ctrl+letter and Ctrl+symbol arrive as key events, not chars.
		if r, ok := ctrlRune(ev.KeyCode); ok {
			out = core.EncodeRune(r, m)
		}
	}
	if out == nil {
		return
	}
	ctx.Consume()
	w.typed(out)
}

func ctrlRune(k gui.KeyCode) (rune, bool) {
	switch {
	case k >= gui.KeyA && k <= gui.KeyZ:
		return rune('a' + (k - gui.KeyA)), true
	case k >= gui.Key0 && k <= gui.Key9:
		return rune('0' + (k - gui.Key0)), true
	}
	switch k {
	case gui.KeySpace:
		return ' ', true
	case gui.KeyLeftBracket:
		return '[', true
	case gui.KeyRightBracket:
		return ']', true
	case gui.KeyBackslash:
		return '\\', true
	case gui.KeySlash:
		return '/', true
	case gui.KeyMinus:
		return '_', true
	}
	return 0, false
}

func (w *Terminal) onChar(ctx gui.EventCtx) {
	ev := ctx.Event
	if ctx.Window.IMEComposing() {
		ctx.Consume()
		return
	}
	m := mods(ev)
	if w.Over || m&core.ModCtrl != 0 && m&core.ModAlt == 0 {
		return // handled as a key event
	}
	var out []byte
	if utf8.RuneCountInString(ev.IMEText) > 1 {
		out = []byte(ev.IMEText) // an input method's commit
	} else {
		r := rune(ev.CharCode)
		if r < 0x20 || r == 0x7f || !utf8.ValidRune(r) {
			return
		}
		out = core.EncodeRune(r, m&core.ModAlt)
	}
	ctx.Consume()
	w.typed(out)
}

// typed sends input and returns to the live screen, as terminals do.
func (w *Terminal) typed(b []byte) {
	w.resetBlink()
	if !w.follow {
		w.ScrollRows(1 << 30)
	}
	w.send(b)
}

func (w *Terminal) paste(s string) {
	if s == "" || w.Over {
		return
	}
	w.typed(w.T.EncodePaste(s))
}

func (w *Terminal) hasSelection() bool {
	w.T.Lock()
	defer w.T.Unlock()
	return w.T.HasSelection()
}

// cellAt maps a point in the grid to a visible row and column.
func (w *Terminal) cellAt(x, y float32) (row, col int) {
	row = int(y / w.p.CellH)
	col = int(x / w.p.CellW)
	row = min(max(row, 0), max(len(w.snap)-1, 0))
	col = min(max(col, 0), max(w.snapCols-1, 0))
	return row, col
}

func (w *Terminal) pos(row, col int) core.Pos {
	return core.Pos{Row: w.viewTop + int64(row), Col: col}
}

// reporting: the program receives the mouse (Shift overrides, for
// selecting text in vim or htop).
func (w *Terminal) reporting(ev *gui.Event) bool {
	return w.modes.Mouse != core.MouseOff && !ev.Modifiers.Has(gui.ModShift) && w.follow
}

func button(b gui.MouseButton) core.MouseButton {
	switch b {
	case gui.MouseRight:
		return core.MouseRight
	case gui.MouseMiddle:
		return core.MouseMiddle
	}
	return core.MouseLeft
}

func (w *Terminal) onPress(ctx gui.EventCtx) {
	ev := ctx.Event
	win := ctx.Window
	win.SetFocus(w.opt.ID)
	ctx.Consume()
	x, y := ev.MouseX, ev.MouseY
	row, col := w.cellAt(x, y)
	m := mods(ev)
	if w.reporting(ev) {
		b := button(ev.MouseButton)
		w.send(w.T.EncodeMouse(core.MousePress, b, col, row, m))
		w.mouseDown = b
		win.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				r, c := w.cellAt(ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY)
				w.send(w.T.EncodeMouse(core.MouseMotion, w.mouseDown, c, r, mods(ctx.Event)))
			},
			MouseUp: func(ctx gui.EventCtx) {
				r, c := w.cellAt(ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY)
				w.send(w.T.EncodeMouse(core.MouseRelease, w.mouseDown, c, r, mods(ctx.Event)))
				ctx.Window.MouseUnlock()
			},
		})
		return
	}
	switch ev.MouseButton {
	case gui.MouseMiddle:
		w.paste(win.GetClipboard())
		return
	case gui.MouseRight:
		return
	}
	if m&core.ModCtrl != 0 {
		if uri := w.linkAt(row, col); uri != "" && w.opt.OnOpenLink != nil {
			w.opt.OnOpenLink(win, uri)
			return
		}
	}
	now := win.Now()
	if now.Sub(w.lastClick) < 400*time.Millisecond && near(x, w.lastX) && near(y, w.lastY) {
		w.clicks = w.clicks%3 + 1
	} else {
		w.clicks = 1
	}
	w.lastClick, w.lastX, w.lastY = now, x, y
	mode := core.SelectChar
	switch {
	case m&core.ModAlt != 0:
		mode = core.SelectBlock
	case w.clicks == 2:
		mode = core.SelectWord
	case w.clicks == 3:
		mode = core.SelectLine
	}
	p := w.pos(row, col)
	if m&core.ModShift != 0 && w.hasSelection() && mode == core.SelectChar {
		w.T.ExtendSelection(p)
	} else if mode == core.SelectChar {
		w.T.ClearSelection()
	} else {
		w.T.StartSelection(p, mode)
	}
	w.drag = &drag{x: x, y: y}
	win.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			if !w.drag.moved && mode == core.SelectChar {
				w.T.StartSelection(p, mode)
			}
			w.drag.moved = true
			w.drag.x, w.drag.y = ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY
			w.dragged()
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			w.drag = nil
		},
	})
	w.Wake()
}

// drag is a selection that the pointer still makes.
type drag struct {
	x, y  float32
	moved bool
	// again: it is to scroll on.
	again bool
}

// dragged selects up to the pointer. While that is above or below the grid it
// scrolls there, the faster the further away.
func (w *Terminal) dragged() {
	g := w.drag
	bottom := float32(len(w.snap)) * w.p.CellH
	if beyond := min(g.y, 0) + max(g.y-bottom, 0); beyond != 0 && !g.again {
		g.again = true
		w.ScrollRows(int(beyond/(2*w.p.CellH)) + int(beyond/max(beyond, -beyond)))
		win := w.window.Load()
		time.AfterFunc(16*time.Millisecond, func() {
			win.QueueCommand(func(*gui.Window) {
				if g.again = false; w.drag == g {
					w.dragged()
				}
			})
		})
	}
	w.T.ExtendSelection(w.pos(w.cellAt(g.x, g.y)))
	w.Wake()
}

func near(a, b float32) bool { return a-b < 4 && b-a < 4 }

// onScroll: the wheel goes to the program when it reports the mouse, to
// cursor keys in the alternate screen of less and man (mode 1007), and
// scrolls the scrollback otherwise. A trackpad's fractional lines
// accumulate.
func (w *Terminal) onScroll(ctx gui.EventCtx) {
	ev := ctx.Event
	ctx.Consume()
	dy := ev.ScrollY
	if dy != dy || dy == 0 {
		return
	}
	w.wheelAcc += dy
	n := int(w.wheelAcc)
	if n == 0 {
		return
	}
	w.wheelAcc -= float32(n)
	switch {
	case w.reporting(ev):
		row, col := w.cellAt(ev.MouseX, ev.MouseY)
		b := core.MouseWheelUp
		if n < 0 {
			b = core.MouseWheelDown
		}
		for range min(max(n, -n), 10) {
			w.send(w.T.EncodeMouse(core.MousePress, b, col, row, mods(ev)))
		}
	case w.modes.AltScreen && w.T.WheelAsArrows():
		k := core.KeyUp
		if n < 0 {
			k = core.KeyDown
		}
		for range min(max(n, -n), 10) {
			w.send(w.T.EncodeKey(k, 0))
		}
	case !w.modes.AltScreen:
		w.ScrollRows(-n)
	}
}

func (w *Terminal) onMouseMove(ctx gui.EventCtx) {
	ev := ctx.Event
	ctx.Window.SetMouseCursorIBeam()
	row, col := w.cellAt(ev.MouseX, ev.MouseY)
	if w.modes.Mouse == core.MouseMotionAll && w.reporting(ev) {
		w.send(w.T.EncodeMouse(core.MouseMotion, core.MouseNoButton, col, row, mods(ev)))
	}
	var link uint16
	uri := ""
	if ev.Modifiers.Has(gui.ModCtrl) {
		if uri = w.linkAt(row, col); uri != "" {
			link = w.snap[row].Cells[col].Link
			ctx.Window.SetMouseCursorPointingHand()
		}
	}
	w.hover(link, uri)
}

func (w *Terminal) onMouseLeave(gui.EventCtx) { w.hover(0, "") }

// hover shows where a click goes: the text of a hyperlink may say another place.
func (w *Terminal) hover(link uint16, uri string) {
	if link != w.hoverLink {
		w.hoverLink = link
		w.markAll()
		w.Wake()
	}
	if uri != w.hoverURI {
		w.hoverURI = uri
		w.overs++
		w.Wake()
	}
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// ofTheWeb: a program in a container names no other thing to open, such as a
// file or an application, here.
func ofTheWeb(uri string) bool {
	u, err := url.Parse(uri)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// linkAt returns the OSC 8 hyperlink under a cell, or a URL written in the
// row's text there, "" for none that is to be opened.
func (w *Terminal) linkAt(row, col int) string {
	if row >= len(w.snap) || col >= len(w.snap[row].Cells) {
		return ""
	}
	rv := &w.snap[row]
	if id := rv.Cells[col].Link; id != 0 {
		w.T.Lock()
		defer w.T.Unlock()
		if uri := w.T.LinkURI(id); ofTheWeb(uri) {
			return uri
		}
		return ""
	}
	// Plain text: one cell per column, wide characters break the mapping,
	// so only ASCII rows are searched.
	b := make([]byte, len(rv.Cells))
	for i, c := range rv.Cells {
		if c.R >= utf8.RuneSelf || c.R == 0 {
			b[i] = ' '
		} else {
			b[i] = byte(c.R)
		}
	}
	for _, loc := range urlRe.FindAllIndex(b, -1) {
		if col >= loc[0] && col < loc[1] {
			uri := strings.TrimRight(string(b[loc[0]:loc[1]]), ".,;:!?")
			if !strings.Contains(uri, "(") {
				uri = strings.TrimRight(uri, ")")
			}
			return uri
		}
	}
	return ""
}
