package gogui

import (
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

// Keys follow today's xterm.js terminal: Ctrl+Shift+C copies (Ctrl+C too
// while text is selected, otherwise it goes to the program), Ctrl+Shift+V
// and Shift+Insert paste. Added: Ctrl+Shift+F search, Shift+PageUp/Down
// and Shift+Home/End scroll the scrollback, Ctrl+Shift+A selects all.
// Ctrl+PageUp/PageDown are left to the host.

func mods(ev *gui.Event) terminal.Mod {
	var m terminal.Mod
	if ev.Modifiers.Has(gui.ModShift) {
		m |= terminal.ModShift
	}
	if ev.Modifiers.Has(gui.ModAlt) {
		m |= terminal.ModAlt
	}
	if ev.Modifiers.Has(gui.ModCtrl) {
		m |= terminal.ModCtrl
	}
	if ev.Modifiers.Has(gui.ModSuper) {
		m |= terminal.ModSuper
	}
	return m
}

var keyMap = map[gui.KeyCode]terminal.Key{
	gui.KeyEnter: terminal.KeyEnter, gui.KeyKPEnter: terminal.KeyEnter, gui.KeyTab: terminal.KeyTab,
	gui.KeyBackspace: terminal.KeyBackspace, gui.KeyEscape: terminal.KeyEscape,
	gui.KeyUp: terminal.KeyUp, gui.KeyDown: terminal.KeyDown, gui.KeyLeft: terminal.KeyLeft, gui.KeyRight: terminal.KeyRight,
	gui.KeyHome: terminal.KeyHome, gui.KeyEnd: terminal.KeyEnd, gui.KeyPageUp: terminal.KeyPageUp, gui.KeyPageDown: terminal.KeyPageDown,
	gui.KeyInsert: terminal.KeyInsert, gui.KeyDelete: terminal.KeyDelete,
	gui.KeyF1: terminal.KeyF1, gui.KeyF2: terminal.KeyF2, gui.KeyF3: terminal.KeyF3, gui.KeyF4: terminal.KeyF4,
	gui.KeyF5: terminal.KeyF5, gui.KeyF6: terminal.KeyF6, gui.KeyF7: terminal.KeyF7, gui.KeyF8: terminal.KeyF8,
	gui.KeyF9: terminal.KeyF9, gui.KeyF10: terminal.KeyF10, gui.KeyF11: terminal.KeyF11, gui.KeyF12: terminal.KeyF12,
}

func (w *Terminal) onKeyDown(ctx gui.EventCtx) {
	ev := ctx.Event
	win := ctx.Window
	if win.IMEComposing() {
		ctx.Consume()
		return
	}
	m := mods(ev)
	ctrl, shift := m&terminal.ModCtrl != 0, m&terminal.ModShift != 0
	consume := func() { ctx.Consume() }
	// Ctrl+PageUp/PageDown belong to the host (tab switching, as in most
	// terminal emulators).
	if ctrl && (ev.KeyCode == gui.KeyPageUp || ev.KeyCode == gui.KeyPageDown) {
		return
	}
	switch k := ev.KeyCode; {
	case ctrl && shift && k == gui.KeyC, ctrl && !shift && k == gui.KeyC && w.hasSelection():
		if s := w.T.SelectedText(); s != "" {
			win.SetClipboard(s)
		}
		if !shift {
			w.T.ClearSelection()
		}
		consume()
		return
	case ctrl && shift && k == gui.KeyV, shift && k == gui.KeyInsert:
		w.paste(win.GetClipboard())
		consume()
		return
	case ctrl && shift && k == gui.KeyF:
		w.openSearch(win)
		consume()
		return
	case ctrl && shift && k == gui.KeyA:
		w.T.SelectAll()
		w.Wake()
		consume()
		return
	case shift && !ctrl && k == gui.KeyPageUp:
		w.ScrollRows(-max(1, len(w.snap)-1))
		consume()
		return
	case shift && !ctrl && k == gui.KeyPageDown:
		w.ScrollRows(max(1, len(w.snap)-1))
		consume()
		return
	case shift && !ctrl && k == gui.KeyHome && !w.modes.AltScreen:
		w.ScrollTo(w.first)
		consume()
		return
	case shift && !ctrl && k == gui.KeyEnd && !w.modes.AltScreen:
		w.ScrollRows(1 << 30)
		consume()
		return
	case ctrl && shift && k == gui.KeyUp:
		w.ScrollRows(-1)
		consume()
		return
	case ctrl && shift && k == gui.KeyDown:
		w.ScrollRows(1)
		consume()
		return
	}
	var out []byte
	if tk, ok := keyMap[ev.KeyCode]; ok {
		out = w.T.EncodeKey(tk, m)
	} else if ctrl {
		// Ctrl+letter and Ctrl+symbol arrive as key events, not chars.
		if r, ok := ctrlRune(ev.KeyCode); ok {
			out = terminal.EncodeRune(r, m)
		}
	}
	if out == nil {
		return
	}
	consume()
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
	if m&terminal.ModCtrl != 0 && m&terminal.ModAlt == 0 {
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
		out = terminal.EncodeRune(r, m&terminal.ModAlt)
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
	if s == "" {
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
	row = int(y / w.p.cellH)
	col = int(x / w.p.cellW)
	row = min(max(row, 0), max(len(w.snap)-1, 0))
	col = min(max(col, 0), max(w.snapCols-1, 0))
	return row, col
}

func (w *Terminal) pos(row, col int) terminal.Pos {
	return terminal.Pos{Row: w.viewTop + int64(row), Col: col}
}

// reporting: the program receives the mouse (Shift overrides, for
// selecting text in vim or htop).
func (w *Terminal) reporting(ev *gui.Event) bool {
	return w.modes.Mouse != terminal.MouseOff && !ev.Modifiers.Has(gui.ModShift) && w.follow
}

func button(b gui.MouseButton) terminal.MouseButton {
	switch b {
	case gui.MouseRight:
		return terminal.MouseRight
	case gui.MouseMiddle:
		return terminal.MouseMiddle
	}
	return terminal.MouseLeft
}

func (w *Terminal) onPress(ctx gui.EventCtx) {
	ev := ctx.Event
	win := ctx.Window
	win.SetFocus(w.opt.ID)
	ctx.Consume()
	x, y := ev.MouseX, ev.MouseY
	if x >= w.width-w.sbW {
		w.scrollbarPress(y, win)
		return
	}
	row, col := w.cellAt(x, y)
	m := mods(ev)
	if w.reporting(ev) {
		b := button(ev.MouseButton)
		w.send(w.T.EncodeMouse(terminal.MousePress, b, col, row, m))
		w.mouseDown = b
		win.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				r, c := w.cellAt(ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY)
				w.send(w.T.EncodeMouse(terminal.MouseMotion, w.mouseDown, c, r, mods(ctx.Event)))
			},
			MouseUp: func(ctx gui.EventCtx) {
				r, c := w.cellAt(ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY)
				w.send(w.T.EncodeMouse(terminal.MouseRelease, w.mouseDown, c, r, mods(ctx.Event)))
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
	if m&terminal.ModCtrl != 0 {
		if uri := w.linkAt(row, col); uri != "" && w.opt.OnOpenLink != nil {
			w.opt.OnOpenLink(uri)
			return
		}
	}
	now := time.Now()
	if now.Sub(w.lastClick) < 400*time.Millisecond && abs(x-w.lastX) < 4 && abs(y-w.lastY) < 4 {
		w.clicks = w.clicks%3 + 1
	} else {
		w.clicks = 1
	}
	w.lastClick, w.lastX, w.lastY = now, x, y
	mode := terminal.SelectChar
	switch {
	case m&terminal.ModAlt != 0:
		mode = terminal.SelectBlock
	case w.clicks == 2:
		mode = terminal.SelectWord
	case w.clicks == 3:
		mode = terminal.SelectLine
	}
	p := w.pos(row, col)
	if m&terminal.ModShift != 0 && w.hasSelection() && mode == terminal.SelectChar {
		w.T.ExtendSelection(p)
	} else if mode == terminal.SelectChar {
		w.T.ClearSelection()
	} else {
		w.T.StartSelection(p, mode)
	}
	w.dragging, w.dragMoved = true, false
	anchor := p
	w.Wake()
	win.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			lx, ly := ctx.Event.MouseX-w.originX, ctx.Event.MouseY-w.originY
			// Autoscroll while the pointer is above or below the grid.
			if ly < 0 {
				w.ScrollRows(-1)
			} else if ly > float32(len(w.snap))*w.p.cellH {
				w.ScrollRows(1)
			}
			r, c := w.cellAt(lx, ly)
			if !w.dragMoved && mode == terminal.SelectChar {
				w.T.StartSelection(anchor, mode)
			}
			w.dragMoved = true
			w.T.ExtendSelection(w.pos(r, c))
			w.Wake()
		},
		MouseUp: func(ctx gui.EventCtx) {
			w.dragging = false
			ctx.Window.MouseUnlock()
		},
	})
}

func iabs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func abs(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

func (w *Terminal) scrollbarPress(y float32, win *gui.Window) {
	track := w.height
	y0, h, ok := w.thumb(track)
	if !ok {
		return
	}
	if y < y0 || y > y0+h {
		page := max(1, len(w.snap)-1)
		if y < y0 {
			w.ScrollRows(-page)
		} else {
			w.ScrollRows(page)
		}
		return
	}
	startY, startTop := y, w.viewTop
	total := float32(w.screenTop - w.first)
	win.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			ly := ctx.Event.MouseY - w.originY
			top := startTop + int64((ly-startY)*total/max(1, track-h))
			if top >= w.screenTop {
				w.ScrollRows(1 << 30)
			} else {
				w.ScrollTo(top)
			}
		},
		MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
	})
}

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
		b := terminal.MouseWheelUp
		if n < 0 {
			b = terminal.MouseWheelDown
		}
		for range min(iabs(n), 10) {
			w.send(w.T.EncodeMouse(terminal.MousePress, b, col, row, mods(ev)))
		}
	case w.modes.AltScreen && w.T.WheelAsArrows():
		k := terminal.KeyUp
		if n < 0 {
			k = terminal.KeyDown
		}
		for range min(iabs(n), 10) {
			w.send(w.T.EncodeKey(k, 0))
		}
	case !w.modes.AltScreen:
		w.ScrollRows(-n)
	}
}

func (w *Terminal) onMouseMove(ctx gui.EventCtx) {
	ev := ctx.Event
	if ev.MouseX >= w.width-w.sbW {
		ctx.Window.SetMouseCursorArrow()
		return
	}
	ctx.Window.SetMouseCursorIBeam()
	row, col := w.cellAt(ev.MouseX, ev.MouseY)
	if w.modes.Mouse == terminal.MouseMotionAll && w.reporting(ev) {
		w.send(w.T.EncodeMouse(terminal.MouseMotion, terminal.MouseNoButton, col, row, mods(ev)))
	}
	var link uint16
	if ev.Modifiers.Has(gui.ModCtrl) && row < len(w.snap) && col < len(w.snap[row].Cells) {
		link = w.snap[row].Cells[col].Link
		if link != 0 || w.linkAt(row, col) != "" {
			ctx.Window.SetMouseCursorPointingHand()
		}
	}
	if link != w.hoverLink {
		w.hoverLink = link
		w.markAll()
		w.Wake()
	}
}

func (w *Terminal) onMouseLeave(gui.EventCtx) {
	if w.hoverLink != 0 {
		w.hoverLink = 0
		w.markAll()
	}
}

var urlRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// linkAt returns the OSC 8 hyperlink under a cell, or a URL written in the
// row's text there.
func (w *Terminal) linkAt(row, col int) string {
	if row >= len(w.snap) || col >= len(w.snap[row].Cells) {
		return ""
	}
	rv := &w.snap[row]
	if id := rv.Cells[col].Link; id != 0 {
		w.T.Lock()
		defer w.T.Unlock()
		return w.T.LinkURI(id)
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
			return string(b[loc[0]:loc[1]])
		}
	}
	return ""
}
