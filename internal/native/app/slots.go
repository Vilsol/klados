package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// slotPanel is a template of a plugin that is open in a slot of the window. It
// is evaluated while it is drawn, or looked at by what stands for it.
type slotPanel struct {
	opened
	e     plugins.Entry
	id    string
	end   context.CancelFunc
	frame int // the one that it was looked at last in
	// then runs once, when it is known what the template says; nil for nobody
	// waiting.
	then func()
	// in: the banner has its place above the rows, of this height.
	in     bool
	height float32
}

// added is what plugins have open in the window.
type added struct {
	header, status, banners, menu, commands, badges, page, cards, fields, acts, settings slots
	shown                                                                                []*slotPanel // all of them
	// tended have no place any more, and something under way.
	tended []*slotPanel
	away   map[string]bool // the banners that the user put away
	again  time.Time       // when a frame is on its way (lookAgain)
	// sideOpen are the groups in the sidebar whose entries were in sight.
	sideOpen map[string]bool
	was      cluster.ConnectionStatus // of the cluster on screen
	// ups counts how often the cluster on screen came up, and frames those that
	// were drawn.
	ups, frames int
}

// slots are the open templates of one place, in their order.
type slots struct {
	of   any // what they are about, with the ctx that they end with: another one begins anew
	list []*slotPanel
}

// about is what the panels of a place are about.
type about struct {
	scope  context.Context
	object shell.ObjectID // the zero one for none
	kind   string         // of a slot that is about a kind
	params string
}

// slotsIn makes s the open templates of entries, and drops those of others.
func (a *App) slotsIn(s *slots, place string, entries []plugins.Entry, of about) []*slotPanel {
	if s.of != any(of) {
		a.drop(s)
		s.of = of
	}
	s.list = slices.DeleteFunc(s.list, func(p *slotPanel) bool {
		gone := !slices.ContainsFunc(entries, func(e plugins.Entry) bool { return e.Key() == p.e.Key() })
		if gone {
			p.close()
		}
		return gone
	})
	out := make([]*slotPanel, len(entries))
	for i, e := range entries {
		at := slices.IndexFunc(s.list, func(p *slotPanel) bool { return p.e.Key() == e.Key() })
		if at < 0 {
			at = len(s.list)
			s.list = append(s.list, a.openSlot(place, e, of))
		}
		out[i] = s.list[at]
		out[i].e = e
	}
	return out
}

// drop closes them, but for those with something under way: that is asked and
// told about to its end.
func (a *App) drop(s *slots) {
	for _, p := range s.list {
		if p.p.Busy() && a.plugins.Has(p.e) && p.ctx.Err() == nil {
			a.added.tended = append(a.added.tended, p)
		} else {
			p.close()
		}
	}
	s.list = nil
}

func (a *App) openSlot(place string, e plugins.Entry, of about) *slotPanel {
	ctx, end := context.WithCancel(of.scope)
	p := &slotPanel{e: e, id: place + ":" + strings.ReplaceAll(e.Plugin+"."+e.ID, ":", "-"), end: end}
	at := a.sh.Place()
	p.opened = opened{a: a, ctx: ctx, about: of.object, off: p.locked, req: realtime.PanelRequest{Plugin: e.Plugin, Slot: e.Slot.Slot, TemplateID: e.ID, Context: string(at.Context)}}
	if p.ofNoCluster() {
		p.req.Context = ""
	}
	if o := of.object; o != (shell.ObjectID{}) {
		p.req.Target = &realtime.PanelTarget{GVR: o.GVR, Namespace: o.Namespace, Name: o.Name}
	} else if of.kind != "" {
		p.req.Target = &realtime.PanelTarget{GVR: of.kind}
		p.about = shell.ObjectID{GVR: of.kind}
	}
	if of.params != "" {
		p.req.Params = []byte(of.params)
	}
	p.place = p.site()
	p.draws(p.id, p.tools(), panelview.Scope{Kind: e.Key(), Object: string(at.Context) + "/" + of.object.Namespace + "/" + of.object.Name})
	p.p.Tend(a.w)
	a.added.shown = append(a.added.shown, p)
	return p
}

// ofNoCluster: it is about the settings of the plugin.
func (p *slotPanel) ofNoCluster() bool { return p.e.Slot.Slot == plugins.Settings }

func (p *slotPanel) locked() string {
	if p.ofNoCluster() {
		return ""
	}
	return p.a.sh.ReadOnly()
}

func (p *slotPanel) close() {
	p.guarded(func() { p.p.Close() })
	p.end()
	p.a.added.shown = slices.DeleteFunc(p.a.added.shown, func(o *slotPanel) bool { return o == p })
}

// up says whether there is a connection to ask through.
func (a *App) up() bool {
	snap := a.sh.Snapshot()
	kc, ok := snap.Context(snap.Active)
	return ok && shell.ConnectionOf(kc).Up
}

// looks has the template evaluated: somebody sees it, or what stands for it.
func (p *slotPanel) looks() {
	if p.frame = p.a.added.frames; !p.a.up() && !p.ofNoCluster() {
		return
	}
	p.look(true)
}

// model is what it shows, nil for nothing: not yet, or its when is false.
func (p *slotPanel) model() (m *panelview.Model) {
	if len(p.state.Model) > 0 && p.state.Ended == nil {
		p.guarded(func() { m = p.p.Model() })
	}
	return m
}

// label is what it is called now.
func (p *slotPanel) label() string {
	label := p.e.Label
	if m := p.model(); m != nil {
		switch {
		case m.Action != nil:
			label = m.Action.Label
		case m.Entry != nil:
			label = m.Entry.Label
		case m.Label != nil:
			label = *m.Label
		}
	}
	if label == "" {
		label = p.e.ID
	}
	return panelview.Head(panelview.Plain(label), 100)
}

// trouble is why it shows nothing though it should, "" for no trouble.
func (p *slotPanel) trouble() string {
	switch {
	case p.state.Ended != nil:
		return p.state.Ended.Error()
	case p.broken != nil:
		return "This view cannot be read: " + p.broken.Error()
	case p.state.Status == realtime.PanelError:
		return p.state.Message
	}
	return ""
}

// guarded runs what draws or reads the template, whose panic takes down that and
// nothing else.
func (p *slotPanel) guarded(what func()) {
	defer func() {
		if r := recover(); r != nil {
			if p.broken == nil {
				caught.Log(p.a.ctx, "drawing "+p.e.ID+" of the plugin "+p.e.Plugin+" at "+p.e.Slot.Slot, r)
			}
			p.broken = errors.New("klados could not draw it")
		}
	}()
	what()
}

// drawn is a view of the template, or why there is none.
func (p *slotPanel) drawn(w *gui.Window, c *look.Colors, view func() gui.View) (out gui.View) {
	if p.trouble() == "" {
		p.guarded(func() { out = view() })
	}
	if why := p.trouble(); why != "" {
		return look.Tip(w, p.id+":why", why, wrapped("! "+why, c.Tones[toneBad].Text, look.TextSmall.Set()))
	}
	return out
}

// here is what the slots of the cluster on screen are about.
func (a *App) here() about { return about{scope: a.sh.Snapshot().Scope} }

// settleSlots rests what nobody looked at in this frame, and has the questions of
// actions come that are run from elsewhere.
func (a *App) settleSlots(w *gui.Window) {
	for _, p := range slices.Clone(a.added.shown) {
		p.guarded(func() {
			if p.then != nil {
				p.looks()
				if then := p.then; p.settled() {
					p.then = nil
					then()
				}
			}
			if p.frame != a.added.frames {
				p.look(false)
				p.p.Rest()
			}
			p.p.Tend(w)
		})
	}
	a.added.tended = slices.DeleteFunc(a.added.tended, func(p *slotPanel) bool {
		over := p.then == nil && !p.p.Busy() || !a.plugins.Has(p.e) || p.ctx.Err() != nil
		if over {
			p.close()
		}
		return over
	})
}

// slotsChanged takes in that the plugins, or the connection, are others now:
// what a plugin had goes with it, also where nobody looks.
func (a *App) slotsChanged() {
	snap := a.sh.Snapshot()
	// Also from connecting to connected: what was asked too early ended.
	if kc, _ := snap.Context(snap.Active); kc.Status != a.added.was {
		if a.added.was = kc.Status; shell.ConnectionOf(kc).Up {
			a.added.ups++
		}
	}
	for _, p := range slices.Clone(a.added.shown) {
		if !a.plugins.Has(p.e) || p.ctx.Err() != nil {
			p.close()
		}
	}
	for _, s := range []*slots{&a.added.header, &a.added.status, &a.added.banners, &a.added.menu, &a.added.commands, &a.added.badges, &a.added.page, &a.added.cards, &a.added.fields, &a.added.acts, &a.added.settings} {
		s.list = slices.DeleteFunc(s.list, func(p *slotPanel) bool { return !slices.Contains(a.added.shown, p) })
	}
}

// markOf is klados' word on whose something is, which nothing beside it can push
// out of sight. A screen reader is told by what it stands at (plugins.Mark): the
// toolkit has no name for this kind of text.
func markOf(c *look.Colors) gui.View {
	style := gui.CurrentTheme().TextStyleIconSmall
	style.Color, style.Size = c.Muted, look.Size(look.IconMedium.Set())
	return gui.RTF(gui.RTFCfg{Mode: gui.TextModeSingleLine, RichText: gui.RichText{Runs: []gui.RichTextRun{gui.RichRun(gui.IconPlug, style)}}})
}

// widgets are the values of plugins in the header or the status bar, each on one
// line, as far as there is room.
func (a *App) widgets(w *gui.Window, c *look.Colors, s *slots, slot string, room float32) []gui.View {
	entries := a.plugins.In(slot, "")
	if a.sh.Place().Context == "" || len(entries) == 0 {
		a.drop(s)
		return nil
	}
	most, least, between := look.Px(224), look.Px(70), look.SpaceM.Px()
	pad, gap := look.SpaceS, look.SpaceS
	var out []gui.View
	for i, p := range a.slotsIn(s, slot, entries, a.here()) {
		width := min(room/float32(len(entries)-i)-between, most)
		if width < least {
			break
		}
		p.looks()
		if p.model() == nil && p.trouble() == "" {
			continue
		}
		value := p.drawn(w, c, func() gui.View {
			p.p.Width = width - 2*pad.Px() - iconRoom(look.IconMedium) - gap.Px()
			return p.p.Inline(w)
		})
		if why := p.trouble(); why != "" {
			value = look.Tip(w, p.id+":why", why, look.Strong("!", c.Tones[toneBad].Text, look.TextSmall.Set()))
		}
		out = append(out, gui.Row(bareRow(gui.ContainerCfg{
			ID: p.id + "-widget", Sizing: gui.FitFixed, MaxWidth: width, Height: look.Px(24), Padding: gui.PadVH(0, pad.Px()), Spacing: gap.Gap(), VAlign: gui.VAlignMiddle, Clip: true,
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.label(), A11YDescription: strings.TrimSuffix(plugins.Mark(p.e.Plugin)+". "+p.trouble(), ". ")}, Content: []gui.View{markOf(c), value},
		})))
		room -= width + between
	}
	return out
}

// bannersOver stand above the list of a kind, until the user puts them away. One
// that comes or goes moves the rows, which waits while somebody aims at them.
func (a *App) bannersOver(w *gui.Window, c *look.Colors, gvr string, width float32) []gui.View {
	entries := slices.DeleteFunc(a.plugins.In(plugins.ListBanner, gvr), func(e plugins.Entry) bool { return a.added.away[string(a.sh.Place().Context)+" "+e.Key()] })
	of := a.here()
	of.kind = gvr
	var out []gui.View
	for _, p := range a.slotsIn(&a.added.banners, "banner", entries, of) {
		p.looks()
		m := p.model()
		filled := m != nil && len(m.Blocks) > 0 || p.trouble() != ""
		if filled != p.in {
			if a.list.Aimed(w, a.now()) {
				a.lookAgain(w, list.AimTime)
			} else {
				p.in = filled
			}
		}
		if !p.in {
			continue
		}
		if !filled {
			out = append(out, gui.Row(bareRow(gui.ContainerCfg{ID: p.id + "-room", Sizing: gui.FillFixed, Height: p.height, Color: c.Surface})))
			continue
		}
		key := string(a.sh.Place().Context) + " " + p.e.Key()
		away := look.Button{ID: p.id + "-away", Label: "×", Says: "Put away " + p.label(), Bare: true, Do: func(*gui.Window) { a.added.away[key] = true; a.home = true }}
		body := p.drawn(w, c, func() gui.View {
			p.p.Width, p.p.High = width-2*look.StripPadX.Px()-iconRoom(look.IconMedium)-away.Width(w)-2*look.SpaceM.Px(), look.Px(100)
			return p.p.View(w)
		})
		out = append(out, gui.Row(gui.ContainerCfg{
			ID: p.id + "-strip", Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.StripPadY, look.StripPadX), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle,
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.label(), A11YDescription: plugins.Mark(p.e.Plugin)},
			AmendLayout: func(ctx gui.EventCtx) { p.height = ctx.Layout.Shape.Height }, Content: []gui.View{
				markOf(c),
				gui.Column(bareRow(gui.ContainerCfg{ID: p.id + "-body", Sizing: gui.FillFit, MaxHeight: look.Px(112), Scrollable: true, Content: []gui.View{body}})),
				away.View(c),
			},
		}))
	}
	return out
}

// columnsOf says that a plugin chose the columns of a list.
func (a *App) columnsOf(c *look.Colors, l *shell.List) []gui.View {
	of := l.ColumnsOf()
	if of == "" {
		return nil
	}
	return []gui.View{gui.Row(bareRow(gui.ContainerCfg{
		ID: "list:columns-of", Sizing: gui.FitFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "The plugin " + of + " chose the columns"},
		Content: []gui.View{markOf(c), look.Small("Columns by "+of, c.Muted), look.Button{ID: "list:own-columns", Label: "Show klados' own", Bare: true, Do: func(w *gui.Window) {
			a.b.UseKladosColumns(l.GVR, true)
			a.list.Focus(w)
		}}.View(c)},
	}))}
}

// lookAgain draws another frame after a while.
func (a *App) lookAgain(w *gui.Window, after time.Duration) {
	at := time.Now().Add(after)
	if soon := a.added.again; soon.After(time.Now()) && soon.Before(at) {
		return
	}
	a.added.again = at
	look.After(w)(after, w.InvalidateLayout)
}

// pluginTabs puts the tabs of plugins among a kind's own, whose orders are 100,
// 200 and so on, and which come first at the same order.
func (a *App) pluginTabs(p *page, own []detail.Tab) []detail.Tab {
	entries := a.plugins.In(plugins.DetailTab, p.o.ID.GVR)
	if len(entries) == 0 && len(p.open) == 0 {
		return own
	}
	var out []detail.Tab
	known := map[string]bool{}
	put := func(e plugins.Entry) {
		t := detail.Tab{ID: e.Plugin + "/" + e.ID, Label: panelview.Head(panelview.Plain(e.Label), 60), Plugin: e.Plugin, Template: e.ID, Depends: e.Depends}
		known[t.ID] = true
		if e.Depends {
			open, _ := p.open[t.ID].(*panelTab)
			if open == nil {
				open = a.openPanel(p, t)
				open.news = func() { a.showPage(a.w) }
				p.open[t.ID] = open
			}
			open.look(true)
			if len(open.state.Model) == 0 || open.state.Ended != nil {
				return
			}
			if m := open.p.Model(); m != nil && panelview.Or(m.Label, "") != "" {
				t.Label = panelview.Head(panelview.Plain(*m.Label), 60)
			}
			if t.Label == "" {
				t.Label = e.ID
			}
		}
		out = append(out, t)
	}
	for i, t := range own {
		for len(entries) > 0 && entries[0].Order < (i+1)*100 {
			put(entries[0])
			entries = entries[1:]
		}
		out = append(out, t)
	}
	for _, e := range entries {
		put(e)
	}
	for id, t := range p.open {
		if t, ok := t.(*panelTab); ok && t.tab.Template != "" && !known[id] {
			t.close()
			delete(p.open, id)
		}
	}
	return out
}

// fieldsOf are the overview fields of plugins, below what klados says of the
// object.
func (a *App) fieldsOf(w *gui.Window, c *look.Colors, o *shell.Object, width float32) []gui.View {
	entries := a.plugins.In(plugins.OverviewField, o.ID.GVR)
	var rows []gui.View
	for _, p := range a.slotsIn(&a.added.fields, "field", entries, about{scope: o.Ctx, object: o.ID}) {
		p.looks()
		if p.state.Status == realtime.PanelLive && len(p.state.Model) == 0 {
			continue // its when is false
		}
		names, gap := look.Px(150), look.SpaceM
		value := p.drawn(w, c, func() gui.View {
			if p.model() == nil {
				return look.Small("…", c.Muted)
			}
			p.p.Width = width - names - gap.Px()
			return p.p.View(w)
		})
		rows = append(rows, gui.Row(bareRow(gui.ContainerCfg{
			ID: p.id + "-field", Sizing: gui.FillFit, Spacing: gap.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.label(), A11YDescription: plugins.Mark(p.e.Plugin)}, Content: []gui.View{
				gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: names, Spacing: look.SpaceXS.Gap(), VAlign: gui.VAlignMiddle, Clip: true, Content: []gui.View{markOf(c), look.Small(look.Cut(w, p.label(), look.TextSmall.Set(), false, names-iconRoom(look.IconMedium)-look.SpaceXS.Px()), c.Muted)}})),
				value,
			},
		})))
	}
	if len(rows) == 0 {
		return nil
	}
	return append([]gui.View{look.Strong("From plugins", c.Fg, look.TextBody.Set())}, rows...)
}

// pluginActs are the actions of plugins on the open object.
func (a *App) pluginActs(o *shell.Object) []*slotPanel {
	list := a.slotsIn(&a.added.acts, "act", a.plugins.In(plugins.ObjectAction, o.ID.GVR), about{scope: o.Ctx, object: o.ID})
	for _, p := range list {
		p.looks()
	}
	return list
}

// offered is an action of a slot that has a panel, for a menu or a bar.
type offered struct {
	p     *slotPanel
	act   *model.Action // nil while it is not known
	label string
	off   string
	hint  string
}

func (p *slotPanel) offers() (out []offered) {
	p.guarded(func() { out = p.offer() })
	return out
}

func (p *slotPanel) offer() (out []offered) {
	m := p.model()
	add := func(act *model.Action) {
		out = append(out, offered{p: p, act: act, label: panelview.Head(panelview.Plain(act.Label), 80), off: p.p.Off(act), hint: panelview.ChangesAtOnce(act)})
	}
	switch {
	case p.trouble() != "":
		out = append(out, offered{p: p, label: p.label(), off: p.trouble()})
	case m == nil && p.state.Status == realtime.PanelLive: // its when is false
	case m == nil:
		if !p.e.Depends {
			out = append(out, offered{p: p, label: p.label(), off: "Not known yet"})
		}
	case m.Action != nil:
		add(m.Action)
	default:
		for i := range m.Actions {
			add(&m.Actions[i])
		}
	}
	return out
}

func (o offered) says() string {
	return strings.Join(slices.DeleteFunc([]string{plugins.Mark(o.p.e.Plugin), o.off, o.hint}, func(s string) bool { return s == "" }), ". ")
}

// menuItems are what plugins offer for a row, the last ones of its menu.
func (a *App) menuItems(row realtime.ObjectKey) []gui.MenuItemCfg {
	l := a.sh.List()
	of := a.here()
	of.object = shell.ObjectID{GVR: l.GVR, Namespace: row.Namespace, Name: row.Name}
	entries := a.plugins.In(plugins.ContextMenu, l.GVR)
	slices.SortStableFunc(entries, func(x, y plugins.Entry) int { return strings.Compare(x.Group, y.Group) })
	var items []gui.MenuItemCfg
	group := ""
	for _, p := range a.slotsIn(&a.added.menu, "menu", entries, of) {
		p.looks()
		for _, o := range p.offers() {
			if len(items) == 0 || p.e.Group != group {
				items = append(items, gui.MenuSeparator())
			}
			group = p.e.Group
			text := o.label + "   (plugin " + p.e.Plugin + ")"
			if o.off != "" {
				items = append(items, gui.MenuSubtitle(text+": "+panelview.Head(o.off, 80)))
				continue
			}
			if o.hint != "" {
				text += ": " + strings.ToLower(o.hint[:1]) + o.hint[1:]
			}
			items = append(items, gui.MenuItemText(o.item(), text))
		}
	}
	return items
}

const menuOfPlugin = "plugin "

// item is its ID in a menu, which may not have a colon.
func (o offered) item() string {
	return menuOfPlugin + strings.ReplaceAll(o.p.id+" "+string(o.act.K), ":", " ")
}

// onPluginItem runs what was chosen of menuItems.
func (a *App) onPluginItem(w *gui.Window, what string) bool {
	if !strings.HasPrefix(what, menuOfPlugin) {
		return false
	}
	for _, p := range a.added.menu.list {
		for _, o := range p.offers() {
			if o.act != nil && what == o.item() {
				p.p.Run(w, o.act)
			}
		}
	}
	return true
}

// pluginPlace is what stands in the place of the list: the page of a plugin, that
// of all of them, or klados' own of the cluster, which has cards of plugins.
func (a *App) pluginPlace(w *gui.Window, c *look.Colors, width float32) gui.View {
	at := a.sh.Place().Plugin
	if at == shell.ManagePlugins {
		return a.pluginsPage(w, c, width)
	}
	own := at == shell.ClusterOverview
	if instead, ok := a.instead(); ok {
		return a.pageView(instead, c)
	}
	e, ok := a.plugins.Find(at.Plugin, plugins.Page, at.ID)
	if !ok {
		a.drop(&a.added.page)
		title, text := "This page is not there", "The plugin "+at.Plugin+" is not installed."
		if p, known := a.plugins.Plugin(at.Plugin); known {
			text = "The plugin " + at.Plugin + " does not have it."
			if p.Status != "active" {
				text = "The plugin " + at.Plugin + " does not run now."
			}
		}
		return message(pageID, title+". "+text, false, c, look.Strong(title, c.Fg, look.TextTitle.Set()), para(text+" It appears here as soon as that changes.", c.Muted), look.Button{ID: "page:plugins", Label: "Manage plugins", Do: a.openPlugins}.View(c))
	}
	of := a.here()
	of.params = at.Params
	p := a.slotsIn(&a.added.page, "plugin", []plugins.Entry{e}, of)[0]
	p.looks()
	title, says, whose := p.label(), "Page "+p.label(), plugins.Mark(e.Plugin)
	inside, source := width-2*look.PagePad.Px(), "Plugin "+e.Plugin
	room := inside
	if own {
		says, whose, source = "Overview of cluster "+title, "", ""
	} else {
		room -= look.Width(w, source) + iconRoom(look.IconMedium) + 3*look.SpaceS.Px()
	}
	content := []gui.View{pageTitle(w, c, title, source, max(room, look.Px(100)))}
	if why := p.trouble(); why != "" {
		content = append(content, note(p.id+"-note", why, toneBad, c, look.Button{ID: p.id + "-again", Label: "Try again", Do: func(*gui.Window) { p.again() }}.View(c)))
	}
	_, height := w.WindowSize()
	switch {
	case p.model() != nil:
		content = append(content, p.drawn(w, c, func() gui.View {
			p.p.Width, p.p.High = inside, max(float32(height)-look.Px(250), look.Px(200))
			return p.p.View(w)
		}))
	case !a.up():
		content = append(content, wrapped("The cluster is not connected.", c.Muted, look.TextBody.Set()))
	case p.state.Status == realtime.PanelLive:
		content = append(content, wrapped("The plugin has nothing to show here.", c.Muted, look.TextBody.Set()))
	case p.trouble() == "":
		content = append(content, wrapped("Loading…", c.Muted, look.TextBody.Set()))
	}
	if own {
		content = append(content, a.cards(w, c, inside)...)
	}
	return pageBody(c, a.pluginFocus(), gui.A11YCfg{A11YLabel: says, A11YDescription: whose}, content)
}

// pageTitle is the line with the title of a page, and whose it is, "" for klados'.
func pageTitle(w *gui.Window, c *look.Colors, title, of string, room float32) gui.View {
	size := look.PageText.Set()
	head := []gui.View{look.Strong(look.Cut(w, title, size, true, room), c.Fg, size)}
	if of != "" {
		head = append(head, look.Gap(), markOf(c), look.Small(of, c.Muted))
	}
	return gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Content: head}))
}

// cards are those of plugins below the overview of the cluster, side by side as
// far as there is room.
func (a *App) cards(w *gui.Window, c *look.Colors, width float32) []gui.View {
	least, gap := look.Px(352), look.CardGap.Px()
	n := max(int((width+gap)/(least+gap)), 1)
	each := (width - float32(n-1)*gap) / float32(n)
	var rows, row []gui.View
	flush := func() {
		if len(row) > 0 {
			rows = append(rows, gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.CardGap.Gap(), Content: row})))
		}
		row = nil
	}
	for _, p := range a.slotsIn(&a.added.cards, "card", a.plugins.In(plugins.OverviewCard, ""), a.here()) {
		p.looks()
		if m := p.model(); (m == nil || len(m.Blocks) == 0) && p.trouble() == "" {
			continue
		}
		inside := each - 2*look.CardPad.Px() - 2*look.CardBorder.Set()
		body := p.drawn(w, c, func() gui.View {
			p.p.Width, p.p.High = inside, look.Px(300)
			return p.p.View(w)
		})
		size, whose := look.CardTitle.Set(), look.Cut(w, "Plugin "+p.e.Plugin, look.TextSmall.Set(), false, look.Px(140))
		room := max(inside-look.Width(w, whose)-iconRoom(look.IconMedium)-3*look.SpaceS.Px(), look.Px(60))
		row = append(row, gui.Column(gui.ContainerCfg{
			ID: p.id + "-card", Sizing: gui.FixedFit, Width: each, Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.CardBorder.Border(), Radius: look.CardRadius.Radius(), Padding: look.PadAll(look.CardPad), Spacing: look.CardGap.Gap(),
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.label(), A11YDescription: plugins.Mark(p.e.Plugin)}, Content: []gui.View{
				gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Content: []gui.View{
					look.Strong(look.Cut(w, p.label(), size, true, room), c.Fg, size), look.Gap(), markOf(c), look.Small(whose, c.Muted),
				}})),
				gui.Column(bareRow(gui.ContainerCfg{ID: p.id + "-body", Sizing: gui.FillFit, MaxHeight: look.Px(384), Scrollable: true, Content: []gui.View{body}})),
			},
		}))
		if len(row) == n {
			flush()
		}
	}
	flush()
	return rows
}

func (a *App) pluginFocus() string {
	at := a.sh.Place().Plugin
	if at == shell.ManagePlugins {
		return pluginsID
	}
	if instead, ok := a.instead(); ok {
		if instead.Connect != "" {
			return pageButton
		}
		return pageID
	}
	if _, ok := a.plugins.Find(at.Plugin, plugins.Page, at.ID); !ok {
		return pageID
	}
	return "plugin:page"
}

// openPage goes to a page of a plugin, and there to the tab, if not "".
func (a *App) openPage(name, id, tab string, params any) {
	to := shell.PluginPage{Plugin: name, ID: id}
	if data, err := json.Marshal(params); err == nil && string(data) != "null" && string(data) != "{}" {
		to.Params = string(data)
	}
	if tab != "" {
		at := plugins.Entry{Plugin: name}
		at.Slot.Slot, at.ID = plugins.Page, id
		a.panels.WantTab(at.Key(), tab)
	}
	a.sh.OpenPlugin(to)
}

// sideGroups are the entries of plugins in the sidebar: of their manifests, and
// their templates.
func (a *App) sideGroups() []shell.SideGroup {
	var out []shell.SideGroup
	add := func(group string, r shell.SideRow) {
		group = panelview.Head(panelview.Plain(group), 40)
		if group == "" {
			group = "Plugins"
		}
		r.Depth, r.Label = 1, panelview.Head(panelview.Plain(r.Label), 60)
		i := slices.IndexFunc(out, func(g shell.SideGroup) bool { return g.Name == group })
		if i < 0 {
			i = len(out)
			out = append(out, shell.SideGroup{Name: group})
		}
		out[i].Entries = append(out[i].Entries, r)
	}
	served := func(gvr string) bool {
		kinds := a.sh.Snapshot().Kinds
		return slices.ContainsFunc(kinds, func(k backend.Kind) bool { return k.GVR == gvr })
	}
	for _, e := range a.plugins.Now.Sidebar {
		add(e.Category, shell.SideRow{Key: "entry:" + e.Plugin + "/" + e.GVR, Label: e.Label, GVR: e.GVR, Available: served(e.GVR), Plugin: e.Plugin})
	}
	for _, p := range a.slotsIn(&a.added.badges, "side", a.plugins.In(plugins.SidebarEntry, ""), a.here()) {
		e := p.e
		if a.added.sideOpen[e.Group] && (e.Depends || e.Badge) {
			p.looks()
		}
		if e.Depends && p.model() == nil && a.added.sideOpen[e.Group] || e.To == nil {
			continue
		}
		r := shell.SideRow{Key: "entry:" + e.Key(), Label: p.label(), GVR: e.To.GVR, Available: true, Plugin: e.Plugin}
		if e.To.Page != "" {
			r.Page = shell.PluginPage{Plugin: e.Plugin, ID: e.To.Page}
		} else {
			r.Available = served(e.To.GVR)
		}
		add(e.Group, r)
	}
	a.added.sideOpen = map[string]bool{}
	for _, g := range out {
		a.added.sideOpen[g.Name] = a.sh.Sidebar.IsOpen("plugins:" + g.Name)
	}
	return out
}

// sideShows says whether the row leads to what is on screen, or is closed over it.
func (a *App) sideShows(r shell.SideRow, gvr string) bool {
	if slices.ContainsFunc(r.Holds, func(in shell.SideRow) bool { return a.sideShows(in, gvr) }) {
		return true
	}
	at := a.sh.Place().Plugin
	if r.To != "" {
		return r.To == a.sh.Place().Page && r.Forward == ""
	}
	if r.Page != (shell.PluginPage{}) {
		return at.Plugin == r.Page.Plugin && at.ID == r.Page.ID
	}
	return gvr != "" && r.GVR == gvr && r.Plugin == ""
}

// sideMore is the badge of an entry.
func (a *App) sideMore(w *gui.Window, c *look.Colors, r shell.SideRow) []gui.View {
	for _, p := range a.added.badges.list {
		if "entry:"+p.e.Key() == r.Key {
			if m := p.model(); m != nil && m.Entry != nil && m.Entry.Badge != nil {
				return []gui.View{look.Gap(), p.drawn(w, c, func() gui.View {
					p.p.Width = 90
					return p.p.Inline(w)
				})}
			}
		}
	}
	return nil
}

// settled says whether it is known what the template says, or that it is not.
func (p *slotPanel) settled() bool {
	return p.trouble() != "" || p.state.Status == realtime.PanelLive || p.state.Status == realtime.PanelStale
}

// runSlot runs the action of a template that is not on the screen: chosen in the
// palette, or by a click on a cell.
func (a *App) runSlot(w *gui.Window, e plugins.Entry, of about, action func(p *slotPanel) *model.Action) {
	if !a.up() {
		a.tell(w, "warn", e.ID+" was not done", "The cluster is not connected.")
		return
	}
	p := a.openSlot("run", e, of)
	a.added.tended = append(a.added.tended, p)
	p.then = func() {
		act := action(p)
		why := p.trouble()
		if why == "" && act == nil {
			why = "The plugin " + e.Plugin + " does not offer this now."
		}
		if why == "" {
			why = p.p.Off(act)
		}
		if why != "" {
			a.tell(w, "warn", p.label()+" was not done", why)
			return
		}
		p.p.Run(w, act)
	}
	w.InvalidateLayout()
}

// onPluginCell does what a click on a cell of a plugin's column does, for the
// object of its row, and says whether there is something.
func (a *App) onPluginCell(w *gui.Window, row realtime.ObjectKey, column string) bool {
	l := a.sh.List()
	c, ok := l.PluginColumn(column)
	if !ok {
		return false
	}
	of := a.here()
	of.object = shell.ObjectID{GVR: l.GVR, Namespace: row.Namespace, Name: row.Name}
	e, ok := a.plugins.Find(c.Plugin, plugins.ListColumn, strings.TrimPrefix(c.ID, c.Plugin+"/"))
	if !ok || !c.Click {
		return false
	}
	a.runSlot(w, e, of, func(p *slotPanel) *model.Action {
		if m := p.model(); m != nil && p.state.TargetUID == row.UID {
			return p.p.Clicks()
		}
		return nil
	})
	return true
}

func firstAction(p *slotPanel) *model.Action {
	if m := p.model(); m != nil {
		return m.Action
	}
	return nil
}

// offerPlugins are the commands of plugins for the cluster on screen.
func (a *App) offerPlugins(w *gui.Window) []shell.Command {
	at := a.sh.Place().Context
	if at == "" {
		return nil
	}
	kc, _ := a.sh.Snapshot().Context(at)
	var out []shell.Command
	entries := a.plugins.In(plugins.Command, "")
	for i, p := range a.slotsIn(&a.added.commands, "command", entries, a.here()) {
		e := entries[i]
		title := panelview.Head(panelview.Plain(e.Label), 80)
		if title == "" {
			title = e.ID
		}
		c := shell.Command{Title: title, Detail: "Plugin " + e.Plugin + "  ·  " + kc.DisplayName, Kind: "Plugin", Keywords: strings.Join(e.Keywords, " ")}
		if e.Picker {
			c.Title += "…"
			c.Do = func() { a.pickFor(w, e) }
		} else {
			c.Do = func() { a.runSlot(w, e, a.here(), firstAction) }
			c.Later = func() string {
				p.looks()
				for _, o := range p.offers() {
					if o.act != nil {
						return o.off + o.hint
					}
				}
				return p.trouble()
			}
		}
		out = append(out, c)
	}
	for _, c := range a.plugins.Now.Commands {
		if c.Component != nil {
			continue // it is JavaScript
		}
		if _, ok := a.plugins.Find(c.PluginName, plugins.Command, c.ID); ok {
			continue // a template takes its place
		}
		title := panelview.Head(panelview.Plain(c.Label), 80)
		out = append(out, shell.Command{Title: title, Detail: "Plugin " + c.PluginName + "  ·  " + kc.DisplayName + ". Its program runs at once", Kind: "Plugin", Do: func() {
			a.b.RunCommand(a.ctx, at, c.PluginName, c.ID, func(err error) {
				if err != nil {
					a.tell(w, "error", title+" did not run", err.Error())
				}
			})
		}})
	}
	return out
}

// pickFor asks for the object that a command is about.
func (a *App) pickFor(w *gui.Window, e plugins.Entry) {
	ctx, end := context.WithCancel(a.sh.Snapshot().Scope)
	of := a.here()
	choice := a.sh.OpenChoice(nil)
	choice.Says = "Choose the " + a.sh.KindOf(e.GVR) + " that this is about"
	var objects backend.List
	show := func() {
		if objects == nil {
			return
		}
		var out []shell.Command
		add := func(namespace, name, detail string) {
			about := of
			about.object = shell.ObjectID{GVR: e.GVR, Namespace: namespace, Name: name}
			out = append(out, shell.Command{Title: name, Detail: strings.TrimSpace(namespace + " " + detail), Kind: a.sh.KindOf(e.GVR), Do: func() { a.runSlot(w, e, about, firstAction) }})
		}
		inView := a.sh.Place().Object
		if inView.GVR == e.GVR {
			add(inView.Namespace, inView.Name, "in view")
		}
		keys, _, _ := objects.Keys(0, 0)
		for _, k := range keys {
			if inView != (shell.ObjectID{GVR: e.GVR, Namespace: k.Namespace, Name: k.Name}) {
				add(k.Namespace, k.Name, "")
			}
		}
		choice.SetCommands(out)
		w.InvalidateLayout()
	}
	objects = a.b.OpenList(ctx, a.sh.Place().Context, e.GVR, backend.Query{Namespaces: a.sh.Snapshot().Selected}, show)
	a.openOverlay(w, overlay{kind: overPalette, palette: choice, done: end})
	show()
}
