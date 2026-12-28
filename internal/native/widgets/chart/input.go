package chart

import (
	"github.com/go-gui-org/go-gui/gui"
)

func (v *View) onMove(ctx gui.EventCtx) { v.point(ctx.Window, ctx.Event.MouseX) }

// point moves the cursor of the page to the samples at x.
func (v *View) point(w *gui.Window, x float32) {
	was, on := v.Span.Cursor()
	if x < v.px.gutter || x > v.px.gutter+v.plotW() {
		v.Span.Leave()
	} else if at, ok := v.c.At(v.timeAt(x), 0, v.hidden); ok {
		v.Span.Point(at.T)
	}
	if now, is := v.Span.Cursor(); is != on || now != was {
		w.InvalidateLayout()
	}
}

// onPress begins to drag over a time, which is zoomed to at the end. Twice
// shows all again.
func (v *View) onPress(ctx gui.EventCtx) {
	ctx.Consume()
	w, x := ctx.Window, ctx.Event.MouseX
	w.SetFocus(v.ID)
	again := w.Now().Sub(v.pressed) < doubles && max(x-v.pressX, v.pressX-x) < drags
	v.pressed, v.pressX = w.Now(), x
	if again {
		v.reset(w)
		return
	}
	left := ctx.Layout.Shape.X
	v.from = v.timeAt(x)
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			now := ctx.Event.MouseX - left
			v.drag = v.drag || max(now-x, x-now) >= drags
			v.to = v.timeAt(now)
			v.over++
			v.point(ctx.Window, min(max(now, v.px.gutter), v.px.gutter+v.plotW()))
			ctx.Window.InvalidateLayout()
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			if v.drag {
				v.Span.Zoom(v.from, v.to)
			}
			v.drag = false
			v.over++
			ctx.Window.InvalidateLayout()
		},
	})
}

func (v *View) reset(w *gui.Window) {
	v.Span.Reset()
	w.InvalidateLayout()
}

// Escape lets go of the zoom, then of the cursor.
func (v *View) Escape(w *gui.Window) bool {
	_, on := v.Span.Cursor()
	switch {
	case v.Span.Zoomed():
		v.Span.Reset()
	case on:
		v.Span.Leave()
	default:
		return false
	}
	w.InvalidateLayout()
	return true
}

// cursor is where it is, if it is in sight, or where it would begin.
func (v *View) cursor() (t float64, on bool) {
	shown := v.Span.Shown()
	if t, on = v.Span.Cursor(); on && t >= shown.From && t <= shown.To {
		return t, true
	}
	return shown.To, false
}

// onChar zooms around the cursor, or around the middle: the signs are on other keys
// on other keyboards.
func (v *View) onChar(ctx gui.EventCtx) {
	around, on := v.cursor()
	if shown := v.Span.Shown(); !on {
		around = (shown.From + shown.To) / 2
	}
	switch ctx.Event.CharCode {
	case '+', '=':
		v.Span.ZoomBy(0.5, around)
	case '-', '_':
		v.Span.ZoomBy(2, around)
	case '0':
		v.Span.Reset()
	default:
		return
	}
	ctx.Consume()
	ctx.Window.InvalidateLayout()
}

func (v *View) onKey(ctx gui.EventCtx) {
	e := ctx.Event
	cursor, on := v.cursor()
	step := func(by int) {
		if !on {
			by = 0 // it begins at the end
		}
		if t, ok := v.c.Move(cursor, by, v.hidden); ok {
			v.Span.Point(t)
			v.Span.Follow()
		}
	}
	switch shift := e.Modifiers == gui.ModShift; {
	case e.Modifiers != 0 && !shift && e.Modifiers != gui.ModCtrl:
		return
	case e.KeyCode == gui.KeyLeft && shift:
		v.Span.Pan(-0.25)
	case e.KeyCode == gui.KeyRight && shift:
		v.Span.Pan(0.25)
	case e.KeyCode == gui.KeyLeft && e.Modifiers == gui.ModCtrl:
		step(-10)
	case e.KeyCode == gui.KeyRight && e.Modifiers == gui.ModCtrl:
		step(10)
	case e.KeyCode == gui.KeyLeft:
		step(-1)
	case e.KeyCode == gui.KeyRight:
		step(1)
	case e.Modifiers == gui.ModCtrl:
		return
	case e.KeyCode == gui.KeyHome:
		on = true
		step(-1 << 30)
	case e.KeyCode == gui.KeyEnd:
		on = true
		step(1 << 30)
	default:
		return
	}
	ctx.Consume()
	ctx.Window.InvalidateLayout()
}
