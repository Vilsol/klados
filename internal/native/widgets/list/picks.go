package list

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	core "github.com/Vilsol/klados/internal/ui/list"
)

const (
	// menuWidth is the most that the menu of a row takes, for the reason why
	// something is not possible.
	menuWidth = 420
)

type mark uint8

const (
	unmarked mark = iota
	partly
	marked
)

// ticks says whether there are boxes to pick rows with.
func (l *List) ticks() bool { return l.T.Picking() == core.PickMany }

// drawTick draws a box to tick in the gutter of a line that is h high.
func (l *List) drawTick(dc *gui.DrawContext, y, h float32, m mark) {
	tick, radius, border := l.px.tick, l.px.tickRadius, l.px.tickLine
	x := (l.px.gutter - tick) / 2
	y += (h - tick) / 2
	if m == unmarked {
		dc.RoundedRect(x+border/2, y+border/2, tick-border, tick-border, radius, l.c.Thumb, border)
		return
	}
	dc.FilledRoundedRect(x, y, tick, tick, radius, l.c.Accent)
	if m == partly {
		dc.FilledRect(x+3, y+tick/2-1, tick-6, 2, l.c.Bg)
		return
	}
	at := tick / 14 // the mark is made for a box of 14
	dc.Polyline([]float32{x + 3*at, y + 7.5*at, x + 6*at, y + 10.5*at, x + 11*at, y + 4*at}, l.c.Bg, 2*at)
}

func (l *List) pickedMark() mark {
	switch n := l.T.PickedCount(); {
	case n == 0:
		return unmarked
	case n == l.T.Total():
		return marked
	}
	return partly
}

// pickAll is the shape behind the box in the header.
func (l *List) pickAll() gui.View {
	says, state := "Select all "+core.Count(l.T.Total())+" that match", gui.AccessStateNone
	if l.T.Total() == 0 {
		says = "Select all rows"
	}
	if l.T.PickedCount() > 0 {
		says, state = "Clear the selection", gui.AccessStateChecked
	}
	return gui.Row(gui.ContainerCfg{
		ID: l.id("all"), Sizing: gui.FixedFixed, Width: 1, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleCheckbox, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			l.T.PickAll()
			l.again(ctx.Window)
		},
	})
}

// rowMenu is behind the rows, where a press of the right button gets to: it
// opens the menu of the row there, which stays that of its object.
func (l *List) rowMenu(w *gui.Window) gui.View {
	id := l.id("menu")
	var items []gui.MenuItemCfg
	if l.opt.Menu != nil && w.IsFocus(gui.ScopeID(id, "popup")) {
		items = l.opt.Menu(l.menuRow)
	}
	return look.ContextMenu(w, gui.ContextMenuCfg{
		ID: id, Sizing: gui.FillFill, Padding: gui.PaddingNone, FloatZIndex: 50, WidthSubmenuMax: gui.SomeF(look.Px(menuWidth)), Items: items,
		OnAnyClick: func(ctx gui.EventCtx) {
			key, ok := l.T.Select(l.T.RowAt(ctx.Event.MouseY))
			if !ok || l.opt.Menu == nil {
				ctx.Consume()
				return
			}
			l.Focus(ctx.Window) // where the menu gives the keyboard back to
			l.menuRow = key
			l.menus++
			l.again(ctx.Window)
		},
		Action: func(what string, ctx gui.EventCtx) {
			l.opt.OnMenu(ctx.Window, what, l.menuRow)
			ctx.Consume()
			l.again(ctx.Window)
		},
	})
}

// Menus is how many menus of rows were opened so far, the open one with them.
func (l *List) Menus() int { return l.menus }

// OpenMenu opens the menu of the selected row, or of the first one on screen.
func (l *List) OpenMenu(w *gui.Window) {
	l.T.Reveal()
	at, _ := l.T.Selected()
	y := float32(-1)
	l.T.Rows(func(_ int, top float32, r *core.Row) {
		if r != nil && (y < 0 || r.Key.UID == at.UID) {
			y = max(top, 0)
		}
	})
	if y >= 0 {
		l.pressRight(w, l.headX+l.px.gutter+l.px.pad, l.bodyY+y+l.T.RowHeight()/2)
	}
}

// OpenMenuOf opens the menu of an object on screen.
func (l *List) OpenMenuOf(w *gui.Window, of realtime.ObjectKey) {
	l.T.Rows(func(i int, _ float32, r *core.Row) {
		if r != nil && r.Key.UID == of.UID {
			l.T.Select(i)
		}
	})
	l.again(w)
	w.QueueCommand(l.OpenMenu)
}

// OpenPicksMenu opens the menu of what is picked, at one of its rows.
func (l *List) OpenPicksMenu(w *gui.Window) {
	l.T.SelectPicked()
	l.again(w)
	w.QueueCommand(l.OpenMenu)
}

// pressRight is a press of the right button there, which opens a menu.
func (l *List) pressRight(w *gui.Window, x, y float32) {
	press := gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseRight, MouseX: x, MouseY: y}
	release := press
	release.Type = gui.EventMouseUp
	w.EventFn(&press)
	w.EventFn(&release)
}

// onPick has the keys that pick rows.
func (l *List) onPick(e *gui.Event, w *gui.Window) bool {
	mods := e.Modifiers & (gui.ModCtrl | gui.ModAlt | gui.ModShift | gui.ModSuper)
	move, moves := moves[e.KeyCode]
	switch {
	case e.KeyCode == gui.KeyA && mods == gui.ModCtrl && l.ticks():
		l.T.PickAll()
	case e.KeyCode == gui.KeySpace && mods == 0 && l.T.Picking() != core.PickNone:
		if _, ok := l.T.SelectedInList(); !ok {
			l.T.Move(core.Down)
		}
		l.T.PickSelected()
	case moves && mods == gui.ModShift && l.ticks():
		l.T.MovePicking(move)
	case e.KeyCode == gui.KeyMenu, e.KeyCode == gui.KeyF10 && mods == gui.ModShift:
		w.QueueCommand(l.OpenMenu)
	default:
		return false
	}
	return true
}
