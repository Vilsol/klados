package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// beside says whether an open object lies beside its list, and not in its
// place.
func (a *App) beside() bool { return !a.sh.Place().Full && a.room >= narrowContent }

// listShown says whether there are rows to give the keyboard to.
func (a *App) listShown() bool {
	if a.list == nil || a.sh.Place().Page != "" || (a.page != nil && !a.beside()) {
		return false
	}
	_, instead := a.sh.Page()
	return !instead
}

// listComes says whether the place has a list that is not there yet: it can be
// filtered already.
func (a *App) listComes() bool {
	return a.sh.List() != nil && a.sh.Place().Page == "" && (a.page == nil || a.beside()) && !a.listShown()
}

// earlyFilter is the filter box until then, if there is something in it or the
// user went there. It has the ID of the one of the list, which so takes over
// with the keyboard and the caret.
func (a *App) earlyFilter() []gui.View {
	if !a.listComes() {
		return nil
	}
	l := a.sh.List()
	if l.Filter() == "" && !a.w.IsFocus(listFilter) {
		return nil
	}
	return []gui.View{gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 420, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{a.input(listFilter, "Filter "+a.sh.Label(l.GVR), l.Filter(), l.SetFilter, a.toHome, func(key gui.KeyCode, w *gui.Window) bool {
			switch {
			case key != gui.KeyEscape:
				return false
			case l.Filter() == "":
				a.toHome(w)
			default:
				l.SetFilter("")
			}
			return true
		})},
	})}
}

func (a *App) toHome(w *gui.Window) { w.SetFocus(a.homeID()) }

// main is the list, or what there is to say in its place.
func (a *App) main(w *gui.Window, c *look.Colors) gui.View {
	if a.onForwards() {
		return a.forwardsPage(w, c)
	}
	if p, ok := a.instead(); ok {
		return a.pageView(p, c)
	}
	l := a.sh.List()
	if l == nil || a.list == nil {
		return message(pageID, "Opening the list", true, c, a.earlyFilter()...)
	}
	if l.Events != nil {
		return a.eventsView(w, c, l)
	}
	width := a.room
	if a.page != nil {
		width -= a.besideWidth() + gripWidth
	}
	head := []gui.View{look.Strong(a.sh.Label(l.GVR), c.Fg, 15), look.Small(apiOf(l.GVR), c.Muted)}
	head = append(append(head, a.columnsOf(c, l)...), look.Gap())
	if l.Table.PickedCount() > 0 {
		head = a.picksBar(c, l, width)
	} else if l.DetailsToLoad() {
		head = append(head, look.Button{ID: "list:details", Label: "Load details", Says: "Load the values that are missing in this list", On: true, Do: a.loadDetails}.View(c))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
		Content: append(append([]gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: look.Room(34), Padding: gui.NewPadding(8, 12, 0, 12), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder,
				VAlign: gui.VAlignMiddle, Clip: true, Content: head,
			}),
		}, a.bannersOver(w, c, l.GVR, width)...), a.list.View(w)),
	})
}

func (a *App) detailsToLoad() bool { return a.listShown() && a.sh.List().DetailsToLoad() }

// loadDetails gives the keyboard back to the rows: the button goes.
func (a *App) loadDetails(w *gui.Window) {
	a.sh.List().LoadDetails()
	a.list.Focus(w)
}

// listTools are the buttons above the rows.
func (a *App) listTools() []look.Button {
	tools := []look.Button{{ID: "list:filters", Icon: gui.IconBookmark, Says: "Saved filters", Do: a.openFilters}, a.exportButton()}
	if a.room < look.Room(narrowList) {
		return tools
	}
	create := look.Button{ID: "list:create", Icon: gui.IconPlus, Says: "Create an object of this kind", Disabled: !a.kindsKnown() || a.sh.Place().GVR == helm.VirtualGVR, Do: a.createHere}
	if a.sh.ReadOnly() == "" && !create.Disabled {
		create.Off = a.sh.RefusedIn("create", a.sh.Place().GVR)
	}
	return append(tools, create)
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

// instead is what stands in the place of what the user went to, as its cluster is
// not there. A page of a plugin that is open stays: it may hold what they typed.
func (a *App) instead() (shell.Page, bool) {
	p, ok := a.sh.Page()
	switch at := a.sh.Place(); {
	case a.onSettings(), a.onForwards(), at.Plugin == shell.ManagePlugins:
		return shell.Page{}, false
	case at.Plugin != (shell.PluginPage{}) && at.Plugin != shell.ClusterOverview:
		ok = ok && len(a.added.page.list) == 0
	}
	return p, ok
}

func (a *App) connectActive(*gui.Window) { a.sh.Store.Connect(a.sh.Snapshot().Active) }

// pageView is a message in the middle, with something to do about it.
func (a *App) pageView(p shell.Page, c *look.Colors) gui.View {
	content := []gui.View{look.Strong(p.Title, c.Fg, 16)}
	if p.Text != "" {
		content = append(content, para(p.Text, c.Muted))
	}
	if p.Connect != "" {
		content = append(content, look.Button{ID: pageButton, Label: p.Connect, On: true, Do: a.connectActive}.View(c))
	}
	if p.Cancel {
		content = append(content, look.Button{ID: "page:cancel", Label: "Cancel", Do: func(*gui.Window) { a.sh.Cancel() }}.View(c))
	}
	return message(pageID, p.Title+". "+p.Text, p.Busy, c, append(content, a.earlyFilter()...)...)
}

func para(s string, color gui.Color) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size, style.Align = color, look.Size(13), gui.TextAlignCenter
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
