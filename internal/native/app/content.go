package app

import (
	"fmt"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// beside says whether an open object lies beside its list, and not in its
// place.
func (a *App) beside() bool { return !a.sh.Place().Full && a.room >= narrowContent }

// listShown says whether there are rows to give the keyboard to.
func (a *App) listShown() bool {
	if a.list == nil || (a.page != nil && !a.beside()) {
		return false
	}
	_, instead := a.sh.Page()
	return !instead
}

// showOverview makes the overview that of the cluster on screen, while it is the
// place.
func (a *App) showOverview() {
	o := a.sh.Cluster()
	if a.overview != nil && a.overview.page.o != o {
		a.overview.close()
		a.overview = nil
	}
	if o != nil && a.overview == nil {
		a.pages++
		a.overview = a.openSlot(&page{o: o, n: a.pages}, detail.Tab{ID: "cluster", Label: "Overview", Plugin: ui.App}, pageSlot, fmt.Sprintf("overview:%d", a.pages))
	}
}

// main is the list, or what there is to say in its place.
func (a *App) main(w *gui.Window, c *look.Colors) gui.View {
	if p, ok := a.sh.Page(); ok {
		return a.pageView(p, c)
	}
	if a.overview != nil {
		a.overview.width = a.room
		return a.overview.View(w)
	}
	l := a.sh.List()
	if l == nil || a.list == nil {
		return message(pageID, "Opening the list", true, c)
	}
	if l.Events != nil {
		return a.eventsView(w, c, l)
	}
	head := []gui.View{look.Strong(a.sh.Label(l.GVR), c.Fg, 15), look.Small(apiOf(l.GVR), c.Muted), look.Gap()}
	if l.Table.PickedCount() > 0 {
		width := a.room
		if a.page != nil {
			width -= a.besideWidth() + gripWidth
		}
		head = a.picksBar(c, l, width)
	} else if l.DetailsToLoad() {
		head = append(head, look.Button{ID: "list:details", Label: "Load details", Says: "Load the values that are missing in this list", On: true, Do: a.loadDetails}.View(c))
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

func (a *App) detailsToLoad() bool { return a.listShown() && a.sh.List().DetailsToLoad() }

// loadDetails gives the keyboard back to the rows: the button goes.
func (a *App) loadDetails(w *gui.Window) {
	a.sh.List().LoadDetails()
	a.list.Focus(w)
}

// listTools are the buttons above the rows.
func (a *App) listTools() []look.Button {
	tools := []look.Button{{ID: "list:filters", Icon: gui.IconBookmark, Says: "Saved filters", Do: a.openFilters}, a.exportButton()}
	if a.room < narrowList {
		return tools
	}
	return append(tools, look.Button{ID: "list:create", Icon: gui.IconPlus, Says: "Create an object of this kind", Disabled: !a.kindsKnown(), Do: a.createHere})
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

// pageView is a message in the middle, with something to do about it.
func (a *App) pageView(p shell.Page, c *look.Colors) gui.View {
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
