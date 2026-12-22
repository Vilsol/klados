package look

import "github.com/go-gui-org/go-gui/gui"

// Menu is a button that opens a menu below it.
type Menu struct {
	// Where the button is.
	x, y float32
}

// View is the button, without its Do. do gets the ID of the item that was chosen.
func (m *Menu) View(w *gui.Window, c *Colors, b Button, items []gui.MenuItemCfg, do func(*gui.Window, string)) gui.View {
	b.Do = func(w *gui.Window) { w.QueueCommand(m.open) }
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{gui.ContextMenu(w, gui.ContextMenuCfg{
			ID: b.ID + ":menu", Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, FloatZIndex: 50, Items: items,
			Content: []gui.View{b.View(c)},
			Action: func(id string, ctx gui.EventCtx) {
				do(ctx.Window, id)
				ctx.Consume()
			},
		})},
		AmendLayout: func(ctx gui.EventCtx) {
			s := ctx.Layout.Shape
			m.x, m.y = s.X+4, s.Y+s.Height-4
		},
	})
}

// open is a press of the right button where the menu listens.
func (m *Menu) open(w *gui.Window) {
	press := gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseRight, MouseX: m.x, MouseY: m.y}
	release := press
	release.Type = gui.EventMouseUp
	w.EventFn(&press)
	w.EventFn(&release)
}
