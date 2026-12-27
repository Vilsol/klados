package app

import (
	"cmp"
	"os"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	textview "github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	setID     = "set:"
	setSearch = setID + "search"
	setNav    = setID + "pages"
	setBody   = setID + "body"

	// Below this width the pages are behind a button.
	narrowSettings = 720
)

// settingsPage is what the page of the settings keeps while it is not shown.
type settingsPage struct {
	*prefs.Model
	page string
	// at had the keyboard in the last frame, and show is to come into view.
	at, show string
	// to is to get it once it is drawn.
	to string
	// key is the command that is given another key, and pressed what was pressed
	// for it that another one has.
	key     string
	pressed string
	why     string
	// adding is a filter that has no name yet.
	adding *newFilter
	// schemas are the forms of plugins, by name.
	schemas map[string]*schemaForm
	// licences is the text of that page, nil before it is first shown.
	licences *textview.Editor
	sizes    sizesPage
}

// setLine is one thing on a page: a setting, a key, the columns of a kind.
type setLine struct {
	id, title, help string
	// words find it besides those two.
	words   string
	content []gui.View
	// beside: the content is to the right of the title, on one line.
	beside bool
	// first is the ID of what gets the keyboard.
	first string
	// from says where it comes from, with what can be done about that.
	from    string
	actions []look.Button
	// wrong is what is wrong with what was entered, locked why it stays as it is.
	wrong, locked string
}

func (a *App) openSettings(of cluster.ContextID, page string) {
	a.newSettings()
	if !a.onSettings() {
		a.prefs.sizes = sizesPage{on: a.prefs.sizes.on}
	}
	if of != a.prefs.Of {
		a.prefs.For(of)
	}
	pages := a.settingPages()
	if a.prefs.page = page; !slices.Contains(pages, page) {
		a.prefs.page = pages[0]
	}
	a.prefs.Query = ""
	a.readAgain()
	a.sh.OpenPage(shell.Settings)
}

func (a *App) newSettings() {
	if a.prefs.Model == nil {
		a.prefs = settingsPage{Model: prefs.New(a.b, func() { a.settingsChanged(a.w) }), page: prefs.General}
	}
}

func (a *App) onSettings() bool { return a.sh.Place().Page == shell.Settings }

// settingsChanged has a change take effect.
func (a *App) settingsChanged(w *gui.Window) {
	a.dress(w)
	a.sh.SettingsChanged()
	w.InvalidateLayout()
}

// settingsFollowed has what the desktop app saved in config.json take effect.
func (a *App) settingsFollowed(w *gui.Window) {
	a.clusters.table = nil // it is made of them
	a.settingsChanged(w)
	a.newKeys(w)
}

func (a *App) settingsOf() string {
	if kc, ok := a.sh.Snapshot().Context(a.prefs.Of); ok {
		return kc.DisplayName
	}
	if a.prefs.Of != "" {
		return "A cluster that is not there now"
	}
	return "All clusters"
}

// chooseSettings has the user say for which cluster the page is.
func (a *App) chooseSettings(w *gui.Window) {
	page := a.prefs.page
	to := func(id cluster.ContextID) func() {
		return func() {
			a.openSettings(id, page)
			a.home = true
		}
	}
	all := []shell.Command{{Title: "All clusters", Detail: "but for what one has of its own", Do: to("")}}
	for _, kc := range a.sh.Snapshot().Contexts {
		all = append(all, shell.Command{Title: kc.DisplayName, Detail: kc.Cluster, Do: to(kc.ID)})
	}
	p := a.sh.OpenChoice(all)
	p.Says = "Settings of which cluster?"
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

func (a *App) settingsView(w *gui.Window, c *look.Colors) gui.View {
	a.newSettings()
	if a.prefs.page != prefs.Components {
		return a.drawSettings(w, c)
	}
	// On the page where sizes are changed they hold for all but the page itself, which
	// so can be used whatever they are, and stays where it is under the pointer.
	return a.usualSizes().View(func(w *gui.Window) gui.View { return a.drawSettings(w, look.Current()) })
}

func (a *App) drawSettings(w *gui.Window, c *look.Colors) gui.View {
	m := &a.prefs
	width, _ := w.WindowSize()
	wide := !m.narrow(w)
	pages := a.settingPages()
	if !slices.Contains(pages, m.page) {
		m.page = pages[0]
	}
	a.followSettings(w)
	of := a.settingsOf()
	head := []gui.View{look.Strong("Settings", c.Fg, look.TitleBarText.Set()), look.Button{ID: setID + "of", Label: look.CutMiddle(w, of, look.ButtonText.Set(), false, look.Px(220)) + "  ▾", Says: "Settings of: " + of, Do: a.chooseSettings}.View(c)}
	if !wide && m.Query == "" {
		head = append(head, look.Button{ID: setID + "page", Label: a.settingsTitle(m.page) + "  ▾", Says: "Page: " + a.settingsTitle(m.page), Do: func(w *gui.Window) {
			var all []shell.Command
			for _, p := range pages {
				all = append(all, shell.Command{Title: a.settingsTitle(p), Do: func() { a.toSettings(p) }})
			}
			choice := a.sh.OpenChoice(all)
			choice.Says = "Go to a page of the settings"
			a.openOverlay(w, overlay{kind: overPalette, palette: choice})
		}}.View(c))
	}
	head = append(head, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: look.Px(360), MinWidth: look.Px(120), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{a.input(setSearch, "Search all settings", m.Query, func(t string) {
			m.Query = t
			w.ScrollVerticalTo(setBody, 0)
		}, func(w *gui.Window) { a.intoSettings(w) }, func(k gui.KeyCode, w *gui.Window) bool {
			switch {
			case k == gui.KeyEscape && m.Query != "":
				m.Query = ""
			case k == gui.KeyEscape:
				a.sh.ClosePage()
			case k == gui.KeyDown && wide && m.Query == "":
				w.SetFocus(setNav)
			case k == gui.KeyDown:
				a.intoSettings(w)
			default:
				return false
			}
			return true
		})},
	}), look.Gap(), look.Button{ID: setID + "close", Label: "Close", Do: func(*gui.Window) { a.sh.ClosePage() }}.View(c))
	if to := m.to; to != "" {
		m.to = ""
		w.QueueCommand(func(w *gui.Window) {
			w.SetFocus(to)
			w.InvalidateLayout()
		})
	}
	lines := a.settingLines(w, c)
	var content []gui.View
	title := a.settingsTitle(m.page)
	if m.Query != "" {
		title = counted(len(lines), "setting") + " found"
	}
	heading := []gui.View{gui.Row(gui.ContainerCfg{
		ID: setID + "title", Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleHeading, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: title}, Content: []gui.View{wrappedStrong(title, c.Fg, look.TextTitle.Set())},
	})}
	if about := a.aboutPage(); about != "" && m.Query == "" {
		heading = append(heading, wrapped(about, c.Muted, look.TextSmall.Set()))
	}
	content = append(content, gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, MaxWidth: look.SettingWidth.Px(), Padding: gui.PaddingNone, Spacing: look.SettingPartGap.Gap(), SizeBorder: gui.NoBorder, Content: heading}))
	name, ofPlugin := strings.CutPrefix(m.page, ofPlugin)
	if f := a.schemaForm(); f != nil {
		ofPlugin = false
		content = append(content, a.schemaNotes(c, name, f)...)
	}
	content = append(content, settingViews(c, lines, &m.show)...)
	if ofPlugin = ofPlugin && m.Query == ""; ofPlugin {
		room := float32(width) - 2*look.SettingPad.Px() - look.BarSize.Px()
		if wide {
			room -= look.SettingNavWidth.Px()
		}
		content = append(content, a.pluginSettings(w, c, name, room)...)
	}
	body := []gui.View{gui.Column(gui.ContainerCfg{
		ID: setBody, Focusable: ofPlugin, Sizing: gui.FillFill, Scrollable: true, Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: title}, Content: []gui.View{settingsBody(content...)},
	})}
	if a.onLicences() {
		body = []gui.View{a.licences(w, c, content)}
	} else if a.onComponents() {
		room := float32(width)
		if wide {
			room -= look.SettingNavWidth.Px()
		}
		body = []gui.View{a.components(w, c, room)}
	}
	if wide && m.Query == "" {
		body = append([]gui.View{a.settingsNav(w, c, pages)}, body...)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: []gui.View{titleBar(c, head...), look.Rule(c), row(body...)},
	})
}

// followSettings keeps what has the keyboard in view, and lets go of what was
// left.
func (a *App) followSettings(w *gui.Window) {
	m, id := &a.prefs, w.FocusID()
	if id == m.at {
		return
	}
	if was, ok := strings.CutPrefix(m.at, setID+"field-"); ok {
		m.Left(was)
		if f := a.schemaForm(); f != nil && f.Schema != nil {
			f.Left(was)
		}
	}
	if m.key != "" && id != "" && id != setID+"key-"+m.key && id != setID+"take-"+m.key {
		m.key, m.pressed, m.why = "", "", ""
	}
	m.sizes.left(m.at)
	if m.at = id; strings.HasPrefix(id, setID) && id != setSearch && id != setNav {
		m.show = id
	}
}

// comesIntoView is the AmendLayout of a part of a page that scrolls: with id in it,
// which is forgotten then, the page scrolls no further than it takes to show it.
func comesIntoView(id *string) func(gui.EventCtx) {
	return func(ctx gui.EventCtx) {
		if *id == "" {
			return
		}
		up := look.Scroller(ctx.Layout.Parent)
		if _, in := ctx.Layout.FindByID(*id); !in || up == nil {
			return
		}
		*id = ""
		it, page := ctx.Layout.Shape, up.Shape
		by := page.Y - it.Y
		if by <= 0 {
			by = min(0, max(page.Y+page.Height-it.Y-it.Height, by))
		}
		if by != 0 {
			ctx.Window.QueueCommand(func(w *gui.Window) {
				w.ScrollVerticalBy(page.ID, by)
				w.InvalidateLayout()
			})
		}
	}
}

// intoSettings gives the keyboard to the first thing on the page.
func (a *App) intoSettings(w *gui.Window) {
	if a.onLicences() {
		w.SetFocus(setLicences)
		return
	}
	if a.onComponents() {
		w.SetFocus(setComponents)
		return
	}
	if a.settingsPanel() != nil {
		w.SetFocus(setBody)
		return
	}
	if lines := a.settingLines(w, look.Current()); len(lines) > 0 {
		w.SetFocus(lines[0].first)
	}
}

func (settingsPage) narrow(w *gui.Window) bool {
	width, _ := w.WindowSize()
	return float32(width) < look.Px(narrowSettings)
}

func (a *App) toSettings(page string) {
	a.prefs.page = page
	a.readAgain()
	a.prefs.key, a.prefs.pressed, a.prefs.why = "", "", ""
	a.w.ScrollVerticalTo(setBody, 0)
	a.w.InvalidateLayout()
}

func (a *App) settingsNav(w *gui.Window, c *look.Colors, pages []string) gui.View {
	at, focused := slices.Index(pages, a.prefs.page), w.IsFocus(setNav)
	var items []gui.View
	for i, p := range pages {
		if strings.HasPrefix(p, ofPlugin) && !strings.HasPrefix(pages[i-1], ofPlugin) {
			items = append(items, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(look.SpaceL.Px(), look.SettingNavPadX.Px(), look.SpaceXS.Px(), look.SettingNavPadX.Px()+1), SizeBorder: gui.NoBorder, Content: []gui.View{look.Strong("Plugins", c.Muted, look.TextSmall.Set())}}))
		}
		items = append(items, settingsNavLine(w, c, setID+"page-"+p, a.settingsTitle(p), i == at, focused, func() { a.toSettings(p) }))
	}
	return gui.Column(gui.ContainerCfg{
		ID: setNav, Sizing: gui.FixedFill, Width: look.SettingNavWidth.Px(), Color: c.Surface, Padding: gui.PadVH(look.SpaceM.Px(), 0), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Focusable: true, A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Pages of the settings"}, A11YActive: setID + "page-" + a.prefs.page, Content: items,
		OnKeyDown: func(ctx gui.EventCtx) {
			switch k := ctx.Event.KeyCode; {
			case ctx.Event.Modifiers != 0:
				return
			case k == gui.KeyUp && at == 0:
				ctx.Window.SetFocus(setSearch)
			case k == gui.KeyUp:
				a.toSettings(pages[at-1])
			case k == gui.KeyDown:
				a.toSettings(pages[min(at+1, len(pages)-1)])
			case k == gui.KeyRight, k == gui.KeyEnter:
				a.intoSettings(ctx.Window)
			default:
				return
			}
			ctx.Consume()
		},
	})
}

// settingsNavLine is a page in the list of them.
func settingsNavLine(w *gui.Window, c *look.Colors, id, title string, on, focused bool, do func()) gui.View {
	ink, bg, border, state := c.Fg, c.Surface, c.Surface, gui.AccessStateNone
	if on {
		ink, bg, state = c.Link, c.Hover, gui.AccessStateSelected
		if border = bg; focused {
			border = c.Accent
		}
	}
	size := look.TextBody.Set()
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: look.SettingNavRow.Px(), Color: bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Padding: gui.PadVH(0, look.SettingNavPadX.Px()),
		VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand}, A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: title},
		Content: []gui.View{look.Text(look.Cut(w, title, size, false, look.SettingNavWidth.Px()-2*look.SettingNavPadX.Px()-2), ink, size)},
		OnClick: func(ctx gui.EventCtx) {
			do()
			ctx.Consume()
		},
	})
}

// settingsBody is what is on a page.
func settingsBody(content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.PadAll(look.SettingPad), Spacing: look.SettingGap.Gap(), SizeBorder: gui.NoBorder, Content: content})
}

// aboutPage is what there is to know about a page.
func (a *App) aboutPage() string {
	switch {
	case a.prefs.page == prefs.Keys:
		return "Choose a key, then press the ones that you want. Those in lists, texts, logs and terminals stay as they are: the help has them."
	case a.prefs.page == prefs.Columns:
		return "Kept as you change the columns in a list. For a cluster those that it has of its own."
	case a.prefs.page == prefs.Filters:
		return "In a list, Alt+F has them."
	case a.prefs.page == prefs.General:
		about := "What you change here holds in this client, over the config.json of the desktop app, which stays as it is."
		if a.svc.LogFile != "" {
			about += " The log, for a bug report, is in " + a.svc.LogFile + ". It names your clusters, namespaces and objects."
		}
		if why := a.w.CPURenderer(); why != nil {
			_, err := os.Stat("/etc/NIXOS")
			about += " " + aboutCPU(*why, err == nil)
		}
		return about
	case a.prefs.Of != "":
		return "For this cluster only, instead of what is set for all."
	}
	return ""
}

// settingLines are what the page shows, or, while something is searched for, what
// is found on all pages.
func (a *App) settingLines(w *gui.Window, c *look.Colors) []setLine {
	m := &a.prefs
	var out []setLine
	for _, l := range m.Lines(m.page) {
		out = append(out, a.settingLine(w, c, m.Model, l))
	}
	if f := a.schemaForm(); f != nil && f.Schema != nil {
		for _, l := range f.Lines(m.page) {
			line := a.settingLine(w, c, f.Model, l)
			line.from, line.actions = "", nil
			out = append(out, line)
		}
	}
	for _, p := range []struct {
		page  string
		lines func(*gui.Window, *look.Colors) []setLine
	}{{prefs.Components, a.componentLines}, {prefs.Columns, a.columnLines}, {prefs.Filters, a.filterLines}, {prefs.Keys, a.keyLines}, {ofPlugin, a.pluginLines}} {
		if m.Query == "" && m.page != p.page || m.Of != "" && (p.page == prefs.Keys || p.page == prefs.Components) {
			continue
		}
		for _, l := range p.lines(w, c) {
			if prefs.Finds(m.Query, p.page, l.title, l.help, l.words) {
				out = append(out, l)
			}
		}
	}
	return out
}

func (a *App) settingLine(w *gui.Window, c *look.Colors, m *prefs.Model, l prefs.Line) setLine {
	s := l.Setting
	out := setLine{id: s.ID(), title: s.Title, help: s.Help, from: l.From, wrong: l.Wrong, locked: l.Locked}
	if m.Query != "" {
		out.title = s.Page + ": " + s.Title
	}
	if s.Path == "readOnly" {
		if !a.b.AllowsWrites() {
			out.help += " This client was started read-only: every cluster is, whatever is set."
		} else if m.Of != "" && a.b.ReadOnly(m.Of) && !a.b.Settings(m.Of).ReadOnly {
			out.locked = "It is read-only all the same: settings that are kept for its name, and apply to no context yet, say so. The list of clusters has them"
		}
	}
	if s.Path == "insecureSkipTLSVerify" {
		if kc, ok := a.sh.Snapshot().Context(m.Of); ok && kc.Unverified == cluster.UnverifiedByKubeconfig {
			out.locked = "Its kubeconfig says not to check it (insecure-skip-tls-verify), whatever is set here"
		}
	}
	switch {
	case s.Choices != nil:
		out.first = setID + s.ID() + ":" + l.Choices[max(l.On, 0)].Label
		choice := func(i int, label, help string) {
			off := ""
			if l.Locked != "" && i != l.On {
				off = l.Locked
			}
			out.content = append(out.content, look.Button{ID: setID + s.ID() + ":" + label, Label: label, Says: s.Title + ": " + label, On: i == l.On, Off: off, Do: func(*gui.Window) {
				if err := m.Choose(s, i); err != nil {
					a.sh.Say(err.Error())
				}
			}}.View(c))
			if i == l.On && help != "" {
				out.help = strings.TrimSpace(out.help + " " + label + ": " + help + ".")
			}
		}
		if l.Else != "" {
			choice(-1, "As for all ("+l.Else+")", "")
		}
		for i, ch := range s.Choices {
			choice(i, ch.Label, ch.Help)
		}
	case s.Pick:
		out.first = setID + s.ID()
		label := "Choose a cluster"
		if kc, ok := a.sh.Snapshot().Context(cluster.ContextID(l.Text)); ok {
			label = kc.DisplayName
		} else if l.Text != "" {
			label = "A cluster that is not there now"
		}
		out.content = append(out.content, look.Button{ID: setID + s.ID(), Label: label + "  ▾", Says: s.Title + ": " + label, Do: func(w *gui.Window) {
			var all []shell.Command
			for _, kc := range a.sh.Snapshot().Contexts {
				all = append(all, shell.Command{Title: kc.DisplayName, Detail: kc.Cluster, Do: func() { m.Type(s, string(kc.ID)) }})
			}
			p := a.sh.OpenChoice(all)
			p.Says = s.Title
			a.openOverlay(w, overlay{kind: overPalette, palette: p})
		}}.View(c))
	default:
		out.first = setID + "field-" + s.ID()
		out.content = a.settingField(w, c, m, l)
	}
	if l.Back != "" {
		out.actions = append(out.actions, look.Button{ID: setID + "back-" + s.ID(), Label: "As in config.json (" + look.Cut(w, l.Back, look.ButtonText.Set(), false, look.Px(160)) + ")", Says: s.Title + ": as in config.json, " + l.Back, Do: func(w *gui.Window) {
			m.Reset(s)
			a.settingGone(w)
		}})
	}
	return out
}

// settingGone gives the keyboard to the page after the button that had it did
// what it was for.
func (a *App) settingGone(w *gui.Window) {
	if a.home = true; !a.prefs.narrow(w) && a.prefs.Query == "" {
		a.home = false
		w.SetFocus(setNav)
	}
}

// settingField is a line to type into, with buttons for a number and colours to
// choose from.
func (a *App) settingField(w *gui.Window, c *look.Colors, m *prefs.Model, l prefs.Line) []gui.View {
	s := l.Setting
	id := setID + "field-" + s.ID()
	hint := cmp.Or(s.Hint, "Nothing")
	if l.Else != "" && l.Else != "nothing" {
		hint = "As for all: " + l.Else
	}
	width := look.Px(340)
	if s.Step != 0 || s.Swatches != nil {
		width = look.Px(160)
	}
	window, _ := w.WindowSize()
	out := []gui.View{gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: min(width, float32(window)-2*look.SettingPad.Px()-look.BarSize.Px()), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{a.named(id, s.Title, hint, l.Text, l.Wrong, func(t string) { m.Type(s, t) }, func(w *gui.Window) { m.Left(s.ID()) }, func(k gui.KeyCode, w *gui.Window) bool {
			switch {
			case k == gui.KeyUp && s.Step != 0:
				m.Step(s, 1)
			case k == gui.KeyDown && s.Step != 0:
				m.Step(s, -1)
			default:
				return false
			}
			return true
		})},
	})}
	if s.Step != 0 {
		out = append(out,
			look.Button{ID: id + ":less", Label: "−", Says: s.Title + ": less", Do: func(*gui.Window) { m.Step(s, -1) }}.View(c),
			look.Button{ID: id + ":more", Label: "+", Says: s.Title + ": more", Do: func(*gui.Window) { m.Step(s, 1) }}.View(c))
	}
	for _, color := range s.Swatches {
		out = append(out, a.swatch(c, id+":"+color, s.Title+": "+color, color, strings.EqualFold(l.Text, color), func() { m.Type(s, color) }))
	}
	if s.Swatches != nil && l.Text != "" {
		out = append(out, look.Button{ID: id + ":none", Label: "Klados’ own", Says: s.Title + ": klados’ own", Do: func(*gui.Window) { m.Type(s, "") }}.View(c))
	}
	return out
}

// named is input for a field whose name is over it.
func (a *App) named(id, says, hint, value, wrong string, typed func(string), enter func(*gui.Window), key func(gui.KeyCode, *gui.Window) bool) gui.View {
	c := look.Current()
	cfg := look.Field(c, false)
	if wrong != "" {
		cfg.Colors.Border = c.Bad
	}
	cfg.ID, cfg.Text, cfg.Placeholder, cfg.Sizing, cfg.NoMinWidthFloor = id, value, hint, gui.FillFit, true
	cfg.A11YCfg = gui.A11YCfg{A11YLabel: says, A11YDescription: wrong}
	cfg.OnTextChanged = func(t string, ctx gui.EventCtx) {
		typed(t)
		ctx.Window.InvalidateLayout()
	}
	cfg.OnEnter = func(ctx gui.EventCtx) {
		enter(ctx.Window)
		ctx.Consume()
		ctx.Window.InvalidateLayout()
	}
	cfg.OnKeyDown = func(ctx gui.EventCtx) {
		if ctx.Event.Modifiers == 0 && key(ctx.Event.KeyCode, ctx.Window) {
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		}
	}
	return gui.Input(cfg)
}

func (a *App) swatch(c *look.Colors, id, says, color string, on bool, do func()) gui.View {
	fill, _ := gui.ColorFromHexString(color)
	border, state := fill, gui.AccessStateNone
	if on {
		border, state = c.Fg, gui.AccessStateSelected
	}
	size := look.Px(32)
	return gui.Button(gui.ButtonCfg{
		ID: id, Sizing: gui.FixedFixed, Width: size, Height: size, Radius: gui.RadiusPx(size / 2), SizeBorder: gui.BorderPx(look.Px(2)), A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says},
		Colors: gui.ColorSet{Base: fill, Hover: fill, Click: fill, Focus: fill, Border: border, BorderFocus: c.Accent},
		OnClick: func(ctx gui.EventCtx) {
			do()
			ctx.Consume()
		},
	})
}

// settingViews are the settings of a page, and closer to each other those that take a line
// each. show is the ID of what is to come into view.
func settingViews(c *look.Colors, lines []setLine, show *string) (out []gui.View) {
	var short []gui.View
	together := func() {
		if short != nil {
			out = append(out, gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, Content: short}))
		}
		short = nil
	}
	for _, l := range lines {
		if l.beside {
			short = append(short, settingView(c, l, show))
			continue
		}
		together()
		out = append(out, settingView(c, l, show))
	}
	together()
	return out
}

func settingView(c *look.Colors, l setLine, show *string) gui.View {
	small := look.TextSmall.Set()
	from, content := l.from, []gui.View{wrappedStrong(l.title, c.Fg, look.SettingTitle.Set())}
	if l.help != "" {
		content = append(content, wrapped(l.help, c.Muted, small))
	}
	line := func(content []gui.View) gui.View {
		return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: content})
	}
	if l.beside {
		for _, b := range l.actions {
			l.content = append([]gui.View{b.View(c)}, l.content...)
		}
		if l.from != "" {
			content = append(content, look.Small(l.from, c.Muted))
		}
		content = []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: append([]gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXXS.Gap(), SizeBorder: gui.NoBorder, Content: content,
		})}, l.content...)})}
		l.content, l.actions, l.from = nil, nil, ""
	}
	if len(l.content) > 0 {
		content = append(content, line(l.content))
	}
	if l.wrong != "" {
		content = append(content, live(setID+"wrong-"+l.id, l.wrong, c.Bad))
	}
	if l.locked != "" {
		content = append(content, live(setID+"locked-"+l.id, l.locked, c.Warn))
	}
	foot := []gui.View{}
	if l.from != "" {
		foot = append(foot, look.Small(l.from, c.Muted))
	}
	for _, b := range l.actions {
		foot = append(foot, b.View(c))
	}
	if len(foot) > 0 {
		content = append(content, line(foot))
	}
	return gui.Column(gui.ContainerCfg{
		ID: setID + "line-" + l.id, AmendLayout: comesIntoView(show), Sizing: gui.FillFit, MaxWidth: look.SettingWidth.Px(), Color: c.Bg, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Padding: gui.PaddingNone, Spacing: look.SettingPartGap.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: l.title, A11YDescription: from}, Content: content,
	})
}
