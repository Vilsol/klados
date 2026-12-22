package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// beside says whether an open object lies beside its list, and not in its
// place.
func (a *App) beside() bool { return !a.sh.Place().Full && a.room >= narrowContent }

// listShown says whether there are rows to give the keyboard to.
func (a *App) listShown() bool {
	if a.list == nil || (a.yaml != nil && !a.beside()) {
		return false
	}
	_, instead := a.sh.Page()
	return !instead
}

// main is the list, or what there is to say in its place.
func (a *App) main(w *gui.Window, c *look.Colors) gui.View {
	if p, ok := a.sh.Page(); ok {
		return a.page(p, c)
	}
	l := a.sh.List()
	if l == nil || a.list == nil {
		return message(pageID, "Opening the list", true, c)
	}
	head := []gui.View{look.Strong(a.sh.Label(l.GVR), c.Fg, 15), look.Small(apiOf(l.GVR), c.Muted), look.Gap()}
	if l.Table.PickedCount() > 0 {
		width := a.room
		if a.yaml != nil {
			width -= a.besideWidth() + gripWidth
		}
		head = a.picksBar(c, l, width)
	} else if l.DetailsToLoad() {
		head = append(head, look.Button{ID: "list:details", Label: "Load details", Says: "Load the values that are missing in this list", On: true, Do: func(*gui.Window) { l.LoadDetails() }}.View(c))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: 34, Padding: gui.NewPadding(8, 12, 0, 12), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder,
				VAlign: gui.VAlignMiddle, Clip: true, Content: head,
			}),
			a.list.View(w),
		},
	})
}

// apiOf is the apiVersion of a GVR.
func apiOf(gvr string) string {
	parts := strings.Split(gvr, ".")
	if len(parts) < 3 {
		return gvr
	}
	version, group := parts[len(parts)-2], strings.Join(parts[:len(parts)-2], ".")
	if group == "core" {
		return version
	}
	return group + "/" + version
}

// page is a message in the middle, with something to do about it.
func (a *App) page(p shell.Page, c *look.Colors) gui.View {
	content := []gui.View{look.Strong(p.Title, c.Fg, 16)}
	if p.Text != "" {
		content = append(content, para(p.Text, c.Muted))
	}
	if p.Connect != "" {
		content = append(content, look.Button{ID: pageButton, Label: p.Connect, On: true, Do: func(*gui.Window) { a.sh.Store.Connect(a.sh.Snapshot().Active) }}.View(c))
	}
	return message(pageID, p.Title+". "+p.Text, p.Busy, c, content...)
}

func para(s string, color gui.Color) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size, style.Align = color, 13, gui.TextAlignCenter
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 560, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: s, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}

func message(id, says string, busy bool, c *look.Colors, content ...gui.View) gui.View {
	state := gui.AccessStateLive
	if busy {
		state = gui.AccessStateBusy
	}
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.NewPadding(90, 24, 24, 24), Spacing: gui.SpacingPx(12), SizeBorder: gui.NoBorder,
		Focusable: true, FocusSkip: true, Radius: gui.RadiusPx(0), HAlign: gui.HAlignCenter, Clip: true, A11YRole: gui.AccessRoleGroup, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
	})
}

// object is the open one: its name, where it belongs, and its YAML or logs.
func (a *App) object(w *gui.Window, c *look.Colors, width float32) gui.View {
	o := a.sh.Object()
	full, says := "Full page", "Give the object the whole page"
	if a.sh.Place().Full {
		full, says = "Beside the list", "Put the object beside the list"
	}
	name := look.Cut(w, o.ID.Name, 14, true, max(width-250, 80))
	head := []gui.View{
		look.Strong(name, c.Fg, 14),
		look.Button{ID: "object:copy", Label: "Copy name", Bare: true, Do: func(w *gui.Window) { w.SetClipboard(o.ID.Name) }}.View(c),
		look.Gap(),
	}
	if a.room >= narrowContent {
		head = append(head, look.Button{ID: "object:full", Label: full, Says: says, Do: func(*gui.Window) { a.sh.SetFull(!a.sh.Place().Full) }}.View(c))
	}
	head = append(head, look.Button{ID: "object:close", Icon: gui.IconClose, Says: "Close the object", Bare: true, Do: func(*gui.Window) { a.sh.CloseObject() }}.View(c))

	where := []gui.View{look.Small(o.Kind, c.Muted)}
	link := func(id, label, says string, to shell.ObjectID) {
		if to == (shell.ObjectID{}) {
			where = append(where, look.Small(label, c.Muted))
			return
		}
		where = append(where, a.link("object:"+id, label, says, c, func() { a.sh.OpenObject(to) }))
	}
	if ns := o.ID.Namespace; ns != "" {
		where = append(where, look.Small("in", c.Muted))
		link("namespace", look.Cut(w, ns, 12, false, width/3), "Namespace "+ns, shell.ObjectID{GVR: "core.v1.namespaces", Name: ns})
	}
	for _, own := range a.sh.Owners() {
		where = append(where, look.Small("of", c.Muted))
		link("owner-"+own.Kind+"-"+own.Name, look.Cut(w, own.Kind+" "+own.Name, 12, false, width/2), "Owner "+own.Kind+" "+own.Name, own.ID)
	}
	line := func(height float32, content []gui.View) gui.View {
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFixed, Height: height, Padding: gui.NewPadding(0, 8, 0, 12), Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder,
			VAlign: gui.VAlignMiddle, Clip: true, Content: content,
		})
	}
	return gui.Column(gui.ContainerCfg{
		ID: objectPane, Focusable: true, FocusSkip: true, Sizing: gui.FixedFill, Width: width, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Radius: gui.RadiusPx(0), Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: o.Kind + " " + o.ID.Name},
		Content: append(append([]gui.View{line(34, head), line(24, where)}, a.tabs(c)...), look.Rule(c), a.tabView(w, width)),
	})
}

// link goes to another object.
func (a *App) link(id, label, says string, c *look.Colors, do func()) gui.View {
	clear := c.Bg.WithOpacity(0)
	return gui.Button(gui.ButtonCfg{
		ID: id, Padding: gui.NewPadding(1, 4, 1, 4), SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(3),
		Colors:   gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
		A11YRole: gui.AccessRoleLink, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Small(label, c.Link)},
		OnClick: func(ctx gui.EventCtx) {
			do()
			ctx.Consume()
		},
	})
}
