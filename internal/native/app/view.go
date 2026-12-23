package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	headerHeight = 46
	statusHeight = 26
	gripWidth    = 5

	// Below this width the sidebar goes over the content, when asked for.
	narrowWindow = 800
	// Below this one there is no room for an object beside its list.
	narrowContent = 720
	minSide       = 180
	maxSide       = 480
	minObject     = 340
	minList       = 260
)

func (a *App) view(w *gui.Window) gui.View {
	c := look.Current()
	a.sh.CatchUp()
	if !a.sh.Ready() {
		return box(gui.FillFill, c.Bg)
	}
	width, _ := w.WindowSize()
	a.added.frames++
	defer a.settleSlots(w)
	if a.room = float32(width); a.sideShown(w) {
		a.sideWidth = min(max(a.sideWidth, minSide), maxSide)
		a.room -= a.sideWidth + gripWidth
	}
	a.term.shells.Hide()
	a.sh.ShowEvents(a.page == nil || a.beside())
	a.keepFocus(w)
	a.settleQuestion(w)
	a.settleDialog(w)
	content := []gui.View{a.header(w, c), look.Rule(c)}
	// A page in place of the list says it, and has the button.
	_, instead := a.sh.Page()
	if b := a.sh.Banner(); b.Text != "" && (!instead || a.page != nil) {
		content = append(content, a.banner(b, c))
	}
	if a.dialog != nil && a.dialog.aside {
		content = append(content, a.dialog.behind(w))
	}
	if a.modal() {
		content = append(content, a.scrim(w, c))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		Content: append(append(content, a.body(w, c), look.Rule(c), a.status(w, c)), append(append(a.operations(w, c), a.overlays(w, c)...), a.toasts.Views(w)...)...),
	})
}

// box is an empty area, or one around its content.
func box(sizing gui.Sizing, color gui.Color, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: sizing, Color: color, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Content: content,
	})
}

func (a *App) header(w *gui.Window, c *look.Colors) gui.View {
	icon := func(id, sign, says string, enabled bool, do func()) gui.View {
		return look.Button{ID: "header:" + id, Icon: sign, Says: says, Bare: true, Disabled: !enabled, Do: func(*gui.Window) { do() }}.View(c)
	}
	width, _ := w.WindowSize()
	// What the rest of the bar leaves to the name of the cluster and the
	// namespaces: the mark is on every screen.
	names := float32(width) - 380
	if width >= narrowWindow {
		names -= 130
	}
	snap := a.sh.Snapshot()
	content := []gui.View{
		icon("back", gui.IconArrowLeft, "Go back", a.sh.CanGoBack(), a.sh.Back),
		icon("forward", gui.IconArrowRight, "Go forward", a.sh.CanGoForward(), a.sh.Forward),
		a.clusterButton(w, c, min(names*0.6, 320)),
	}
	if snap.Active != "" {
		content = append(content, look.Button{
			ID: "header:namespaces", Label: look.Cut(w, a.sh.Selection(), 12, false, min(names*0.4, 200)) + "  ▾", Says: "Namespaces: " + a.sh.Selection(), Do: a.openNamespaces,
		}.View(c))
	}
	content = append(content, look.Gap())
	content = append(content, a.widgets(w, c, &a.added.header, plugins.HeaderWidget, names-min(look.Width(w, a.clusterName())+50, names*0.6, 320)-min(look.Width(w, a.sh.Selection())+50, names*0.4, 200))...)
	if width >= narrowWindow {
		content = append(content, look.Button{ID: "header:find", Icon: gui.IconSearch, Label: "Find…   Ctrl+K", Says: "Find a kind, a cluster or a command", Do: a.togglePalette}.View(c))
	}
	tone := list.Warn
	if a.sh.AllowsWrites() {
		tone = list.Bad
	}
	content = append(content, look.Badge(Mark(a.sh.AllowsWrites()), c.Tones[tone]))
	return gui.Row(gui.ContainerCfg{
		ID: "header:bar", Sizing: gui.FillFixed, Height: headerHeight, Color: c.Surface, Padding: gui.NewPadding(0, 12, 0, 8), Spacing: gui.SpacingPx(8),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleToolbar,
		A11YCfg: gui.A11YCfg{A11YLabel: "Header"}, Content: content,
	})
}

func (a *App) clusterName() string {
	snap := a.sh.Snapshot()
	kc, _ := snap.Context(snap.Active)
	return kc.DisplayName
}

// clusterButton says which cluster is on screen, and switches.
func (a *App) clusterButton(w *gui.Window, c *look.Colors, room float32) gui.View {
	label, says, dot := "Clusters", "Switch cluster", c.Muted
	snap := a.sh.Snapshot()
	if kc, ok := snap.Context(snap.Active); ok {
		conn := shell.ConnectionOf(kc)
		label, dot = kc.DisplayName, dotOf(c, conn.Tone)
		says = "Cluster " + label + ", " + conn.Label + ". Switch cluster"
	}
	return gui.Button(gui.ButtonCfg{
		ID: "header:cluster", Padding: gui.NewPadding(4, 10, 4, 10), SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
		Colors:  gui.ColorSet{Base: c.Bg, Hover: c.Hover, Click: c.Hover, Focus: c.Bg, Border: c.Border, BorderFocus: c.Accent},
		A11YCfg: gui.A11YCfg{A11YLabel: says},
		Content: []gui.View{
			look.Dot(dot, 8),
			look.Strong(look.CutMiddle(w, label, 13, true, room), c.Fg, 13),
			look.Small("▾", c.Muted),
		},
		OnClick: func(ctx gui.EventCtx) {
			a.openSwitcher(ctx.Window)
			ctx.Consume()
		},
	})
}

// dotOf is the colour of a sign without words.
func dotOf(c *look.Colors, t list.Tone) gui.Color {
	switch t {
	case list.OK:
		return c.Healthy
	case list.Info:
		return c.Accent
	case list.Warn:
		return c.Creating
	case list.Bad:
		return c.Failed
	}
	return c.Thumb
}

func (a *App) banner(b shell.Banner, c *look.Colors) gui.View {
	t := c.Tones[b.Tone]
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = t.Text, 12
	content := []gui.View{gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: b.Text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})}
	if b.Retry {
		content = append(content, look.Button{ID: "banner:retry", Label: "Retry now", Do: func(*gui.Window) { a.sh.Store.Connect(a.sh.Snapshot().Active) }}.View(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "banner:problem", Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), Padding: gui.NewPadding(5, 12, 5, 12), Spacing: gui.SpacingPx(12),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: b.Text}, Content: content,
	})
}

func (a *App) status(w *gui.Window, c *look.Colors) gui.View {
	snap := a.sh.Snapshot()
	var content []gui.View
	if kc, ok := snap.Context(snap.Active); ok {
		conn := shell.ConnectionOf(kc)
		content = append(content, look.Dot(dotOf(c, conn.Tone), 7), look.Small(conn.Label, c.Muted))
		if kc.ServerVersion != "" {
			content = append(content, look.Small("·  Kubernetes "+kc.ServerVersion, c.Muted))
		}
		if kc.Provider != "" {
			content = append(content, look.Small("·  "+kc.Provider, c.Muted))
		}
		if !snap.KindsKnown && conn.Up && !conn.Retry {
			content = append(content, look.Small("·  finding out what the cluster serves…", c.Muted))
		}
	} else {
		content = append(content, look.Small(counted(len(snap.Contexts), "cluster"), c.Muted))
	}
	content = append(content, a.openShellsLink(w, c)...)
	total, _ := w.WindowSize()
	content = append(content, a.widgets(w, c, &a.added.status, plugins.StatusBar, float32(total)-700)...)
	if said := a.sh.Said(); said != "" {
		width, _ := w.WindowSize()
		content = append(content, gui.Row(gui.ContainerCfg{
			ID: "status:said", Sizing: gui.FitFit, Padding: gui.NewPadding(0, 0, 0, 10), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
			A11YCfg: gui.A11YCfg{A11YLabel: said}, Content: []gui.View{look.Strong(look.CutMiddle(w, said, 12, true, max(float32(width)-360, 200)), c.Fg, 12)},
		}))
	} else if width, _ := w.WindowSize(); width >= narrowWindow {
		hint := "? for the keys"
		if !a.sh.AllowsWrites() {
			hint = "Read-only: nothing here changes a cluster  ·  " + hint
		}
		content = append(content, look.Gap(), look.Small(hint, c.Muted))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "status:bar", Sizing: gui.FillFixed, Height: statusHeight, Color: c.Surface, Padding: gui.NewPadding(0, 12, 0, 12), Spacing: gui.SpacingPx(6),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})
}

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return list.Count(n) + " " + what
}

func (a *App) body(w *gui.Window, c *look.Colors) gui.View {
	if a.sh.Place().Context == "" {
		width, _ := w.WindowSize()
		if a.sh.Place().Plugin != (shell.PluginPage{}) {
			return a.overBottom(w, c, float32(width), func(w *gui.Window, c *look.Colors) gui.View { return a.pluginPlace(w, c, float32(width)) })
		}
		return a.overBottom(w, c, float32(width), a.clusterPage)
	}
	var parts []gui.View
	if a.sideShown(w) {
		parts = append(parts, a.sidebar(w, c, a.sideWidth), a.gripView("side:grip", c, func(x float32) { a.sideWidth = x - gripWidth/2 }))
	}
	return row(append(parts, a.overBottom(w, c, a.room, a.content))...)
}

// content is the list, the open object, or both.
func (a *App) content(w *gui.Window, c *look.Colors) gui.View {
	if a.sh.Place().Plugin != (shell.PluginPage{}) {
		return a.pluginPlace(w, c, a.room)
	}
	main := a.main(w, c)
	if a.page == nil {
		return main
	}
	if !a.beside() {
		return a.object(w, c, a.room)
	}
	width, _ := w.WindowSize()
	size := a.besideWidth()
	return row(main, a.gripView("object:grip", c, func(x float32) { a.objectWidth = float32(width) - x - gripWidth/2 }), a.object(w, c, size))
}

// besideWidth is that of an object beside its list.
func (a *App) besideWidth() float32 {
	if a.objectWidth == 0 {
		a.objectWidth = a.room / 2
	}
	return min(max(a.objectWidth, minObject), a.room-minList)
}

func row(parts ...gui.View) gui.View { return box(gui.FillFill, look.Current().Bg, parts...) }

// sideShown says whether the sidebar has a place in the window.
func (a *App) sideShown(w *gui.Window) bool {
	if width, _ := w.WindowSize(); width < narrowWindow {
		return a.overThere
	}
	return !a.sh.Sidebar.Hidden
}

func (a *App) toggleSidebar(w *gui.Window) {
	if width, _ := w.WindowSize(); width < narrowWindow {
		a.overThere = !a.overThere
	} else {
		a.sh.Sidebar.Hidden = !a.sh.Sidebar.Hidden
	}
	if !a.sideShown(w) {
		a.home = true
	} else if a.overThere {
		w.QueueCommand(func(w *gui.Window) { w.SetFocus(sideID) })
	}
}

// gripView is a line that is dragged to size what is beside it.
func (a *App) gripView(id string, c *look.Colors, to func(x float32)) gui.View {
	color := c.Border
	if a.grip == id {
		color = c.Accent
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FixedFill, Width: gripWidth, Color: c.Bg, Padding: gui.NewPadding(0, 2, 0, 2),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Hover: gui.HoverStyle{Color: c.Accent, Cursor: gui.CursorResizeEW}, A11YRole: gui.AccessRoleSplitter,
		A11YCfg:     gui.A11YCfg{A11YLabel: "Drag to resize"},
		Content:     []gui.View{box(gui.FillFill, color)},
		OnMouseDown: a.drags(id, func(e *gui.Event) { to(e.MouseX) }),
	})
}

// drags follows the mouse from a press on a grip to its release.
func (a *App) drags(id string, to func(*gui.Event)) func(gui.EventCtx) {
	return func(ctx gui.EventCtx) {
		ctx.Consume()
		a.grip = id
		ctx.Window.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				to(ctx.Event)
				ctx.Window.InvalidateLayout()
			},
			MouseUp: func(ctx gui.EventCtx) {
				a.grip = ""
				ctx.Window.MouseUnlock()
				ctx.Window.InvalidateLayout()
			},
		})
	}
}
