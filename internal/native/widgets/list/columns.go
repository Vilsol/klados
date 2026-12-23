package list

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/list"
)

const (
	// slack is how far the pointer goes before a press of a title is a drag.
	slack = 5
	// near is how near the edge of the list a dragged column scrolls it, and
	// scrollSpeed how fast, in pixels a second.
	near        = 32
	scrollSpeed = 700
	// step is how much the keys change a width by.
	step = 10
)

// title is what the shape behind a column title is called, says and does.
type title struct {
	id, says string
	click    func(gui.EventCtx)
	key      func(gui.EventCtx)
}

// titles are the shapes behind the header; placeTitles puts them in place. One
// of them is a stop of the Tab key, and the arrows go from there.
func (l *List) titles() gui.View {
	cols := l.T.Columns()
	if sort := l.T.Sort(); sort != l.titledSort || !slices.Equal(cols, l.titledCols) {
		l.titled, l.titledCols, l.titledSort = l.titled[:0], append(l.titledCols[:0], cols...), sort
		for i, c := range cols {
			l.titled = append(l.titled, title{
				id: l.titleID(c.ID), says: l.say(i, c),
				click: func(ctx gui.EventCtx) { l.sort(c.ID, ctx) }, key: func(ctx gui.EventCtx) { l.onTitleKey(c.ID, ctx) },
			})
		}
	}
	stop := max(l.columnOf(l.lastCol), 0)
	out := make([]gui.View, 0, len(cols)+2)
	if l.ticks() {
		out = append(out, headCell("", l.pickAll()))
	}
	for i, c := range cols {
		cfg := gui.ContainerCfg{
			ID: l.titled[i].id, Sizing: gui.FixedFixed, Width: 1, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			Focusable: true, FocusSkip: i != stop,
			A11YRole:  gui.AccessRoleButton,
			A11YCfg:   gui.A11YCfg{A11YLabel: c.Title, A11YDescription: l.titled[i].says},
			OnClick:   l.titled[i].click,
			OnKeyDown: l.titled[i].key,
		}
		if c.Unsorted {
			cfg.A11YRole = gui.AccessRoleStaticText
		}
		out = append(out, headCell("", gui.Row(cfg)))
	}
	if l.sideWidth() > 0 {
		out = append(out, headCell(l.opt.Side.Title))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Clip: true, A11YRole: gui.AccessRoleGroup, Content: out,
	})
}

func headCell(name string, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: 1, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGridCell, A11YCfg: gui.A11YCfg{A11YLabel: name}, Content: content,
	})
}

func (l *List) titleID(column string) string { return l.titlePrefix + column }

func (l *List) say(i int, c core.Column) string {
	order := "not sorted"
	if s := l.T.Sort(); s.ColumnID == c.ID {
		order = "sorted upwards"
		if s.Descending {
			order = "sorted downwards"
		}
	}
	if c.Unsorted {
		order = "cannot be sorted"
	}
	if c.Pinned {
		order += ", pinned"
	}
	if c.Plugin != "" {
		order += ", from the plugin " + c.Plugin
	}
	return fmt.Sprintf("%s, column %d of %d", order, i+1, len(l.T.Columns()))
}

func (l *List) columnOf(id string) int {
	return slices.IndexFunc(l.T.Columns(), func(c core.Column) bool { return c.ID == id })
}

// noteFocus has the title that got the keyboard drawn so.
func (l *List) noteFocus(w *gui.Window) {
	id, _ := strings.CutPrefix(w.FocusID(), l.titlePrefix)
	if id == w.FocusID() {
		id = ""
	}
	if id == l.focusedCol {
		return
	}
	l.focusedCol = id
	l.version++
	if id != "" {
		l.lastCol = id
	}
}

func (l *List) focusTitle(i int, w *gui.Window) {
	w.SetFocus(l.titleID(l.T.Columns()[i].ID))
	l.T.RevealColumn(i)
}

func (l *List) onTitleKey(id string, ctx gui.EventCtx) {
	e, w, i := ctx.Event, ctx.Window, l.columnOf(id)
	if i < 0 {
		return
	}
	last := len(l.T.Columns()) - 1
	by := map[gui.KeyCode]int{gui.KeyLeft: -1, gui.KeyRight: 1}[e.KeyCode]
	mods := e.Modifiers & (gui.ModCtrl | gui.ModAlt | gui.ModShift | gui.ModSuper)
	switch {
	case by != 0 && mods == gui.ModCtrl:
		l.T.MoveColumn(id, i-l.T.Layout().Pinned()+by)
		l.T.RevealColumn(l.columnOf(id))
	case by != 0 && mods == gui.ModShift:
		l.T.Resize(i, l.T.Spans()[i].W+float32(by*step))
		l.T.RevealColumn(i)
	case e.KeyCode == gui.KeyMenu, e.KeyCode == gui.KeyF10 && mods == gui.ModShift:
		l.T.RevealColumn(i)
		w.QueueCommand(func(w *gui.Window) { l.openMenu(id, w) })
	case mods != 0:
		return
	case by != 0:
		l.focusTitle(min(max(i+by, 0), last), w)
	case e.KeyCode == gui.KeyHome:
		l.focusTitle(0, w)
	case e.KeyCode == gui.KeyEnd:
		l.focusTitle(last, w)
	case e.KeyCode == gui.KeyEnter, e.KeyCode == gui.KeyKPEnter, e.KeyCode == gui.KeySpace:
		l.T.ToggleSort(id)
	case e.KeyCode == gui.KeyDown, e.KeyCode == gui.KeyEscape:
		l.Focus(w)
	default:
		return
	}
	ctx.Consume()
	l.again(w)
}

// openMenu opens the menu of a column where a press of the right button on its
// title would.
func (l *List) openMenu(id string, w *gui.Window) {
	i := l.columnOf(id)
	if i < 0 {
		return
	}
	from, _ := l.titleSpan(i)
	l.pressRight(w, l.headX+from+padX, l.headY+look.Room(headerHeight)-4)
}

// menu is behind the header, where a press of the right button gets to: it
// opens the menu of the column there.
func (l *List) menu(w *gui.Window) gui.View {
	id := l.id("head")
	var items []gui.MenuItemCfg
	if i := l.columnOf(l.menuCol); i >= 0 && w.IsFocus(gui.ScopeID(id, "popup")) {
		c := l.T.Columns()[i]
		if !c.Unsorted {
			items = append(items, gui.MenuItemText("asc", "Sort ascending"), gui.MenuItemText("desc", "Sort descending"))
		}
		items = append(items, gui.MenuItemText("fit", "Fit to what it shows"))
		if !c.Pinned {
			items = append(items, gui.MenuSeparator(), gui.MenuItemText("pin", "Pin column"))
		} else if c.ID != core.NameID {
			items = append(items, gui.MenuSeparator(), gui.MenuItemText("unpin", "Unpin column"))
		}
		if c.CanHide() {
			items = append(items, gui.MenuItemText("hide", "Hide column"))
		}
	}
	return gui.ContextMenu(w, gui.ContextMenuCfg{
		ID: id, Sizing: gui.FillFill, Padding: gui.PaddingNone, FloatZIndex: 50, Items: items,
		OnAnyClick: func(ctx gui.EventCtx) {
			col, _ := l.columnUnder(ctx.Event.MouseX)
			if col < 0 {
				ctx.Consume()
				return
			}
			l.menuCol = l.T.Columns()[col].ID
		},
		Action: func(what string, ctx gui.EventCtx) {
			l.onMenu(what, l.menuCol, ctx.Window)
			ctx.Consume()
		},
	})
}

func (l *List) onMenu(what, id string, w *gui.Window) {
	i := l.columnOf(id)
	if i < 0 {
		return
	}
	switch what {
	case "asc", "desc":
		l.T.SortBy(id, what == "desc")
	case "fit":
		l.T.Resize(i, l.natural(i))
	case "pin", "unpin":
		l.T.PinColumn(id, what == "pin")
		l.T.RevealColumn(l.columnOf(id))
	case "hide":
		l.T.ShowColumn(id, false)
		if w.IsFocus(l.titleID(id)) {
			l.focusTitle(min(i, len(l.T.Columns())-1), w)
		}
	}
	l.again(w)
}

// moving is a column on its way to another place.
type moving struct {
	id string
	x  float32 // the pointer, from the left edge of the list
	at time.Time
}

// pressTitle waits for what a press of a title is: a click, which sorts, or a
// drag. Pinned columns stay where they are.
func (l *List) pressTitle(col int, ctx gui.EventCtx) {
	c, left := l.T.Columns()[col], ctx.Layout.Shape.X
	if !l.inPinned(ctx) {
		left -= l.T.PinnedWidth()
	}
	from, dragged := ctx.Event.MouseX+ctx.Layout.Shape.X, false
	l.follow(ctx.Window, func(x, _ float32) {
		dragged = dragged || x < from-slack || x > from+slack
		if dragged && !c.Pinned {
			l.moving = &moving{id: c.ID, x: x - left}
			ctx.Window.SetMouseCursorGrabbing()
		}
	}, func() {
		if !dragged {
			l.T.ToggleSort(c.ID)
		} else if l.moving != nil {
			to, _ := l.dropAt()
			l.T.MoveColumn(c.ID, to)
		}
		l.moving = nil
	})
}

// dropAt is the place of the moved column among those that scroll if it were
// dropped now, and where the line is drawn that says so, -1 if it would stay.
func (l *List) dropAt() (to int, line float32) {
	at := l.moving.x - l.T.PinnedWidth() + l.T.Left()
	own, others := 0, 0
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		switch {
		case s.Held:
		case c.Pinned:
			line = s.X + s.W
		case c.ID == l.moving.id:
			own = others
		default:
			others++
			if s.X+s.W/2 < at {
				to++
				line = s.X + s.W
			}
		}
	}
	if to == own {
		line = -1
	}
	return to, line
}

// carry scrolls the columns while one is held at the edge of the list.
func (l *List) carry(w *gui.Window) {
	m := l.moving
	if m == nil {
		return
	}
	now := time.Now()
	dx := scrollSpeed * float32(min(now.Sub(m.at).Seconds(), 0.05))
	if m.at.IsZero() {
		dx = 0
	}
	m.at = now
	if left := l.T.PinnedWidth(); m.x < left+near {
		dx = -dx
	} else if m.x < l.width-near {
		return
	}
	l.T.ScrollLeft(dx)
	w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
}

// titleSpan is what shows of a column title, from the left edge of the list.
func (l *List) titleSpan(i int) (from, to float32) {
	pinned, s := l.T.PinnedWidth(), l.T.Spans()[i]
	if s.Held {
		return min(s.X, pinned), min(s.X+s.W, pinned)
	}
	x := s.X + pinned - l.T.Left()
	from = min(max(x, pinned), l.width)
	return from, max(min(x+s.W, l.width), from)
}

func (l *List) columnsButton(c *look.Colors) gui.View {
	return look.Button{ID: l.id("columns"), Label: "Columns", Says: "Choose columns", Do: l.opt.OnColumns}.View(c)
}
