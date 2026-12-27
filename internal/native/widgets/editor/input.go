package editor

import (
	"time"

	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/editor"
)

// doubleClick is the longest time between two clicks that are one.
const doubleClick = 400 * time.Millisecond

var motions = map[gui.KeyCode]core.Motion{
	gui.KeyLeft: core.Left, gui.KeyRight: core.Right, gui.KeyUp: core.Up, gui.KeyDown: core.Down,
	gui.KeyHome: core.LineStart, gui.KeyEnd: core.LineEnd, gui.KeyPageUp: core.PageUp, gui.KeyPageDown: core.PageDown,
}

// withCtrl are the motions that are others with Ctrl.
var withCtrl = map[gui.KeyCode]core.Motion{
	gui.KeyLeft: core.WordLeft, gui.KeyRight: core.WordRight, gui.KeyHome: core.DocStart, gui.KeyEnd: core.DocEnd,
}

// pressed takes the keys that count apart. Super is Ctrl, as on a Mac.
func pressed(e *gui.Event) (ctrl, shift, alt bool) {
	m := e.Modifiers
	return m.Has(gui.ModCtrl) || m.Has(gui.ModSuper), m.Has(gui.ModShift), m.Has(gui.ModAlt)
}

func (e *Editor) onKey(ctx gui.EventCtx) {
	ev, w := ctx.Event, ctx.Window
	if e.editable && w.IMEComposing() {
		ctx.Consume() // it is the input method's
		return
	}
	left := e.leaves
	if e.change(w, func() bool {
		return (e.editable && e.offerKey(ev)) || e.key(ev, w) || (e.editable && e.editKey(ev, w)) || e.Shortcut(ev, w)
	}) {
		ctx.Consume()
	}
	if left && !modifier(ev.KeyCode) {
		e.leaves = false
	}
}

func modifier(k gui.KeyCode) bool {
	switch k {
	case gui.KeyLeftShift, gui.KeyRightShift, gui.KeyLeftControl, gui.KeyRightControl, gui.KeyLeftAlt, gui.KeyRightAlt, gui.KeyLeftSuper, gui.KeyRightSuper:
		return true
	}
	return false
}

// key does what a key means to the text, and reports whether it means
// anything.
func (e *Editor) key(ev *gui.Event, w *gui.Window) bool {
	ctrl, shift, alt := pressed(ev)
	d := e.S.Doc
	if m, ok := motions[ev.KeyCode]; ok && !alt {
		if ctrl {
			switch ev.KeyCode {
			case gui.KeyUp:
				e.scroll(w, float64(e.S.View.ScrollX), e.S.View.ScrollY-float64(e.S.View.LineHeight))
				return true
			case gui.KeyDown:
				e.scroll(w, float64(e.S.View.ScrollX), e.S.View.ScrollY+float64(e.S.View.LineHeight))
				return true
			}
			if m, ok = withCtrl[ev.KeyCode]; !ok {
				return false
			}
		}
		e.S.Move(m, shift)
		e.S.RevealPrimary()
		return true
	}
	head := d.Primary().Head
	switch k := ev.KeyCode; {
	case k == gui.KeyMenu, k == gui.KeyF10 && shift && !ctrl && !alt:
		e.S.RevealPrimary()
		w.QueueCommand(e.openMenu)
	case k == gui.KeyEscape && e.bar != noBar:
		e.closeBar(w)
	case k == gui.KeyEscape && (len(d.Selections()) > 1 || !d.Primary().Empty()):
		d.CollapseToPrimary()
	case !ctrl:
		return false
	case k == gui.KeyC && !shift && !alt:
		w.SetClipboard(d.Copy())
	case k == gui.KeyA && !shift && !alt:
		d.SelectAll()
	case k == gui.KeyL && !shift && !alt:
		d.SelectRange(d.LineRange(head))
	case k == gui.KeyD && !shift && !alt:
		d.SelectNextOccurrence()
		e.S.RevealPrimary()
	case e.opt.Plain:
		return false
	case k == gui.KeyLeftBracket && alt:
		e.S.FoldAll()
		e.S.View.Clamp(e.S.Rows.Count())
	case k == gui.KeyRightBracket && alt:
		e.S.UnfoldAll()
	case k == gui.KeyLeftBracket && shift:
		e.S.FoldAround(head)
		e.S.RevealPrimary()
		e.S.View.Clamp(e.S.Rows.Count())
	case k == gui.KeyRightBracket && shift:
		e.S.Fold(e.S.Doc.Text().LineOf(head), false)
	default:
		return false
	}
	return true
}

// Shortcut handles the keys that work wherever the focus is in what the text
// belongs to: those of search and of going to a line. The owner passes on what
// nothing else took.
func (e *Editor) Shortcut(ev *gui.Event, w *gui.Window) bool {
	if ev.Type != gui.EventKeyDown {
		return false
	}
	ctrl, shift, alt := pressed(ev)
	switch k := ev.KeyCode; {
	case k == gui.KeyG && ctrl && alt:
		e.openLine(w)
	case k == gui.KeyF3, k == gui.KeyG && ctrl:
		e.next(w, shift)
	case k == gui.KeyF8 && !ctrl && !alt:
		e.nextProblem(w, shift)
	case k == gui.KeyF && ctrl && !shift && !alt:
		e.openFind(w)
	default:
		return false
	}
	return true
}

// scroll goes to a place, and reports whether that is another one.
func (e *Editor) scroll(w *gui.Window, x, y float64) bool {
	v := &e.S.View
	wasX, wasY := v.ScrollX, v.ScrollY
	v.ScrollX, v.ScrollY = float32(x), y
	if e.wrap {
		v.ScrollX = 0
	}
	v.Clamp(e.S.Rows.Count())
	moved := v.ScrollX != wasX || v.ScrollY != wasY
	if moved {
		e.noHint(w)
		e.again(w)
	}
	return moved
}

// onWheel scrolls by rows, by parts of one on a touchpad; with Shift sideways.
// At the end of the text it is for the page around it.
func (e *Editor) onWheel(ctx gui.EventCtx) {
	dx, dy := ctx.Event.ScrollX, ctx.Event.ScrollY
	if ctx.Event.Modifiers.Has(gui.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	v := &e.S.View
	if e.scroll(ctx.Window, float64(v.ScrollX-dx*v.CharWidth*3), v.ScrollY-float64(dy*v.LineHeight)) {
		ctx.Consume()
	}
}

func (e *Editor) offsetAt(x, y float32) int { return e.S.OffsetAt(x-e.left(), y) }

func (e *Editor) onPress(ctx gui.EventCtx) {
	ctx.Consume()
	e.popup = nil
	e.noHint(ctx.Window)
	e.Focus(ctx.Window)
	x, y := ctx.Event.MouseX, ctx.Event.MouseY
	d := e.S.Doc
	r := e.S.Rows.At(e.S.View.LineAt(y, e.S.Rows.Count()))
	if at, width, ok := e.foldMark(r); ok && x >= at && x < at+width {
		e.S.Fold(r.Line, false)
		e.again(ctx.Window)
		return
	}
	now, near := ctx.Window.Now(), func(a, b float32) bool { return a-b < 4 && b-a < 4 }
	c := &e.click
	if now.Sub(c.at) < doubleClick && near(x, c.x) && near(y, c.y) {
		c.count = c.count%3 + 1
	} else {
		c.count = 1
	}
	c.at, c.x, c.y = now, x, y

	_, shift, alt := pressed(ctx.Event)
	at := e.offsetAt(x, y)
	unit := func(off int) (int, int) { return off, off }
	switch {
	case alt:
		d.AddCursor(at)
		e.again(ctx.Window)
		return
	case c.count == 2:
		unit = d.WordRange
	case c.count == 3:
		unit = d.LineRange
	}
	from, to := unit(at)
	if c.count == 1 && shift {
		from, to = d.Primary().Anchor, d.Primary().Anchor
	}
	e.startDrag(ctx.Window, unit, from, to, x, y)
}

// onGutter folds at the arrows, and selects lines at their numbers.
func (e *Editor) onGutter(ctx gui.EventCtx) {
	ctx.Consume()
	e.Focus(ctx.Window)
	x, y := ctx.Event.MouseX, ctx.Event.MouseY
	d := e.S.Doc
	r := e.S.Rows.At(e.S.View.LineAt(y, e.S.Rows.Count()))
	if e.folds() && x >= e.gutterWidth()-foldWidth() {
		if e.S.Fold(r.Line, r.Hides == 0) {
			e.S.View.Clamp(e.S.Rows.Count())
			e.again(ctx.Window)
		}
		return
	}
	from, to := d.LineRange(d.Text().LineStart(r.Line))
	if _, shift, _ := pressed(ctx.Event); shift {
		from = min(from, d.Primary().From())
	}
	e.startDrag(ctx.Window, d.LineRange, from, to, 0, y)
}

// folds says whether there are arrows beside the lines.
func (e *Editor) folds() bool { return !e.opt.Plain && e.lines == nil }

func (e *Editor) onGutterMove(ctx gui.EventCtx) {
	if e.folds() && ctx.Event.MouseX >= e.gutterWidth()-foldWidth() {
		ctx.Window.SetMouseCursorPointingHand()
	} else {
		ctx.Window.SetMouseCursorArrow()
	}
}

func (e *Editor) onMove(ctx gui.EventCtx) {
	e.pointAt(ctx.Window, ctx.Event.MouseX, ctx.Event.MouseY)
	r := e.S.Rows.At(e.S.View.LineAt(ctx.Event.MouseY, e.S.Rows.Count()))
	if at, width, ok := e.foldMark(r); ok && ctx.Event.MouseX >= at && ctx.Event.MouseX < at+width {
		ctx.Window.SetMouseCursorPointingHand()
		return
	}
	ctx.Window.SetMouseCursorIBeam()
}

// drag is a selection that the pointer still makes.
type drag struct {
	// unit is what it goes by: characters, words or lines.
	unit     func(off int) (int, int)
	from, to int // where it began
	x, y     float32
	timer    *time.Timer
}

func (e *Editor) startDrag(w *gui.Window, unit func(int) (int, int), from, to int, x, y float32) {
	e.drag = drag{unit: unit, from: from, to: to, x: x, y: y}
	e.leaves = false
	e.solid(w)
	e.dragged(w)
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			e.drag.x, e.drag.y = ctx.Event.MouseX-e.x, ctx.Event.MouseY-e.y
			e.dragged(ctx.Window)
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			if e.drag.timer != nil {
				e.drag.timer.Stop()
			}
			e.drag = drag{}
		},
	})
}

// dragged selects up to the pointer. While that is above or below the text it
// scrolls there, the faster the further away.
func (e *Editor) dragged(w *gui.Window) {
	g := &e.drag
	if g.unit == nil {
		return
	}
	v := &e.S.View
	beyond := min(g.y, 0) + max(g.y-v.Height, 0)
	if beyond != 0 && g.timer == nil {
		e.scroll(w, float64(v.ScrollX), v.ScrollY+float64(beyond)/2)
		g.timer = time.AfterFunc(16*time.Millisecond, func() {
			w.QueueCommand(func(w *gui.Window) {
				g.timer = nil
				e.dragged(w)
			})
		})
	}
	a, b := g.unit(e.offsetAt(g.x, min(max(g.y, 0), v.Height-1)))
	if a < g.from {
		e.S.Doc.SelectRange(g.to, a)
	} else {
		e.S.Doc.SelectRange(g.from, max(b, g.to))
	}
	e.again(w)
}
