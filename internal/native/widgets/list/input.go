package list

import (
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	core "github.com/Vilsol/klados/internal/ui/list"
)

const (
	// edge is how near its right edge a column is taken by.
	edge = 5
	// doubleClick is the longest time between two clicks that are one.
	doubleClick = 400 * time.Millisecond
	// sideways is how far the arrows and one line of the wheel scroll.
	sideways = 48
)

var moves = map[gui.KeyCode]core.Move{
	gui.KeyUp: core.Up, gui.KeyDown: core.Down, gui.KeyPageUp: core.PageUp, gui.KeyPageDown: core.PageDown,
	gui.KeyHome: core.Home, gui.KeyEnd: core.End,
}

func (l *List) onKey(ctx gui.EventCtx) {
	e := ctx.Event
	if l.Shortcut(e, ctx.Window) {
		ctx.Consume()
		return
	}
	if e.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) != 0 {
		return
	}
	if m, ok := moves[e.KeyCode]; ok {
		before, had := l.T.Selected()
		if key, ok := l.T.Move(m); ok && (!had || key != before) {
			l.tell(l.opt.OnSelect, ctx.Window, key)
		}
	} else {
		switch e.KeyCode {
		case gui.KeyLeft:
			l.T.ScrollLeft(-sideways)
			l.version++
		case gui.KeyRight:
			l.T.ScrollLeft(sideways)
			l.version++
		case gui.KeyEnter, gui.KeyKPEnter:
			key, ok := l.T.Selected()
			if !ok {
				return
			}
			l.open(ctx.Window, key)
		default:
			return
		}
	}
	ctx.Consume()
	l.again(ctx.Window)
}

func (l *List) tell(fn func(*gui.Window, realtime.ObjectKey), w *gui.Window, key realtime.ObjectKey) {
	if fn != nil {
		fn(w, key)
	}
}

func (l *List) open(w *gui.Window, key realtime.ObjectKey) {
	l.T.SetOpened(key.UID)
	l.tell(l.opt.OnOpen, w, key)
}

func (l *List) onPress(ctx gui.EventCtx) {
	l.Focus(ctx.Window)
	ctx.Consume()
	l.press(l.T.RowAt(ctx.Event.MouseY), ctx.Window)
}

// onRowAction is a press of the shape behind a row, which only assistive
// technology reaches: there is no pointer.
func (l *List) onRowAction(ctx gui.EventCtx) {
	ctx.Consume()
	s := ctx.Layout.Shape
	l.press(l.T.RowAt(s.Y+s.Height/2-l.bodyY), ctx.Window)
}

func (l *List) press(row int, w *gui.Window) {
	if key, ok := l.T.Select(row); ok {
		l.tell(l.opt.OnSelect, w, key)
		l.open(w, key)
	}
	l.again(w)
}

func (l *List) onMove(ctx gui.EventCtx) {
	before := l.T.Version()
	l.T.Point(ctx.Event.MouseY)
	if l.T.Version() != before {
		ctx.Window.InvalidateLayout()
	}
}

func (l *List) onLeave(ctx gui.EventCtx) {
	// Between the two canvases of the rows it leaves one and enters the other.
	ctx.Window.QueueCommand(func(w *gui.Window) {
		if !w.IsHovered(l.id("body-pinned")) && !w.IsHovered(l.id("body-main")) {
			before := l.T.Version()
			l.T.Point(-1)
			if l.T.Version() != before {
				w.InvalidateLayout()
			}
		}
	})
}

func (l *List) onWheel(ctx gui.EventCtx) {
	e := ctx.Event
	dx, dy := e.ScrollX, e.ScrollY
	if e.Modifiers.Has(gui.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	ctx.Consume()
	before := l.T.Version()
	if dx != 0 {
		l.T.ScrollLeft(-dx * sideways / 3)
		l.version++
		ctx.Window.InvalidateLayout()
	}
	if dy != 0 {
		l.T.ScrollBy(-float64(dy*gui.CurrentTheme().ScrollMultiplier), !e.ScrollPrecise)
	}
	if l.T.Version() != before {
		l.again(ctx.Window)
	}
}

// drag follows the pointer until the button is released. at is told where the
// pointer is in the window.
func (l *List) follow(w *gui.Window, at func(x, y float32), done func()) {
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			at(ctx.Event.MouseX, ctx.Event.MouseY)
			l.version++
			l.again(ctx.Window)
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			if done != nil {
				done()
			}
			l.version++
			l.again(ctx.Window)
		},
	})
}

func (l *List) vThumb() (at, length float64, ok bool) {
	return core.Thumb(float64(l.height), float64(l.height), float64(l.T.Total())*float64(l.T.RowHeight()), l.T.Top())
}

func (l *List) hThumb() (at, length float64, ok bool) {
	size, content := l.across()
	return core.Thumb(float64(l.width), size, content, float64(l.T.Left()))
}

// across is how much of the columns that scroll sideways is in view, and how
// wide they are.
func (l *List) across() (size, content float64) {
	spans := l.T.Spans()
	for i, c := range l.T.Columns() {
		if !c.Pinned {
			content = max(content, float64(spans[i].X+spans[i].W))
		}
	}
	return float64(l.width - l.T.PinnedWidth()), content
}

func (l *List) onVBarPress(ctx gui.EventCtx) {
	ctx.Consume()
	at, length, ok := l.vThumb()
	if !ok {
		return
	}
	y := float64(ctx.Event.MouseY)
	if y < at || y > at+length {
		l.T.ScrollBy(float64(l.height)*sign(y-at), true) // a page towards it
		l.again(ctx.Window)
		return
	}
	size, content, grip := float64(l.height), float64(l.T.Total())*float64(l.T.RowHeight()), y-at
	l.follow(ctx.Window, func(_, wy float32) {
		l.T.ScrollTo(core.Dragged(size, size, content, float64(wy-l.bodyY)-grip))
	}, nil)
}

func (l *List) onHBarPress(ctx gui.EventCtx) {
	ctx.Consume()
	at, length, ok := l.hThumb()
	if !ok {
		return
	}
	x := float64(ctx.Event.MouseX)
	size, content := l.across()
	if x < at || x > at+length {
		l.T.ScrollLeft(float32(size * sign(x-at)))
		l.version++
		l.again(ctx.Window)
		return
	}
	left, grip := ctx.Layout.Shape.X, x-at
	l.follow(ctx.Window, func(wx, _ float32) {
		l.T.ScrollLeft(float32(core.Dragged(float64(l.width), size, content, float64(wx-left)-grip)) - l.T.Left())
	}, nil)
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}

func (l *List) onBarMove(ctx gui.EventCtx) { l.setBarOver(true, ctx.Window) }

func (l *List) onBarLeave(ctx gui.EventCtx) { l.setBarOver(false, ctx.Window) }

func (l *List) setBarOver(over bool, w *gui.Window) {
	if l.barOver != over {
		l.barOver = over
		l.version++
		w.InvalidateLayout()
	}
}

// columnAt is the column under x, which is where in the header canvas of ctx
// the pointer is, and whether its right edge is meant.
func (l *List) columnAt(ctx gui.EventCtx) (col int, atEdge bool) {
	pinned := ctx.Layout.Shape.ID == l.id("head-pinned")
	x := ctx.Event.MouseX
	if !pinned {
		x += l.T.Left()
	}
	col = -1
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		if c.Pinned != pinned || x < s.X {
			continue
		}
		if x >= s.X+s.W-edge && x < s.X+s.W+edge {
			return i, true
		}
		if x < s.X+s.W {
			col = i
		}
	}
	return col, false
}

func (l *List) onHeadMove(ctx gui.EventCtx) {
	col, atEdge := l.columnAt(ctx)
	if atEdge {
		ctx.Window.SetMouseCursorEW()
	} else if col >= 0 {
		ctx.Window.SetMouseCursorPointingHand()
	}
	if col != l.headOver || atEdge != l.edgeOver {
		l.headOver, l.edgeOver = col, atEdge
		l.version++
		ctx.Window.InvalidateLayout()
	}
}

func (l *List) onHeadLeave(ctx gui.EventCtx) {
	l.headOver, l.edgeOver = -1, false
	l.version++
	ctx.Window.InvalidateLayout()
}

func (l *List) onHeadPress(ctx gui.EventCtx) {
	ctx.Consume()
	col, atEdge := l.columnAt(ctx)
	if col < 0 {
		return
	}
	if !atEdge {
		l.sort(l.T.Columns()[col].ID, ctx)
		return
	}
	now := time.Now()
	if l.pressCol == col && now.Sub(l.pressed) < doubleClick {
		l.pressCol = -1
		l.T.Resize(col, l.natural(col))
		l.version++
		l.again(ctx.Window)
		return
	}
	l.pressCol, l.pressed = col, now
	l.drag = col
	from, width := ctx.Event.MouseX+ctx.Layout.Shape.X, l.T.Spans()[col].W
	l.follow(ctx.Window, func(x, _ float32) {
		if x != from {
			l.T.Resize(col, width+x-from)
		}
	}, func() { l.drag = -1 })
}

func (l *List) sort(id string, ctx gui.EventCtx) {
	ctx.Consume()
	l.T.ToggleSort(id)
	l.again(ctx.Window)
}
