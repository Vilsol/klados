package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	pluginsID   = "plugins:page"
	pluginsRef  = "plugins:ref"
	pluginsUser = "plugins:user"
)

// managing is what the user has open on the page of the plugins.
type managing struct {
	ref  string
	open map[string]bool
	seen string // what had the keyboard when it was brought into sight
	// dismissed are the operations that the user put away.
	dismissed map[string]bool
}

func (a *App) followPlugins(w *gui.Window) {
	a.manages.open, a.manages.dismissed = map[string]bool{}, map[string]bool{}
	a.added.away = map[string]bool{}
	a.plugins = plugins.Follow(a.ctx, a.b, func() {
		a.sh.PluginsChanged()
		a.reoffer(w)
		a.changed(w)
	})
	a.createForms = func(gvr string) (out []createForm) {
		for _, e := range a.plugins.In(plugins.CreateForm, gvr) {
			out = append(out, createForm{Plugin: e.Plugin, ID: e.ID, Label: e.Label})
		}
		return out
	}
	if a.b.LoadsPlugins() {
		a.b.OnTopics(a.ctx, []string{"plugin:error", "plugin:asks"}, func(e realtime.TopicEvent) {
			var of struct{ Name, Error string }
			switch _ = json.Unmarshal(e.Payload, &of); {
			case of.Name == "":
			case e.Name == "plugin:asks":
				a.tell(w, "warn", "The plugin "+of.Name+" is off until you agree to what it may do", "")
			default:
				a.tell(w, "error", "The plugin "+of.Name+" failed", panelview.Head(panelview.Clean(of.Error), 500))
			}
		})
	}
	a.manage = plugins.Manage(a.ctx, a.b, a.plugins, plugins.Options{
		Changed: w.InvalidateLayout, Tell: func(tone, text, details string) { a.tell(w, tone, text, details) }, Asks: func() { a.askPlugin(w) },
	})
}

func (a *App) openPlugins(*gui.Window) { a.sh.OpenPlugin(shell.ManagePlugins) }

// askPlugin puts klados' question of what a plugin may do on the screen.
func (a *App) askPlugin(w *gui.Window) {
	q := a.manage.Question
	words := plugins.Words(q)
	a.asks(w, &question{title: words.Title, keep: "Cancel", lose: words.Yes, harmless: true, careful: true, wide: true,
		body: func(width float32) []gui.View { return a.consent(q, words, width) },
		done: func(yes bool) { a.manage.Answer(yes) },
	})
}

// consent is what klados says of a plugin, and, apart from it, what that says of
// itself.
func (a *App) consent(q *services.PluginQuestion, words plugins.Asked, width float32) []gui.View {
	c := look.Current()
	var content []gui.View
	for _, why := range q.Reasons {
		content = append(content, wrapped(why, c.Fg, look.TextBody.Set()))
	}
	content = append(append(content, wrapped(q.Scope, c.Muted, look.TextSmall.Set())), grants(q.Grants, q.From != "" || q.Kind == services.QuestionReview, c)...)
	if words.Components != "" {
		content = append(content, wrapped(words.Components, c.Muted, look.TextSmall.Set()))
	}
	says := []gui.View{look.Small("The plugin says", c.Muted), wrapped(words.Said, c.Fg, look.TextBody.Set())}
	if q.Source != "" {
		content = append(content, wrapped("It comes from "+q.Source, c.Muted, look.TextSmall.Set()))
	}
	return append(content, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.CalloutBorder.Border(), Radius: look.CalloutRadius.Radius(), Padding: look.Pad(look.CalloutPadY, look.CalloutPadX), Spacing: look.SpaceXS.Gap(),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "The plugin says"}, Content: says,
	}))
}

// grants say what a plugin may do, the most dangerous first.
func grants(list []plugin.Grant, marksNew bool, c *look.Colors) []gui.View {
	if len(list) == 0 {
		return []gui.View{wrapped("It asks for no permissions.", c.Fg, look.TextBody.Set())}
	}
	var out []gui.View
	for _, g := range list {
		text, ink, sign, more := g.Text, c.Fg, "•", ""
		switch g.Level {
		case plugin.LevelDanger:
			sign, ink = "⚠", c.Tones[toneBad].Text
		case plugin.LevelChange:
			sign = "⚠"
		}
		if marksNew && g.New {
			text += "  (new)"
		}
		content := []gui.View{wrapped(text, ink, look.TextBody.Set())}
		if len(g.Uses) > 0 {
			more = strings.Join(g.Uses, "\n")
		}
		if len(g.Unused) > 0 {
			verbs := []string{}
			for _, key := range g.Unused {
				_, verb, found := strings.Cut(key, ":")
				if !found {
					verb = key
				}
				verbs = append(verbs, verb)
			}
			more = strings.TrimPrefix(more+"\nNothing in the plugin uses "+strings.Join(verbs, ", ")+".", "\n")
		}
		if more != "" {
			content = append(content, wrapped(panelview.Clean(more), c.Muted, look.TextSmall.Set()))
		}
		out = append(out, gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceM.Gap(), Content: []gui.View{
			look.Text(sign, ink, look.TextBody.Set()), gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceXXS.Gap(), Content: content})),
		}})))
	}
	return out
}

// wrapRow is a row that goes on in the next line where the room ends.
func wrapRow(gap *look.Length, content ...gui.View) gui.View {
	return gui.Wrap(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: gap.Gap(), VAlign: gui.VAlignMiddle, Content: content}))
}

func bareRow(cfg gui.ContainerCfg) gui.ContainerCfg {
	cfg.SizeBorder, cfg.Radius = gui.NoBorder, gui.NoRadius
	if !cfg.Padding.IsSet() {
		cfg.Padding = gui.PaddingNone
	}
	return cfg
}

// pluginsPage is what manages the plugins.
func (a *App) pluginsPage(w *gui.Window, c *look.Colors, width float32) gui.View {
	content := []gui.View{look.Strong("Plugins", c.Fg, look.TextTitle.Set())}
	if !a.b.LoadsPlugins() {
		content = append(content, wrapped("This preview loads no plugins unless it is started with --plugins.", c.Fg, look.TextBody.Set()),
			wrapped("They run in the desktop app as before. With --plugins they run here, too: the klados that loads a plugin first keeps what it stores, and the other one reads that. A desktop app of an older version knows nothing of it, so do not start both with that one.", c.Muted, look.TextBody.Set()))
		return a.pluginsScroll(c, content)
	}
	content = append(content, a.installer(c, width < look.Px(700)))
	cards := a.plugins.Cards()
	errored, asking := plugins.Summary(cards)
	if errored != "" {
		content = append(content, note("plugins:errored", errored, toneBad, c))
	}
	if asking != "" {
		content = append(content, note("plugins:asking", asking, toneWarn, c))
	}
	if a.plugins.Known && len(cards) == 0 {
		content = append(content, wrapped("No plugins are installed.", c.Muted, look.TextBody.Set()))
	}
	for _, card := range cards {
		content = append(content, a.pluginCard(w, card, c, width-2*look.SectionPad.Px()))
	}
	return a.pluginsScroll(c, content)
}

func (a *App) pluginsScroll(c *look.Colors, content []gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: pluginsID, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Focusable: true, Color: c.Bg, Padding: look.PadAll(look.SectionPad), Spacing: look.SectionGap.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Plugins"}, Content: content,
		AmendLayout: func(ctx gui.EventCtx) { look.RevealFocus(ctx.Window, ctx.Layout, &a.manages.seen) },
	})
}

// installer installs from a registry or a file.
func (a *App) installer(c *look.Colors, narrow bool) gui.View {
	m := a.manage
	install := func(*gui.Window) { m.InstallFrom(a.manages.ref) }
	none := func(gui.KeyCode, *gui.Window) bool { return false }
	label, off := "Install", ""
	if m.Installing {
		label, off = "Installing…", "A plugin is being installed"
	}
	line := func(content ...gui.View) gui.View {
		return gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceM.Gap(), VAlign: gui.VAlignMiddle, Content: content}))
	}
	// beside puts buttons beside what there is to type, or below it.
	beside := func(typed []gui.View, buttons ...gui.View) []gui.View {
		if narrow {
			return append(typed, line(buttons...))
		}
		return []gui.View{line(append(typed, buttons...)...)}
	}
	rows := beside([]gui.View{a.input(pluginsRef, "Install from a registry: ghcr.io/owner/plugin:v1", a.manages.ref, func(t string) { a.manages.ref = t }, install, none)},
		look.Button{ID: "plugins:install", Label: label, Off: off, Disabled: a.manages.ref == "", Do: install}.View(c),
		look.Button{ID: "plugins:file", Label: "Install a file…", Says: "Install a plugin from a file", Off: off, Do: a.installFile}.View(c),
	)
	if l := m.Login; l != nil {
		login := func(*gui.Window) { m.LogIn() }
		field := func(id, label, value string, hidden bool, to func(string)) gui.View {
			cfg := look.Field(c, false)
			cfg.IsPassword = hidden
			return typeIn(cfg, id, label, value, "", to, login, none)
		}
		rows = append(append(rows, wrapped(l.Host+" asks who you are. klados keeps the login where docker does, in ~/.docker/config.json.", c.Fg, look.TextBody.Set())), beside([]gui.View{
			field(pluginsUser, "User name", l.User, false, func(t string) { l.User = t }), field("plugins:password", "Password or token", l.Password, true, func(t string) { l.Password = t })},
			look.Button{ID: "plugins:insecure", Label: "By HTTP", Says: "Ask this registry by HTTP, without encryption", On: l.Insecure, Do: func(*gui.Window) { l.Insecure = !l.Insecure }}.View(c),
			look.Button{ID: "plugins:login", Label: "Log in and install", Off: off, On: true, Do: login}.View(c),
		)...)
	}
	if m.Problem != "" {
		rows = append(rows, note("plugins:problem", panelview.Head(panelview.Clean(m.Problem), 1000), toneBad, c))
	}
	return gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceM.Gap(), Content: rows}))
}

func (a *App) installFile(w *gui.Window) {
	w.NativeOpenDialog(gui.NativeOpenDialogCfg{Title: "Install a plugin", Filters: []gui.NativeFileFilter{{Name: "Plugins (.oci.tar.gz)", Extensions: []string{"gz", "tar"}}}, OnDone: func(r gui.NativeDialogResult, w *gui.Window) {
		if r.Status == gui.DialogOK && len(r.Paths) > 0 {
			a.manage.InstallFile(r.Paths[0].Path)
		}
	}})
}

func (a *App) pluginCard(w *gui.Window, card plugins.Card, c *look.Colors, width float32) gui.View {
	id, name, m := "plugins:"+card.Name, card.Name, a.manage
	busy := ""
	if m.Busy(name) {
		busy = "Something is being done to it"
	}
	// The name of a plugin says whose buttons they are, and where the row ends.
	title := []gui.View{look.Strong(look.Cut(w, card.Title, look.CardTitle.Set(), true, max(width-look.Px(300), look.Px(120))), c.Fg, look.CardTitle.Set())}
	if card.Title != name {
		title = append(title, look.Small(name, c.Muted))
	}
	if card.Version != "" {
		title = append(title, look.Small(card.Version, c.Muted))
	}
	title = append(title, look.Badge(card.Status, c.Tones[card.Tone]))
	for _, tag := range card.Tags {
		title = append(title, look.Badge(tag, c.Tones[toneNone]))
	}
	button := func(what, says string, do func(*gui.Window)) gui.View {
		return look.Button{ID: id + ":" + what, Label: what, Says: says + " " + name, Off: busy, Do: do}.View(c)
	}
	change := func(op backend.PluginOp) func(*gui.Window) {
		return func(*gui.Window) { m.Change(op, name) }
	}
	var acts []gui.View
	if card.Reviews {
		acts = append(acts, look.Button{ID: id + ":review", Label: "Look and agree…", Says: "Look at what " + name + " may do, and agree", On: true, Off: busy, Do: func(*gui.Window) { m.Review(name) }}.View(c))
	}
	if card.Disabled {
		acts = append(acts, button("Enable", "Enable", change(backend.EnablePlugin)))
	} else {
		acts = append(acts, button("Reload", "Reload", change(backend.ReloadPlugin)), button("Disable", "Disable", change(backend.DisablePlugin)))
	}
	if slices.Contains(a.pluginPages(), ofPlugin+name) {
		acts = append(acts, button("Settings…", "Settings of", func(*gui.Window) { a.openSettings("", ofPlugin+name) }))
	}
	acts = append(acts, button("Uninstall…", "Uninstall", func(w *gui.Window) { a.uninstall(w, name) }))
	open := a.manages.open[name]
	sign := "▸ "
	if open {
		sign = "▾ "
	}
	acts = append(acts, look.Button{ID: id + ":more", Label: sign + "Permissions", Says: "What " + name + " may do", Bare: true, Do: func(*gui.Window) { a.manages.open[name] = !open }}.View(c))
	content := []gui.View{wrapRow(look.SpaceS, title...)}
	if card.Description != "" {
		content = append(content, wrapped(card.Description, c.Muted, look.TextSmall.Set()))
	}
	for _, l := range card.Lines {
		ink := c.Muted
		if l.Tone != toneNone {
			ink = c.Tones[l.Tone].Text
		}
		content = append(content, wrapped(l.Text, ink, look.TextSmall.Set()))
	}
	for _, op := range card.Operations {
		content = append(content, a.operation(op, nil, c))
	}
	content = append(content, wrapRow(look.SpaceS, acts...))
	if open {
		content = append(append(content, wrapped("On every cluster, with your own access, it may:", c.Muted, look.TextSmall.Set())), grants(card.Grants, false, c)...)
		if card.Develops {
			label, op := "I develop this plugin", backend.DevelopPlugin
			if card.Development {
				label, op = "Ask again when its files change", backend.ReleasePlugin
			}
			content = append(content, wrapRow(look.SpaceM, button(label, label+":", change(op))), wrapped("A plugin under development runs whatever its files on this computer come to ask for, without a question. Whoever can change its folder can then do all that a plugin can.", c.Muted, look.TextSmall.Set()))
		}
		content = append(content, look.Small(look.CutMiddle(w, card.Dir, look.TextSmall.Set(), false, width-2*(look.CardPad.Px()+look.CardBorder.Set())), c.Muted))
	}
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.CardBorder.Border(), Radius: look.CardRadius.Radius(), Padding: look.PadAll(look.CardPad), Spacing: look.SpaceM.Gap(),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Plugin " + name, A11YDescription: card.Status}, Content: content,
	})
}

func (a *App) uninstall(w *gui.Window, name string) {
	a.asks(w, &question{title: "Uninstall the plugin " + name + "?", text: "This deletes the plugin, its settings and all that it stored on this computer, for every klados here. It cannot be undone.", keep: "Cancel", lose: "Uninstall", careful: true, done: func(yes bool) {
		if yes {
			a.manage.Change(backend.UninstallPlugin, name)
		}
	}})
}

// operation is an action of a plugin that goes on, or how it ended. seen puts it
// away, nil where it stays.
func (a *App) operation(op services.Operation, seen func(), c *look.Colors) gui.View {
	id, running := "operation:"+op.ID, op.Status == services.ActionRunning
	of := "Plugin " + op.Title + " · " + op.Cluster
	if op.Plugin == ui.App {
		of = "klados · " + op.Cluster
	}
	if op.Target != nil {
		of += " · " + op.Target.Name
	}
	label := panelview.Head(panelview.Plain(op.Label), 100)
	head := []gui.View{gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceXXS.Gap(), Content: []gui.View{wrappedStrong(label, c.Fg, look.TextSmall.Set()), wrapped(panelview.Head(panelview.Plain(of), 200), c.Muted, look.TextSmall.Set())}}))}
	content := []gui.View{}
	edge := c.Border
	if running {
		cancel := look.Button{ID: id + ":cancel", Label: "Cancel", Says: "Cancel " + label, Do: func(*gui.Window) { a.b.CancelOperation(op.ID) }}
		if op.Cancelling {
			cancel.Label, cancel.Off = "Stopping…", "It stops after the step in progress"
		}
		if !op.Whole {
			head = append(head, cancel.View(c))
		}
		says := "in progress"
		if op.Steps > 0 || op.Fraction != nil {
			says = fmt.Sprintf("step %d", op.Steps)
		}
		if op.Fraction != nil {
			part := float32(min(max(*op.Fraction, 0), 1))
			says = fmt.Sprintf("%d%%, %s", int(part*100+0.5), says)
			content = append(content, gui.ProgressBar(gui.ProgressBarCfg{ID: id + ":bar", Percent: part, Sizing: gui.FillFixed, Height: look.GaugeHeight.Px(), Color: c.Hover, ColorBar: c.Accent, A11YCfg: gui.A11YCfg{A11YLabel: label + ": progress", A11YDescription: says}}))
		}
		content = append(content, look.Small(says, c.Muted))
		if op.Did != "" {
			content = append(content, wrapped(panelview.Head(panelview.Plain(op.Did), 300)+".", c.Fg, look.TextSmall.Set()))
		}
		if op.Waits != "" {
			content = append(content, wrapped("Waiting: "+panelview.Head(panelview.Plain(op.Waits), 300), c.Tones[toneWarn].Text, look.TextSmall.Set()))
		} else if op.Message != "" {
			says := panelview.Head(panelview.Plain(op.Message), 300)
			if op.Plugin != ui.App {
				says = "The plugin says: " + says
			}
			content = append(content, wrapped(says, c.Fg, look.TextSmall.Set()))
		}
	} else {
		if seen != nil {
			head = append(head, look.Button{ID: id + ":seen", Label: "×", Says: "Dismiss " + label, Bare: true, Do: func(*gui.Window) { seen() }}.View(c))
		}
		if edge = c.Tones[toneWarn].Line; op.Status == services.ActionDone {
			edge = c.Accent
		} else if op.Status == services.ActionFailed {
			edge = c.Tones[toneBad].Line
		}
		content = append(content, wrapped(panelview.Head(panelview.Clean(op.Result), 600), c.Fg, look.TextSmall.Set()))
	}
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, MaxWidth: look.Px(460), Color: c.Surface, ColorBorder: edge, SizeBorder: look.ToastBorder.Border(), Radius: look.ToastRadius.Radius(), Padding: look.Pad(look.ToastPadY, look.ToastPadX), Spacing: look.SpaceS.Gap(),
		A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: label + ", " + string(op.Status)},
		Content: append([]gui.View{gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceM.Gap(), Content: head}))}, content...),
	})
}

// operations are those that go on, over the window: they outlive what began them.
func (a *App) operations(w *gui.Window, c *look.Colors) []gui.View {
	ops, wake := a.plugins.Operations(a.now(), a.manages.dismissed)
	if a.sh.Place().Plugin == shell.ManagePlugins {
		ops = slices.DeleteFunc(ops, func(op services.Operation) bool { return op.Plugin != ui.App }) // the cards have those of plugins
	}
	if wake > 0 {
		a.lookAgain(w, wake)
	}
	if len(ops) == 0 {
		return nil
	}
	var content []gui.View
	slices.Reverse(ops)
	for _, op := range ops {
		content = append(content, a.operation(op, func() { a.manages.dismissed[op.ID] = true }, c))
	}
	width, _ := w.WindowSize()
	return []gui.View{gui.Column(bareRow(gui.ContainerCfg{ID: "operations:all", Float: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatBottomLeft, FloatOffsetX: look.SpaceL.Px(), FloatOffsetY: -look.StatusBarHeight.Px() - look.SpaceL.Px(), FloatZIndex: 50,
		Sizing: gui.FixedFit, Width: min(look.ToastWidth.Px(), float32(width)-2*look.SpaceL.Px()), Spacing: look.ToastGap.Gap(), Content: content}))}
}

const (
	toneNone = list.NoTone
	toneWarn = list.Warn
	toneBad  = list.Bad
)
