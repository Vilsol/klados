package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	// headerHeight and statusHeight are as in look (HeaderHeight, StatusBarHeight), for
	// the bottom panel and the windows of its tabs.
	headerHeight = 48
	statusHeight = 28
	// gripWidth is that of what is dragged between two parts, and all below, too, are as at
	// the usual text size.
	gripWidth = 5

	// Below this width the sidebar goes over the content, when asked for.
	narrowWindow = 800
	// Below this one, whatever the text is, there is no room for an object and some of its
	// list.
	narrowContent = 720
	minSide       = 180
	maxSide       = 480
	minObject     = 340
	minList       = 260

	doubleClick = 400 * time.Millisecond
)

// isNarrow says whether the window has no room for the sidebar beside the content.
func isNarrow(w *gui.Window) bool {
	width, _ := w.WindowSize()
	return float32(width) < look.Px(narrowWindow)
}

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
		a.room -= a.sidePx() + look.Px(gripWidth)
	}
	a.term.shells.Hide()
	a.sh.ShowEvents(a.page == nil || a.inDrawer())
	a.keepFocus(w)
	a.settleQuestion(w)
	a.settleDialog(w)
	a.settleDemos()
	content := []gui.View{a.net.part(&part{of: "header", name: "the header", line: true}, func() gui.View { return a.header(w, c) }), look.Rule(c)}
	// A page in place of the list says it, and has the button.
	_, instead := a.instead()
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
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Content: slices.Concat(
			append(content, a.body(w, c), look.Rule(c), a.net.part(&part{of: "status", name: "the status bar", line: true}, func() gui.View { return a.status(w, c) })),
			a.net.parts(&part{of: "operations", name: "what plugins do", line: true}, func() []gui.View { return a.operations(w, c) }),
			a.net.parts(&part{of: a.overlay.kind, name: "what was opened over the window", line: true, again: a.closeOverlay}, func() []gui.View { return a.overlays(w, c) }),
			a.net.parts(&part{of: "toasts", name: "a message", line: true}, func() []gui.View { return a.toasts.Views(w) }),
		),
	})
}

// box is an empty area, or one around its content.
func box(sizing gui.Sizing, color gui.Color, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: sizing, Color: color, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: content,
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
	content := []gui.View{gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{wrapped(b.Text, t.Text, look.TextSmall.Set())},
	})}
	if b.Retry {
		content = append(content, look.Button{ID: "banner:retry", Label: "Retry now", Do: a.connectActive}.View(c))
	}
	if b.Connect {
		content = append(content, look.Button{ID: "banner:connect", Label: "Connect", Do: a.connectActive}.View(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "banner:problem", Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), Padding: look.Pad(look.StripPadY, look.TitleBarPadX), Spacing: look.SpaceL.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: b.Text}, Content: content,
	})
}

func (a *App) status(w *gui.Window, c *look.Colors) gui.View {
	snap := a.sh.Snapshot()
	var content []gui.View
	if kc, ok := snap.Context(snap.Active); ok {
		conn := shell.ConnectionOf(kc)
		content = append(content, look.Dot(dotOf(c, conn.Tone), look.DotSmall.Set()), a.link("status:connection", conn.Label, "Connection: "+conn.Label+". What can be done", c, func() { a.openConnection(w) }))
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
	content = append(content, a.drawingLink(w, c)...)
	content = append(content, a.openShellsLink(w, c)...)
	total, _ := w.WindowSize()
	content = append(content, a.widgets(w, c, &a.added.status, plugins.StatusBar, float32(total)-look.Px(700))...)
	if said := a.sh.Said(); said != "" {
		width, _ := w.WindowSize()
		content = append(content, gui.Row(gui.ContainerCfg{
			ID: "status:said", Sizing: gui.FitFit, Padding: gui.NewPadding(0, 0, 0, look.SpaceM.Px()), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
			A11YCfg: gui.A11YCfg{A11YLabel: said}, Content: []gui.View{look.Strong(look.CutMiddle(w, said, look.TextSmall.Set(), true, max(float32(width)-look.Px(360), look.Px(200))), c.Fg, look.TextSmall.Set())},
		}))
	} else if !isNarrow(w) {
		hint := a.hint([2]string{"shortcut-help", "the keys"})
		if !a.sh.AllowsWrites() {
			hint = strings.TrimSuffix("Read-only: nothing here changes a cluster  ·  "+hint, "  ·  ")
		}
		content = append(content, look.Gap(), look.Small(hint, c.Muted))
	}
	return statusBar("status:bar", c, content...)
}

func statusBar(id string, c *look.Colors, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: look.StatusBarHeight.Px(), Color: c.Surface, Padding: gui.PadVH(0, look.StatusBarPadX.Px()), Spacing: look.StatusBarGap.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})
}

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return list.Count(n) + " " + what
}

func (a *App) body(w *gui.Window, c *look.Colors) gui.View {
	if a.onSettings() || a.sh.Place().Context == "" {
		width, _ := w.WindowSize()
		if a.sh.Place().Plugin != (shell.PluginPage{}) {
			return a.overBottom(w, c, float32(width), a.placePart(func(w *gui.Window, c *look.Colors) gui.View { return a.pluginPlace(w, c, float32(width)) }))
		}
		page := a.clusterPage
		if a.onSettings() {
			page = a.settingsView
		}
		return a.overBottom(w, c, float32(width), a.placePart(page))
	}
	var parts []gui.View
	if a.sideShown(w) {
		width := a.sidePx()
		side := a.net.part(&part{of: "sidebar", name: "the sidebar", width: width}, func() gui.View { return a.sidebar(w, c, width) })
		parts = append(parts, side, a.gripView(w, sideGrip, c, "Width of the sidebar", width, 1, a.sizeSide, look.SideWidth.Px()))
	}
	return row(append(parts, a.overBottom(w, c, a.room, a.content))...)
}

// placePart is a page that has the place of the list.
func (a *App) placePart(page func(*gui.Window, *look.Colors) gui.View) func(*gui.Window, *look.Colors) gui.View {
	return func(w *gui.Window, c *look.Colors) gui.View {
		return a.net.part(&part{of: a.sh.Place(), name: "this page", typed: entered(a.added.page, a.added.settings)}, func() gui.View { return page(w, c) })
	}
}

// content is the list, the open object, or both.
func (a *App) content(w *gui.Window, c *look.Colors) gui.View {
	if a.sh.Place().Plugin != (shell.PluginPage{}) {
		return a.placePart(func(w *gui.Window, c *look.Colors) gui.View { return a.pluginPlace(w, c, a.room) })(w, c)
	}
	if a.list != nil {
		a.list.Covered = a.covered()
	}
	list := part{of: a.listOf, name: "the list", again: a.listAnew}
	if a.listOf == nil {
		list.of = "list"
	}
	main := a.net.part(&list, func() gui.View { return a.main(w, c) })
	if a.page == nil {
		return main
	}
	object := func(width float32) gui.View {
		return a.net.part(&part{of: a.page, name: "the object", width: width}, func() gui.View { return a.object(w, c, width) })
	}
	if !a.inDrawer() {
		return object(a.room)
	}
	size := a.drawerWidth()
	return row(main, gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Shadow: &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 110), BlurRadius: look.Px(48)},
		Content: []gui.View{
			a.gripView(w, objectGrip, c, "Width of the object", size, -1, a.sizeObject, a.room/2), object(size),
		},
	}))
}

// covered is how much of the list lies under the open object. What is there of it ends
// where that begins, so that all of its buttons, its bars and its last columns can be
// reached, but its columns stand as if it went on: none moves when an object opens.
func (a *App) covered() float32 {
	if a.page == nil || !a.inDrawer() {
		return 0
	}
	return a.drawerWidth() + look.Px(gripWidth)
}

// sizeObject keeps the width of an object over its list, as at the usual text size, 0 for
// half of the room.
func (a *App) sizeObject(width float32) {
	if a.objectWidth = width / look.Scale(); width == a.room/2 {
		a.objectWidth = 0
	}
}

// drawerWidth is that of an object over its list.
func (a *App) drawerWidth() float32 {
	width := a.room / 2
	if a.objectWidth != 0 {
		width = look.Px(a.objectWidth)
	}
	// Where there is no room for the least of both, they are as wide as each other.
	return min(max(width, min(look.Px(minObject), a.room/2)), max(a.room-look.Px(minList), a.room/2))
}

func row(parts ...gui.View) gui.View { return box(gui.FillFill, look.Current().Bg, parts...) }

// sideShown says whether the sidebar has a place in the window.
func (a *App) sideShown(w *gui.Window) bool {
	if a.onSettings() {
		return false
	}
	if isNarrow(w) {
		return a.overThere
	}
	return !a.sh.Sidebar.Hidden
}

func (a *App) toggleSidebar(w *gui.Window) {
	if isNarrow(w) {
		a.overThere = !a.overThere
	} else {
		a.sh.Sidebar.Hidden = !a.sh.Sidebar.Hidden
		a.keepSide()
	}
	if !a.sideShown(w) {
		a.home = true
	} else if a.overThere {
		w.QueueCommand(func(w *gui.Window) { w.SetFocus(sideID) })
	}
}

// gripView is the line between two parts of the window, to size one of them by
// with the mouse or the keyboard: the one to its left if side is 1, to its right
// if -1. A second click makes that as wide as it was at first.
func (a *App) gripView(w *gui.Window, id string, c *look.Colors, says string, width, side float32, to func(float32), first float32) gui.View {
	color := c.Border
	if a.grip == id || w.IsFocus(id) {
		color = c.Accent
	}
	grip := look.Px(gripWidth)
	before := float32(int(grip-1) / 2) // the line itself is 1 px
	if side < 0 {
		before = 0 // the edge of what lies over the rest
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Focusable: true, Sizing: gui.FixedFill, Width: grip, Color: c.Bg, Padding: gui.NewPadding(0, grip-1-before, 0, before),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Hover: gui.HoverStyle{Color: c.Accent, Cursor: gui.CursorResizeEW}, A11YRole: gui.AccessRoleSplitter,
		A11YCfg: gui.A11YCfg{A11YLabel: says, A11YDescription: strconv.Itoa(int(width)) + " pixels. Left and Right change it, Home makes it as it was at first"},
		Content: []gui.View{box(gui.FillFill, color)},
		OnMouseDown: func(ctx gui.EventCtx) {
			now := a.now()
			again := a.gripped == id && now.Sub(a.grippedAt) < doubleClick
			if a.gripped, a.grippedAt = id, now; again {
				to(first)
				ctx.Consume()
				return
			}
			from := width + grip/2 // the middle of the line
			if side < 0 {
				window, _ := ctx.Window.WindowSize()
				from = float32(window) - from
			}
			a.drags(id, func(e *gui.Event) { to(width + side*(e.MouseX-from)) })(ctx)
		},
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.Modifiers != 0 {
				return
			}
			switch ctx.Event.KeyCode {
			case gui.KeyLeft:
				to(width - side*look.Px(gripStep))
			case gui.KeyRight:
				to(width + side*look.Px(gripStep))
			case gui.KeyHome:
				to(first)
			default:
				return
			}
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		},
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
