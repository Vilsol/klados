package gogui

import (
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
)

// Keys follow the current editor (CodeMirror 6's default, history,
// search and completion keymaps, Tab and Shift+Tab as indentMore and
// indentLess). The README lists them.

func mods(e *gui.Event) (ctrl, shift, alt bool) {
	m := e.Modifiers
	return m.Has(gui.ModCtrl) || m.Has(gui.ModSuper), m.Has(gui.ModShift), m.Has(gui.ModAlt)
}

func (e *Editor) onKeyDown(ctx gui.EventCtx) {
	ev := ctx.Event
	// While an input method composes, keys belong to it.
	if ctx.Window.IMEComposing() {
		ctx.Consume()
		return
	}
	textVer := e.S.Doc.TextVersion()
	handled, reveal := e.key(ev, ctx.Window)
	if handled {
		ctx.Consume()
		e.changed(textVer, reveal)
	}
}

// key runs the command bound to a key; reveal says whether to scroll to
// the caret afterwards.
func (e *Editor) key(ev *gui.Event, w *gui.Window) (handled, reveal bool) {
	d := e.S.Doc
	ctrl, shift, alt := mods(ev)
	ro := e.opt.ReadOnly
	page := e.S.View.PageLines()
	edit := func(f func()) (bool, bool) {
		if ro {
			return true, false
		}
		f()
		e.afterEdit()
		return true, true
	}
	move := func(m editor.Motion) (bool, bool) {
		e.closePopup()
		d.Move(m, shift, page)
		return true, true
	}

	if e.popup != nil {
		if done, rev := e.popupKey(ev); done {
			return true, rev
		}
	}
	switch k := ev.KeyCode; {
	case k == gui.KeyLeft && ctrl:
		return move(editor.WordLeft)
	case k == gui.KeyRight && ctrl:
		return move(editor.WordRight)
	case k == gui.KeyLeft:
		return move(editor.Left)
	case k == gui.KeyRight:
		return move(editor.Right)
	case k == gui.KeyUp && alt && !ro:
		return edit(func() { d.MoveLines(-1) })
	case k == gui.KeyDown && alt && !ro:
		return edit(func() { d.MoveLines(1) })
	case k == gui.KeyUp && ctrl:
		e.S.View.ScrollY -= e.S.View.LineHeight
		e.S.View.Clamp(d.Text().Lines())
		return true, false
	case k == gui.KeyDown && ctrl:
		e.S.View.ScrollY += e.S.View.LineHeight
		e.S.View.Clamp(d.Text().Lines())
		return true, false
	case k == gui.KeyUp:
		return move(editor.Up)
	case k == gui.KeyDown:
		return move(editor.Down)
	case k == gui.KeyHome && ctrl:
		return move(editor.DocStart)
	case k == gui.KeyEnd && ctrl:
		return move(editor.DocEnd)
	case k == gui.KeyHome:
		return move(editor.LineStart)
	case k == gui.KeyEnd:
		return move(editor.LineEnd)
	case k == gui.KeyPageUp:
		return move(editor.PageUp)
	case k == gui.KeyPageDown:
		return move(editor.PageDown)
	case k == gui.KeyBackspace && ctrl:
		return edit(d.DeleteWordBackward)
	case k == gui.KeyBackspace:
		return edit(d.Backspace)
	case k == gui.KeyDelete && ctrl:
		return edit(d.DeleteWordForward)
	case k == gui.KeyDelete:
		return edit(d.DeleteForward)
	case (k == gui.KeyEnter || k == gui.KeyKPEnter) && !ctrl:
		return edit(d.Newline)
	case k == gui.KeyTab && shift, k == gui.KeyLeftBracket && ctrl:
		return edit(d.Dedent)
	case k == gui.KeyTab, k == gui.KeyRightBracket && ctrl:
		if ro {
			return false, false // let focus move on
		}
		return edit(d.Indent)
	case k == gui.KeyEscape:
		switch {
		case e.hover != nil:
			e.hover = nil
		case e.S.Search.Open:
			e.closeSearch(w)
		case len(d.Selections()) > 1 || !d.Primary().Empty():
			d.CollapseToPrimary()
		default:
			return false, false
		}
		return true, false
	case k == gui.KeyF3 || (ctrl && k == gui.KeyG):
		e.findNext(shift)
		return true, true
	}
	if !ctrl {
		return false, false
	}
	switch ev.KeyCode {
	case gui.KeyA:
		d.SelectAll()
		return true, false
	case gui.KeyC:
		if t := d.Copy(); t != "" {
			w.SetClipboard(t)
		}
		return true, false
	case gui.KeyX:
		if ro {
			w.SetClipboard(d.Copy())
			return true, false
		}
		return edit(func() { w.SetClipboard(d.Cut()) })
	case gui.KeyV:
		return edit(func() { d.Paste(w.GetClipboard()) })
	case gui.KeyZ:
		if shift {
			return edit(func() { d.Redo() })
		}
		return edit(func() { d.Undo() })
	case gui.KeyY:
		return edit(func() { d.Redo() })
	case gui.KeySlash:
		return edit(d.ToggleComment)
	case gui.KeyK:
		if shift {
			return edit(d.DeleteLine)
		}
	case gui.KeyD:
		if shift {
			return false, false
		}
		d.SelectNextOccurrence()
		return true, true
	case gui.KeyL:
		if shift && e.S.Search.Open {
			d.SelectAllMatches(&e.S.Search)
			return true, true
		}
		a, b := d.LineRange(d.Primary().Head)
		d.SelectRange(a, b)
		return true, true
	case gui.KeyF:
		e.openSearch(w)
		return true, false
	case gui.KeySpace:
		e.openCompletion(true)
		return true, false
	case gui.KeyS:
		if e.opt.OnSave != nil {
			e.opt.OnSave()
			return true, false
		}
	}
	return false, false
}

// afterEdit keeps the completion popup in step with typing.
func (e *Editor) afterEdit() {
	if e.popup != nil && !e.popup.p.Refilter(e.S) {
		e.closePopup()
	}
	e.hover = nil
}

func (e *Editor) onChar(ctx gui.EventCtx) {
	ev := ctx.Event
	if ctx.Window.IMEComposing() {
		ctx.Consume() // raw keystrokes of a composition: the preedit shows them
		return
	}
	ctrl, _, alt := mods(ev)
	if ctrl && !alt {
		return // shortcuts arrive as key events
	}
	var t string
	if utf8.RuneCountInString(ev.IMEText) > 1 {
		t = ev.IMEText // an input method's commit
	} else {
		r := rune(ev.CharCode)
		if r < 0x20 || r == 0x7f || !utf8.ValidRune(r) {
			return
		}
		t = string(r)
	}
	ctx.Consume()
	if e.opt.ReadOnly {
		return
	}
	textVer := e.S.Doc.TextVersion()
	e.S.Doc.Type(t)
	e.afterEdit()
	e.changed(textVer, true)
	e.maybeComplete(t)
}

// local converts a window point to text-canvas coordinates.
func (e *Editor) local(x, y float32) (float32, float32) { return x - e.originX, y - e.originY }

// offsetAt is the document offset under a text-canvas point.
func (e *Editor) offsetAt(x, y float32) int {
	r := e.S.Doc.Text()
	line := e.S.View.LineAt(y, r.Lines())
	s := r.Line(line)
	return r.LineStart(line) + e.S.View.OffsetInLine(s, x-e.textLeft(), e.S.Doc.Tab)
}

func (e *Editor) onClick(ctx gui.EventCtx) {
	ev := ctx.Event
	w := ctx.Window
	if sh := ctx.Layout.Shape; sh != nil {
		e.originX, e.originY = sh.X, sh.Y
	}
	w.SetFocus(e.opt.ID)
	ctx.Consume()
	x, y := ev.MouseX, ev.MouseY
	if e.scrollbarPress(x, y, w) {
		return
	}
	if e.popup != nil && e.popupClick(x, y) {
		e.ver++
		return
	}
	e.closePopup()
	e.hover = nil
	_, shift, alt := mods(ev)
	now := time.Now()
	if now.Sub(e.lastClick) < 400*time.Millisecond && abs(x-e.lastX) < 4 && abs(y-e.lastY) < 4 {
		e.clicks = e.clicks%3 + 1
	} else {
		e.clicks = 1
	}
	e.lastClick, e.lastX, e.lastY = now, x, y
	d := e.S.Doc
	off := e.offsetAt(x, y)
	switch {
	case alt:
		d.AddCursor(off)
		e.dragUnit = 0
	case e.clicks == 2:
		e.dragFrom, e.dragTo = d.WordRange(off)
		d.SelectRange(e.dragFrom, e.dragTo)
		e.dragUnit = 2
	case e.clicks == 3:
		e.dragFrom, e.dragTo = d.LineRange(off)
		d.SelectRange(e.dragFrom, e.dragTo)
		e.dragUnit = 3
	default:
		d.SetCursor(off, shift)
		e.dragUnit = 1
	}
	e.changed(d.TextVersion(), false)
	if e.dragUnit == 0 {
		return
	}
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) { e.dragTo2(e.local(ctx.Event.MouseX, ctx.Event.MouseY)) },
		MouseUp:   func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
	})
}

// dragTo2 extends the selection to a dragged point, by character, word or
// line as the press started, scrolling when the point leaves the view.
func (e *Editor) dragTo2(x, y float32) {
	d := e.S.Doc
	v := &e.S.View
	if y < 0 {
		v.ScrollY += y
	} else if y > v.Height {
		v.ScrollY += y - v.Height
	}
	v.Clamp(d.Text().Lines())
	off := e.offsetAt(x, y)
	switch e.dragUnit {
	case 1:
		d.SelectRange(d.Primary().Anchor, off)
	case 2, 3:
		a, b := d.WordRange(off)
		if e.dragUnit == 3 {
			a, b = d.LineRange(off)
		}
		if a < e.dragFrom {
			d.SelectRange(e.dragTo, a)
		} else {
			d.SelectRange(e.dragFrom, max(b, e.dragTo))
		}
	}
	e.ver++
}

func abs(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

// onGutterClick selects the clicked line (shift extends).
func (e *Editor) onGutterClick(ctx gui.EventCtx) {
	ctx.Window.SetFocus(e.opt.ID)
	ctx.Consume()
	d := e.S.Doc
	r := d.Text()
	line := e.S.View.LineAt(ctx.Event.MouseY, r.Lines())
	a, b := d.LineRange(r.LineStart(line))
	_, shift, _ := mods(ctx.Event)
	if shift {
		p := d.Primary()
		d.SelectRange(min(p.From(), a), max(p.To(), b))
	} else {
		d.SelectRange(a, b)
	}
	e.changed(d.TextVersion(), false)
}

// scrollbarPress starts a thumb drag or pages on a track click.
func (e *Editor) scrollbarPress(x, y float32, w *gui.Window) bool {
	v := &e.S.View
	lines := e.S.Doc.Text().Lines()
	if x >= e.width-e.sbW {
		y0, h, ok := e.vThumb(lines)
		if !ok {
			return false
		}
		if y < y0 || y > y0+h {
			v.ScrollY += float32(sign(y-y0)) * v.Height
			v.Clamp(lines)
			e.ver++
			return true
		}
		total := float32(lines)*v.LineHeight + v.LineHeight
		startY, startScroll := y, v.ScrollY
		w.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				_, ly := e.local(ctx.Event.MouseX, ctx.Event.MouseY)
				v.ScrollY = startScroll + (ly-startY)*(total-v.Height)/max(1, e.height-h)
				v.Clamp(lines)
				e.ver++
			},
			MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
		})
		return true
	}
	if y >= e.height-e.sbW {
		x0, wd, ok := e.hThumb()
		if !ok {
			return false
		}
		total := v.ContentWidth + 4*v.CharWidth
		startX, startScroll := x, v.ScrollX
		if x < x0 || x > x0+wd {
			v.ScrollX += float32(sign(x-x0)) * v.Width
			v.Clamp(lines)
			e.ver++
			return true
		}
		w.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				lx, _ := e.local(ctx.Event.MouseX, ctx.Event.MouseY)
				v.ScrollX = startScroll + (lx-startX)*(total-v.Width)/max(1, e.width-e.sbW-wd)
				v.Clamp(lines)
				e.ver++
			},
			MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
		})
		return true
	}
	return false
}

func sign(f float32) int {
	if f < 0 {
		return -1
	}
	return 1
}

// onScroll scrolls by the wheel's lines (a trackpad's fractions too);
// Shift turns vertical into horizontal.
func (e *Editor) onScroll(ctx gui.EventCtx) {
	ev := ctx.Event
	dx, dy := ev.ScrollX, ev.ScrollY
	if ev.Modifiers.Has(gui.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	if dx != dx || dy != dy { // NaN
		return
	}
	v := &e.S.View
	v.ScrollY -= dy * v.LineHeight
	v.ScrollX -= dx * v.CharWidth * 3
	v.Clamp(e.S.Doc.Text().Lines())
	e.hover = nil
	e.ver++
	ctx.Consume()
}

// ScrollBy scrolls by pixels (the scripted scroll test).
func (e *Editor) ScrollBy(dx, dy float32) {
	v := &e.S.View
	v.ScrollX += dx
	v.ScrollY += dy
	v.Clamp(e.S.Doc.Text().Lines())
	e.ver++
}

func (e *Editor) onMouseMove(ctx gui.EventCtx) {
	ctx.Window.SetMouseCursorIBeam()
	e.hoverAt(ctx.Event.MouseX, ctx.Event.MouseY)
}

func (e *Editor) onMouseLeave(gui.EventCtx) {
	if e.hover != nil {
		e.hover = nil
		e.ver++
	}
}
