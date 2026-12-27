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
	// sideways is how far the arrows scroll.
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
	if l.onPick(e, ctx.Window) {
		ctx.Consume()
		l.again(ctx.Window)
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
		case gui.KeyRight:
			l.T.ScrollLeft(sideways)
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
	l.noTip(ctx.Window)
	l.Focus(ctx.Window)
	ctx.Consume()
	row, e := l.T.RowAt(ctx.Event.MouseY), ctx.Event
	switch {
	case e.Modifiers.Has(gui.ModShift) && l.ticks():
		l.T.PickTo(row)
	case e.Modifiers.Has(gui.ModCtrl) && l.T.Picking() != core.PickNone, l.ticks() && ctx.Layout.Shape.ID == l.id("body-pinned") && e.MouseX < Gutter:
		l.T.Pick(row)
	case l.onCell(row, ctx):
	default:
		l.press(row, ctx.Window)
	}
	l.again(ctx.Window)
}

// onCell offers a click to the cell under it.
func (l *List) onCell(row int, ctx gui.EventCtx) bool {
	if l.opt.OnCell == nil {
		return false
	}
	x := ctx.Event.MouseX
	if ctx.Layout.Shape.ID != l.id("body-pinned") {
		x += l.T.PinnedWidth()
	}
	col, _ := l.columnUnder(x)
	key, ok := l.T.Select(row)
	return ok && col >= 0 && l.opt.OnCell(ctx.Window, key, l.T.Columns()[col].ID)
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

// Aimed says whether the pointer is on the rows, and moved a moment ago: what
// moves the rows now has a click meet another one.
func (l *List) Aimed(w *gui.Window, now time.Time) bool {
	return (w.IsHovered(l.id("body-pinned")) || w.IsHovered(l.id("body-main"))) && now.Sub(l.movedAt) < AimTime
}

// AimTime is how long a pointer that rests may still be about to click.
const AimTime = 3 * time.Second

func (l *List) onMove(ctx gui.EventCtx) {
	l.movedAt = time.Now()
	l.pointAt(ctx)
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
			l.noTip(w)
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
	l.noTip(ctx.Window)
	before, line := l.T.Version(), gui.CurrentTheme().ScrollMultiplier
	if dx != 0 {
		l.T.ScrollLeft(-dx * line)
	}
	moved := l.T.Version() != before
	if dy != 0 && l.T.ScrollBy(-float64(dy*line), !e.ScrollPrecise) {
		moved = true
	}
	if !moved {
		return // at its end: what is around it scrolls
	}
	ctx.Consume()
	l.again(ctx.Window)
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

// across is how much of the columns that scroll sideways is in view, and how
// wide they are.
func (l *List) across() (size, content float64) {
	for _, s := range l.T.Spans() {
		if !s.Held {
			content = max(content, float64(s.X+s.W))
		}
	}
	return float64(l.width - l.T.PinnedWidth()), content
}

// inPinned says whether ctx is of the header canvas of the pinned columns.
func (l *List) inPinned(ctx gui.EventCtx) bool { return ctx.Layout.Shape.ID == l.id("head-pinned") }

// columnAt is columnUnder the pointer in a header canvas.
func (l *List) columnAt(ctx gui.EventCtx) (col int, atEdge bool) {
	x := ctx.Event.MouseX
	if !l.inPinned(ctx) {
		x += l.T.PinnedWidth()
	}
	return l.columnUnder(x)
}

// columnUnder is the column at x from the left edge of the list, -1 for none,
// and whether its right edge is meant.
func (l *List) columnUnder(x float32) (col int, atEdge bool) {
	pinned := x < l.T.PinnedWidth()
	if !pinned {
		x += l.T.Left() - l.T.PinnedWidth()
	}
	col = -1
	for i, s := range l.T.Spans() {
		if s.Held != pinned || x < s.X {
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
	} else if col >= 0 && !l.T.Columns()[col].Unsorted {
		ctx.Window.SetMouseCursorPointingHand()
	}
	if col != l.headOver || atEdge != l.edgeOver {
		l.pointAtTitle(col, ctx.Window)
		l.headOver, l.edgeOver = col, atEdge
		l.version++
		ctx.Window.InvalidateLayout()
	}
}

func (l *List) onHeadLeave(ctx gui.EventCtx) {
	l.pointAtTitle(-1, ctx.Window)
	l.headOver, l.edgeOver = -1, false
	l.version++
	ctx.Window.InvalidateLayout()
}

func (l *List) onHeadPress(ctx gui.EventCtx) {
	ctx.Consume()
	if l.ticks() && l.inPinned(ctx) && ctx.Event.MouseX < Gutter {
		l.T.PickAll()
		l.again(ctx.Window)
		return
	}
	col, atEdge := l.columnAt(ctx)
	if col < 0 {
		return
	}
	if !atEdge {
		l.pressTitle(col, ctx)
		return
	}
	now := time.Now()
	if l.pressCol == col && now.Sub(l.pressed) < doubleClick {
		l.pressCol = -1
		l.T.Resize(l.T.Columns()[col].ID, l.natural(col))
		l.version++
		l.again(ctx.Window)
		return
	}
	l.pressCol, l.pressed = col, now
	l.drag = col
	id, from, width := l.T.Columns()[col].ID, ctx.Event.MouseX+ctx.Layout.Shape.X, l.T.Spans()[col].W
	l.T.Hold(true)
	l.follow(ctx.Window, func(x, _ float32) {
		if x != from {
			l.T.Resize(id, width+x-from)
		}
	}, func() {
		l.drag = -1
		l.T.Hold(false)
	})
}

func (l *List) sort(id string, ctx gui.EventCtx) {
	ctx.Consume()
	l.T.ToggleSort(id)
	l.again(ctx.Window)
}
