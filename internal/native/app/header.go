package app

import (
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

func (a *App) header(w *gui.Window, c *look.Colors) gui.View {
	icon := func(id, sign, says string, enabled bool, do func()) look.Button {
		return look.Button{ID: "header:" + id, Icon: sign, Says: says, Bare: true, Disabled: !enabled, Do: func(*gui.Window) { do() }}
	}
	window, _ := w.WindowSize()
	wide, gap := !isNarrow(w), headerGap(w)
	// What the rest of the bar leaves to the name of the cluster and the namespaces.
	names := float32(window) - 2*look.HeaderPadX.Px() - gap
	take := func(width float32) { names -= width + gap }
	back, forward := icon("back", gui.IconArrowLeft, "Go back", a.sh.CanGoBack(), a.sh.Back), icon("forward", gui.IconArrowRight, "Go forward", a.sh.CanGoForward(), a.sh.Forward)
	take(together(w, back, forward))
	var tools []look.Button
	if b := a.workButton(w, wide); b != nil {
		tools = append(tools, *b)
	}
	if wide {
		label := strings.TrimSpace("Find…   " + a.keyOf("command-palette"))
		tools = append(tools, look.Button{ID: "header:find", Icon: gui.IconSearch, Label: label, Says: "Find a kind, an object, a cluster or a command", Do: a.togglePalette})
	}
	tools = append(tools, icon("settings", gui.IconGear, "Settings", true, func() { a.openSettings("", a.prefs.page) }))
	take(together(w, tools...))

	snap := a.sh.Snapshot()
	var trouble *look.Button
	if kc, ok := snap.Context(snap.Active); ok {
		if conn := shell.ConnectionOf(kc); conn.Tone != list.OK {
			trouble = &look.Button{ID: "header:connection", Icon: gui.IconWarning, Label: conn.Label, Says: "Connection: " + conn.Label + ". What can be done", Do: a.openConnection}
			if !wide {
				trouble.Label = ""
			}
			take(trouble.Width(w))
		}
	}
	mark, tone, short := Mark(a.sh.AllowsWrites()), list.Warn, "Read-only"
	if a.sh.AllowsWrites() {
		tone, short = list.Bad, "Changes clusters"
	}
	if names-badgeWidth(w, mark) < look.Px(220) {
		mark = short
	}
	take(badgeWidth(w, mark))
	names = max(names, look.Px(120))
	field, cluster := float32(0), names
	if snap.Active != "" {
		field = min(names*0.4, look.PickerWidth.Px())
		cluster = names - field - gap
	}
	cluster = min(cluster, look.Px(360))

	var right []gui.View
	if snap.Active != "" {
		kc, _ := snap.Context(snap.Active)
		taken := min(clusterFieldWidth(w, kc.DisplayName), cluster) + field + gap
		if theirs := a.widgets(w, c, &a.added.header, plugins.HeaderWidget, names-taken-gap); len(theirs) > 0 {
			right = append(right, beside(look.SpaceM, theirs...))
		}
	}
	right = append(right, beside(look.SpaceS, views(c, tools...)...), look.Badge(mark, c.Tones[tone]))
	left := []gui.View{beside(look.SpaceS, views(c, back, forward)...), a.clusterButton(w, c, cluster)}
	if trouble != nil {
		left = append(left, trouble.View(c))
	}
	if snap.Active != "" {
		left = append(left, a.namespaces(w, c, field))
	} else {
		a.names = nil
	}
	return headerBar("header:bar", w, c, left, right)
}

// headerBar is the bar with what is at its left and at its right.
func headerBar(id string, w *gui.Window, c *look.Colors, left, right []gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: look.HeaderHeight.Px(), Color: c.Surface, Padding: gui.PadVH(0, look.HeaderPadX.Px()), Spacing: gui.SpacingPx(headerGap(w)),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleToolbar,
		A11YCfg: gui.A11YCfg{A11YLabel: "Header"}, Content: slices.Concat(left, []gui.View{look.Gap()}, right),
	})
}

func headerGap(w *gui.Window) float32 {
	if isNarrow(w) {
		return look.HeaderGap.Px() / 2
	}
	return look.HeaderGap.Px()
}

// beside has views in a row, as wide as they are.
func beside(gap *look.Length, views ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: views})
}

func views(c *look.Colors, buttons ...look.Button) (out []gui.View) {
	for _, b := range buttons {
		out = append(out, b.View(c))
	}
	return out
}

// together is how wide buttons are beside each other.
func together(w *gui.Window, buttons ...look.Button) (width float32) {
	for i, b := range buttons {
		if width += b.Width(w); i > 0 {
			width += look.SpaceS.Px()
		}
	}
	return width
}

func badgeWidth(w *gui.Window, text string) float32 {
	return look.TextWidth(w, text, look.BadgeText.Set(), false) + 2*(look.BadgePadX.Px()+look.BadgeBorder.Set())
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
	return clusterField(w, c, "header:cluster", label, says, dot, room, a.openSwitcher)
}

// clusterField is a button with the name of a cluster, at most room wide.
func clusterField(w *gui.Window, c *look.Colors, id, label, says string, dot gui.Color, room float32, do func(*gui.Window)) gui.View {
	size := look.PickerText.Set()
	return gui.Button(gui.ButtonCfg{
		ID: id, Sizing: gui.FitFixed, Height: look.PickerHeight.Px(), Padding: gui.PadVH(0, look.PickerPadX.Px()), SizeBorder: look.PickerBorder.Border(), Radius: look.PickerRadius.Radius(),
		Colors:  gui.ColorSet{Base: c.Bg, Hover: c.Hover, Click: c.Hover, Focus: c.Bg, Border: c.Border, BorderFocus: c.Accent},
		A11YCfg: gui.A11YCfg{A11YLabel: says},
		Content: []gui.View{beside(look.PickerGap, look.Dot(dot, look.DotSize.Set()), look.Strong(look.CutMiddle(w, label, size, true, room-clusterFieldWidth(w, "")), c.Fg, size), look.Small("▾", c.Muted))},
		OnClick: func(ctx gui.EventCtx) {
			do(ctx.Window)
			ctx.Consume()
		},
	})
}

// clusterFieldWidth is how wide it is with all of a name.
func clusterFieldWidth(w *gui.Window, label string) float32 {
	return 2*(look.PickerPadX.Px()+look.PickerBorder.Set()+look.PickerGap.Px()) + look.DotSize.Px() + look.Width(w, "▾") + look.TextWidth(w, label, look.PickerText.Set(), true)
}

// openConnection says how the cluster on screen is connected and why, and what
// can be done about it.
func (a *App) openConnection(w *gui.Window) {
	snap := a.sh.Snapshot()
	kc, ok := snap.Context(snap.Active)
	if !ok {
		return
	}
	conn := shell.ConnectionOf(kc)
	var todo []shell.Command
	add := func(title, detail string, do func()) {
		todo = append(todo, shell.Command{Title: title, Detail: detail, Do: do})
	}
	switch {
	case !conn.Up:
		add("Connect", "", func() { a.sh.Store.Connect(kc.ID) })
	case conn.Retry:
		add("Retry now", "Klados keeps trying by itself too", func() { a.sh.Store.Connect(kc.ID) })
	}
	if conn.Up {
		add("Disconnect", "it stays so at the next start", func() { a.disconnect(w, kc.ID) })
	}
	if sign := shell.Unverified(kc); sign != "" || kc.Problem != nil && kc.Problem.Kind == cluster.ProblemCertificate {
		add("TLS verification…", sign, func() { a.openSettings(kc.ID, prefs.Cluster) })
	}
	if conn.Message != "" {
		add("Copy what is wrong", "", func() { w.SetClipboard(kc.DisplayName + ": " + conn.Label + ". " + conn.Message) })
	}
	add("Show the list of clusters", "", func() { a.sh.Go(shell.Place{}) })
	p := a.sh.OpenChoice(todo)
	p.Says = "Connection of " + kc.DisplayName
	p.Text = strings.TrimSpace(kc.DisplayName + ": " + conn.Label + ". " + conn.Message)
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

// work is what goes on while the user does something else.
func (a *App) work(w *gui.Window) (out []shell.Command) {
	for _, ch := range a.doing {
		out = append(out, shell.Command{Title: ch.Doing(), Detail: ch.Progress(), Kind: "Change", Do: func() { a.showChange(w, ch) }})
	}
	for _, e := range a.sh.Exports() {
		cluster := ""
		if kc, ok := a.sh.Snapshot().Context(e.At.Context); ok {
			cluster = " of " + kc.DisplayName
		}
		out = append(out, shell.Command{Title: "Exporting " + e.Kind + cluster, Kind: "Export", Do: func() { a.sh.Go(e.At) }})
	}
	return out
}

// showChange opens the dialog of a change that was put aside, or of what became
// of it.
func (a *App) showChange(w *gui.Window, ch *shell.Change) {
	if a.modal() {
		return
	}
	a.doing = slices.DeleteFunc(a.doing, func(o *shell.Change) bool { return o == ch })
	a.openChange(w, ch)
}

// workButton says what goes on, and is the way back to it; nil for nothing.
func (a *App) workButton(w *gui.Window, wide bool) *look.Button {
	work := a.work(w)
	if len(work) == 0 {
		return nil
	}
	one := work[0]
	says := strings.TrimSuffix(one.Title+": "+one.Detail, ": ")
	if len(a.doing) > 0 {
		done, all := len(a.doing[0].Results), len(a.doing[0].Objects)
		one.Title = list.Count(done) + " of " + list.Count(all) + "  ·  " + one.Title
	}
	b := &look.Button{ID: "header:work", Icon: gui.IconClock, Label: look.Cut(w, one.Title, look.ButtonText.Set(), false, look.Px(220)), Says: says, Do: func(*gui.Window) { one.Do() }}
	if len(work) > 1 {
		b.Label = counted(len(work), "thing") + " going on"
		b.Says = b.Label + ". Go to one"
		b.Do = func(w *gui.Window) {
			p := a.sh.OpenChoice(a.work(w))
			p.Says = "What goes on"
			a.openOverlay(w, overlay{kind: overPalette, palette: p})
		}
	}
	if !wide {
		b.Label = ""
	}
	return b
}
