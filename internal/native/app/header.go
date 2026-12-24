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
	icon := func(id, sign, says string, enabled bool, do func()) gui.View {
		return look.Button{ID: "header:" + id, Icon: sign, Says: says, Bare: true, Disabled: !enabled, Do: func(*gui.Window) { do() }}.View(c)
	}
	window, _ := w.WindowSize()
	width, wide := float32(window), window >= narrowWindow
	mark := Mark(a.sh.AllowsWrites())
	// What the rest of the bar leaves to the name of the cluster and the
	// namespaces: the mark is on every screen.
	names := width - look.Room(190) - look.Width(w, mark)
	var right []gui.View
	if b, room := a.workButton(w, wide); b != nil {
		right, names = append(right, b.View(c)), names-room
	}
	if wide {
		label := strings.TrimSpace("Find…   " + a.keyOf("command-palette"))
		right = append(right, look.Button{ID: "header:find", Icon: gui.IconSearch, Label: label, Says: "Find a kind, an object, a cluster or a command", Do: a.togglePalette}.View(c))
		names -= look.Width(w, label) + 50
	}
	if room := look.Room(34); names-room > 0 { // Ctrl+, has them too
		right, names = append(right, icon("settings", gui.IconGear, "Settings", true, func() { a.openSettings("", a.prefs.page) })), names-room
	}

	snap := a.sh.Snapshot()
	trouble := gui.View(nil)
	if kc, ok := snap.Context(snap.Active); ok {
		if conn := shell.ConnectionOf(kc); conn.Tone != list.OK {
			b := look.Button{ID: "header:connection", Icon: gui.IconWarning, Label: conn.Label, Says: "Connection: " + conn.Label + ". What can be done", Do: a.openConnection}
			names -= 44
			if wide {
				names -= look.Width(w, b.Label)
			} else {
				b.Label = ""
			}
			trouble = b.View(c)
		}
	}
	tone, short := list.Warn, "Read-only"
	if a.sh.AllowsWrites() {
		tone, short = list.Bad, "Changes clusters"
	}
	if names < 110 {
		names, mark = names+look.Width(w, mark)-look.Width(w, short), short
	}
	names = max(names, 110)
	if snap.Active != "" {
		kc, _ := snap.Context(snap.Active)
		taken := min(look.Width(w, kc.DisplayName)+50, names*0.6, 320) + min(look.Width(w, a.sh.Selection())+50, names*0.4, 200)
		right = append(a.widgets(w, c, &a.added.header, plugins.HeaderWidget, names-taken), right...)
	}
	right = append(right, look.Badge(mark, c.Tones[tone]))
	content := []gui.View{
		icon("back", gui.IconArrowLeft, "Go back", a.sh.CanGoBack(), a.sh.Back),
		icon("forward", gui.IconArrowRight, "Go forward", a.sh.CanGoForward(), a.sh.Forward),
		a.clusterButton(w, c, min(names*0.6, 320)),
	}
	if trouble != nil {
		content = append(content, trouble)
	}
	if snap.Active != "" {
		content = append(content, look.Button{
			ID: "header:namespaces", Label: look.Cut(w, a.sh.Selection(), 12, false, min(names*0.4, 200)) + "  ▾", Says: "Namespaces: " + a.sh.Selection(), Do: a.openNamespaces,
		}.View(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "header:bar", Sizing: gui.FillFixed, Height: look.Room(headerHeight), Color: c.Surface, Padding: gui.NewPadding(0, 12, 0, 8), Spacing: gui.SpacingPx(8),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleToolbar,
		A11YCfg: gui.A11YCfg{A11YLabel: "Header"}, Content: append(append(content, look.Gap()), right...),
	})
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

// workButton says what goes on, and is the way back to it; nil for nothing. room
// is what it takes.
func (a *App) workButton(w *gui.Window, wide bool) (b *look.Button, room float32) {
	work := a.work(w)
	if len(work) == 0 {
		return nil, 0
	}
	one := work[0]
	says := strings.TrimSuffix(one.Title+": "+one.Detail, ": ")
	if len(a.doing) > 0 {
		done, all := len(a.doing[0].Results), len(a.doing[0].Objects)
		one.Title = list.Count(done) + " of " + list.Count(all) + "  ·  " + one.Title
	}
	b = &look.Button{ID: "header:work", Icon: gui.IconClock, Label: look.Cut(w, one.Title, 12, false, 220), Says: says, Do: func(*gui.Window) { one.Do() }}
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
	return b, look.Width(w, b.Label) + 50
}
