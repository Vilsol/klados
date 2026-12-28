package tmpl

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// choice is a line of a menu. One that is off can be reached all the same, to
// read why.
type choice struct {
	name, label, icon string // name is unique in the menu
	off, hint         string // hint is said of one that is on
	danger, busy      bool
	// checks: it is a switch, which is on or not, and leaves the menu open.
	checks, on bool
	do         func(*gui.Window)
}

const menuWidth = 320

// menu is a button that opens a menu under it. The toolkit's own menus have no
// line that is off and can be reached, and take the name of a line for its ID,
// which two of a model's may share.
func (at Place) menu(open Press, items []choice, content ...gui.View) gui.View {
	p, c, id := at.Panel, at.Colors, open.ID
	line := func(i int) string { return id + ":item-" + items[i].name }
	to := func(w *gui.Window, id string) {
		w.SetFocus(id)
		w.InvalidateLayout()
	}
	open.Do = func(w *gui.Window) {
		if p.menu == id {
			p.menu = ""
		} else {
			p.menu = id
			to(w, line(0))
		}
		w.InvalidateLayout()
	}
	if p.menu == id {
		open.State |= gui.AccessStateExpanded
	}
	button := open.View(at, content...)
	if p.menu != id {
		return button
	}
	leave := func(w *gui.Window) {
		p.menu = ""
		to(w, id)
	}
	window, height := at.Window.WindowSize()
	most := min(look.Px(menuWidth), float32(window)-look.SpaceXL.Px())
	ink := Ink{Size: medium()}
	mark := float32(0) // the room before the labels
	for _, it := range items {
		if it.icon != "" || it.checks || it.busy {
			mark = look.IconMedium.Px() + look.SpaceM.Px()
		}
	}
	width, around := look.Px(144), 2*look.MenuItemPadX.Px()+2
	for _, it := range items {
		width = max(width, min(at.width(panelview.Head(panelview.Clean(it.label), maxTitle), at.style(ink))+mark+around, most))
		if it.off != "" {
			width = max(width, min(at.width(panelview.Head(it.off, maxTitle), at.style(Ink{}))+mark+around, most))
		}
	}
	in := at.In(width - mark - around)
	lines := make([]gui.View, len(items))
	for i, it := range items {
		ink, state := Ink{Size: medium()}, gui.AccessStateNone
		switch {
		case it.off != "", it.busy:
			ink.Color = c.Muted
		case it.danger:
			ink.Color = c.Tones[list.Bad].Text
		}
		var row []gui.View
		if mark > 0 {
			var sign []gui.View
			switch {
			case it.busy:
				state |= gui.AccessStateBusy
				sign = append(sign, at.spinner(look.IconMedium, c.Muted))
			case it.checks && it.on:
				state |= gui.AccessStateChecked
				sign = append(sign, at.Icon("check", "", look.IconMedium, c.Fg))
			case it.icon != "":
				sign = append(sign, at.Icon(it.icon, "", look.IconMedium, inkOr(ink.Color, c.Fg)))
			}
			row = append(row, at.sized(mark-look.SpaceM.Px(), sign...))
		}
		texts := []gui.View{in.Silent(it.label, ink, true)}
		if it.off != "" {
			texts = append(texts, in.Silent(it.off, Ink{Color: c.Muted}, true))
		}
		lines[i] = Press{
			ID: line(i), Role: gui.AccessRoleMenuItem, Says: panelview.Clean(panelview.Head(it.label, maxTitle)), State: state, Off: it.off != "" || it.busy, Skip: i > 0,
			Tells: or(it.off, it.hint), Width: width - 2, Sizing: gui.FixedFit, Padding: look.Pad(look.MenuItemPadY, look.MenuItemPadX), Hot: c.Hover, Left: true, Top: true, Gap: look.SpaceM.Px(), Line: true,
			Do: func(w *gui.Window) {
				if !it.checks {
					leave(w)
				}
				it.do(w)
				w.InvalidateLayout()
			},
			Keys: func(ctx gui.EventCtx) {
				n, w := len(items), ctx.Window
				switch ctx.Event.KeyCode {
				case gui.KeyDown:
					to(w, line((i+1)%n))
				case gui.KeyUp:
					to(w, line((i+n-1)%n))
				case gui.KeyHome:
					to(w, line(0))
				case gui.KeyEnd:
					to(w, line(n-1))
				case gui.KeyEscape, gui.KeyTab:
					leave(w)
				default:
					return
				}
				ctx.Consume()
			},
		}.View(at, append(row, in.sized(in.Width, texts...))...)
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: []gui.View{button, gui.Column(gui.ContainerCfg{
		ID: id + ":menu", Float: true, FloatZIndex: 20, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomRight, FloatTieOff: gui.FloatTopRight, FloatOffsetY: look.SpaceXS.Px(),
		Sizing: gui.FixedFit, Width: width, MaxHeight: float32(height) * 0.6, Scrollable: true, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.MenuBorder.Border(), Radius: look.MenuRadius.Radius(),
		Shadow:  &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 90), OffsetY: 8, BlurRadius: 24},
		Padding: gui.PadVH(look.MenuPad.Px(), 0), Spacing: gui.NoSpacing, A11YRole: gui.AccessRoleMenu, A11YCfg: gui.A11YCfg{A11YLabel: open.Says}, Content: lines,
	})}}))
}

func inkOr(a, b gui.Color) gui.Color {
	if a.IsSet() {
		return a
	}
	return b
}

// settleMenu closes the menu once the keyboard is elsewhere, as after a click
// beside it.
func (p *Panel) settleMenu(w *gui.Window) {
	if p.menu != "" && !strings.HasPrefix(w.FocusID(), p.menu+":item-") {
		p.menu = ""
	}
}
