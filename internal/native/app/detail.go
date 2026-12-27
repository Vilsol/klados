package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/usage"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
	core "github.com/Vilsol/klados/internal/ui/yamlview"
)

// tab is what an open object shows below its name.
type tab interface {
	// HasText says whether there is something to give the keyboard to, and
	// FocusID what that is.
	HasText() bool
	FocusID() string
	Focus(*gui.Window)
	Types(*gui.Window) bool
	Escape(*gui.Window) bool
	Shortcut(*gui.Event, *gui.Window) bool
	View(*gui.Window) gui.View
}

// noTab stands in for the tab of an object whose kind is not known yet.
type noTab struct{}

func (noTab) HasText() bool                         { return false }
func (noTab) FocusID() string                       { return objectPane }
func (noTab) Focus(w *gui.Window)                   { w.SetFocus(objectPane) }
func (noTab) Types(*gui.Window) bool                { return false }
func (noTab) Escape(*gui.Window) bool               { return false }
func (noTab) Shortcut(*gui.Event, *gui.Window) bool { return false }
func (noTab) View(*gui.Window) gui.View             { return box(gui.FillFill, look.Current().Bg) }

// page is an open object with its tabs. Each is opened when it is first shown,
// and closed with the page.
type page struct {
	o    *shell.Object
	n    int // of the pages of the window: no two share an ID, nor a place
	tabs []detail.Tab
	open map[string]tab
	// banner is what klados says of the object above its tabs, nil until its kind is
	// known.
	banner *panelTab
	on     string // the one that is shown
	was    string // the one before
	edit   bool   // the YAML, which is open, is to be edited once it was read
	// endLogs ends the reading of the logs, nil while none are open here.
	endLogs context.CancelFunc
	bar     []string // the IDs on its toolbar, in their order
}

func (p *page) has(id string) bool {
	return p != nil && slices.ContainsFunc(p.tabs, func(t detail.Tab) bool { return t.ID == id })
}

// logsTab is what the logs of every pod share.
type logsTab struct {
	view  *podlogs.View // of the pod on screen, once it was shown
	shown podlogs.Shown
}

// holding is how long what was on screen stays while what the user went to
// loads: most is there sooner, and then nothing flashes.
const holding = 100 * time.Millisecond

// held is what stays on screen meanwhile.
type held struct {
	page  *page
	tab   tab
	until time.Time
}

// tab is the one that is shown of the open object.
func (a *App) tab() tab {
	if a.page != nil {
		if t := a.page.open[a.page.on]; t != nil {
			return t
		}
	}
	return noTab{}
}

func (a *App) logsShown() bool { return a.page != nil && detail.IsLogs(a.page.on) }

// showPage makes the page that of the open object.
func (a *App) showPage(w *gui.Window) {
	o := a.sh.Object()
	if p := a.page; p != nil && p.o != o {
		if a.yaml != nil && a.yaml.Model.Unsaved() {
			a.orphaned(w, a.yaml)
		}
		for _, t := range p.open {
			if t, ok := t.(*panelTab); ok {
				if edit, ok := t.p.Unsaved().(yamlTool); ok {
					a.orphaned(w, edit.View)
				}
			}
		}
		if o != nil {
			a.hold(w, p, a.tab())
		} else {
			p.close()
			a.release()
		}
		a.page, a.yaml, a.logs.view, a.term.view = nil, nil, nil, nil
	}
	if o == nil {
		return
	}
	if a.page == nil {
		a.pages++
		a.page = &page{o: o, n: a.pages, open: map[string]tab{}}
	}
	p := a.page
	if o.Detail.Descriptor == nil {
		return
	}
	known := p.tabs != nil
	p.tabs = a.pluginTabs(p, a.tabsOf(o.Detail.Descriptor))
	if !known {
		a.reoffer(w)
	}
	if p.banner == nil && len(o.Detail.Descriptor.DetailPanels) > 0 && o.ID.GVR != events.GVR {
		p.banner = a.openPanelIn(bannerSlot, p, detail.Tab{ID: builtin.Banner(o.ID.GVR), Label: "Diagnosis", Plugin: ui.App}, fmt.Sprintf("object:%d-banner", p.n))
	}
	if !p.has(p.on) {
		on := a.chosen[o.ID.GVR]
		if !p.has(on) {
			on = p.tabs[0].ID
		}
		a.show(w, on)
	}
}

// show makes a tab the one on screen.
func (a *App) show(w *gui.Window, id string) {
	p := a.page
	if p.on != "" && p.open[p.on] != nil && a.held.page == nil {
		a.hold(w, p, p.open[p.on])
	}
	p.was, p.on, p.edit = p.on, id, false
	if p.open[id] == nil {
		p.open[id] = a.openTab(w, p, p.tabs[slices.IndexFunc(p.tabs, func(t detail.Tab) bool { return t.ID == id })])
	}
	w.InvalidateLayout()
}

// openTab opens a tab. Those that are none of the window's own are panels.
func (a *App) openTab(w *gui.Window, p *page, t detail.Tab) tab {
	switch t.ID {
	case detail.YAML:
		p.edit = a.takeGoal(p).edit
		a.yaml = a.openYAML(p.o.Ctx, w, p.o.Ref, p.o.Kind, yamlID)
		return a.yaml
	case detail.Drift:
		return yamlview.OpenDrift(p.o.Ctx, w, a.b, p.o.Ref, driftID, p.o.Kind)
	case detail.Logs, detail.AggregateLogs:
		return a.openLogs(w, p)
	case detail.Terminal:
		a.term.view = a.term.shells.Tab(p.o.Ctx, p.o.Ref)
		if g := a.takeGoal(p); g.of == p.o.ID {
			a.term.view.Model.Want(g.container)
		}
		return a.term.view
	case detail.Metrics:
		o := p.o
		return usage.Open(o.Ctx, w, a.b, o.Ref, usage.Options{ID: fmt.Sprintf("object:%d-metrics", p.n), Label: "Metrics of " + o.Kind + " " + o.ID.Name, Shown: &a.usage})
	}
	return a.openPanel(p, t)
}

func (a *App) openLogs(w *gui.Window, p *page) *podlogs.View {
	a.logs.view, p.endLogs = a.readLogs(w, p.o.Ref, logsID, a.takeGoal(p).container)
	return a.logs.view
}

// readLogs reads the logs of a pod until end is called: they may leave the page
// they were opened on. container is the one to begin with, "" for the first.
func (a *App) readLogs(w *gui.Window, ref realtime.ObjectRef, id, container string) (v *podlogs.View, end context.CancelFunc) {
	ctx, end := context.WithCancel(a.ctx)
	opt := podlogs.Options{ID: id, Container: container, Shown: &a.logs.shown, OnSave: a.saveLogs, Changed: func() {
		if a.tab() == tab(v) || a.belowTab() == tab(v) {
			w.InvalidateLayout()
		} else if p := a.windowOf(v); p != nil {
			p.redraw()
		}
	}}
	if detail.LogsOf(ref.GVR) == detail.Logs {
		v = podlogs.Open(ctx, w, a.b, ref, opt)
	} else {
		v = podlogs.OpenWorkload(ctx, w, a.b, ref, strings.ToLower(a.sh.KindOf(ref.GVR))+" "+ref.Name, opt)
	}
	return v, end
}

// close ends what the page has open; that its object is not on screen any more
// ended the rest.
func (p *page) close() {
	if p.endLogs != nil {
		p.endLogs()
	}
	for _, t := range p.open {
		if t, ok := t.(*panelTab); ok {
			t.close()
		}
	}
	if p.banner != nil {
		p.banner.close()
	}
}

// choose shows the tab that the user wants to see, of this object and of the
// next ones of its kind, and gives it the keyboard.
func (a *App) choose(w *gui.Window, id string) {
	// The bar may still be that of the object before, while this one loads.
	loads := a.page != nil && len(a.page.tabs) == 0
	if !loads && !a.page.has(id) {
		return
	}
	a.chosen[a.page.o.ID.GVR] = id
	if !loads && id != a.page.on {
		a.show(w, id)
	}
	a.enter(w)
}

// enter gives the tab the keyboard, now or once there is something in it.
func (a *App) enter(w *gui.Window) {
	a.bottom.Whole, a.home = false, false
	w.SetFocus(objectPane)
	a.entering = true
	w.InvalidateLayout()
}

// hold keeps what is on screen for a moment.
func (a *App) hold(w *gui.Window, p *page, t tab) {
	if a.held.page != nil {
		if p != a.held.page {
			p.close() // it was never drawn
		}
		return
	}
	a.held = held{page: p, tab: t, until: a.now().Add(holding)}
	time.AfterFunc(holding, func() { w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() }) })
}

func (a *App) release() {
	if p := a.held.page; p != nil && p != a.page {
		p.close()
	}
	a.held = held{}
}

// settled says whether a tab shows what it is there for, or why not.
func settled(t tab) bool {
	switch t := t.(type) {
	case noTab:
		return false
	case *yamlview.View:
		return t.HasText() || t.Model.Body() == core.Failed
	case *panelTab:
		return t.settled()
	case *podshell.Tab:
		return t.Settled()
	}
	return t.HasText()
}

// stepTab goes to the tab beside the one that is shown, of the bottom panel if
// the keyboard is there.
func (a *App) stepTab(w *gui.Window, by int) {
	if a.inBottom() {
		a.goBelow(w, a.bottom.Beside(by))
		return
	}
	tabs := a.page.tabs
	at := slices.IndexFunc(tabs, func(t detail.Tab) bool { return t.ID == a.page.on })
	a.choose(w, tabs[(at+by+len(tabs))%len(tabs)].ID)
}

func (a *App) hasTabs() bool {
	if a.inBottom() {
		return len(a.bottom.Tabs()) > 0
	}
	return a.page != nil && len(a.page.tabs) > 1
}

const tabID = "object:tab-"

// onTabKey handles the keys on the bar: the arrows go from tab to tab, and the
// keyboard stays there.
func (a *App) onTabKey(e *gui.Event, w *gui.Window) bool {
	if !strings.HasPrefix(w.FocusID(), tabID) || !a.hasTabs() || e.Modifiers != 0 {
		return false
	}
	tabs := a.page.tabs
	at := slices.IndexFunc(tabs, func(t detail.Tab) bool { return tabID+t.ID == w.FocusID() })
	switch e.KeyCode {
	case gui.KeyLeft:
		at = max(at-1, 0)
	case gui.KeyRight:
		at = min(at+1, len(tabs)-1)
	case gui.KeyHome:
		at = 0
	case gui.KeyEnd:
		at = len(tabs) - 1
	default:
		return false
	}
	a.choose(w, tabs[at].ID)
	a.entering = false
	w.SetFocus(tabID + tabs[at].ID)
	return true
}

// tabBar is the bar to choose one, if there is more than one.
func (a *App) tabBar(w *gui.Window, p *page, on string, c *look.Colors, width float32) []gui.View {
	if len(p.tabs) < 2 {
		return nil
	}
	items := make([]gui.View, len(p.tabs))
	for i, t := range p.tabs {
		line, ink, state := c.Bg, c.Muted, gui.AccessStateNone
		if t.ID == on {
			line, ink, state = c.Accent, c.Fg, gui.AccessStateSelected
		}
		clear := c.Bg.WithOpacity(0)
		content, from := []gui.View{look.Small(t.Label, ink)}, ""
		if t.Template != "" {
			content, from = append(content, markOf(c)), plugins.Mark(t.Plugin)
		}
		items[i] = gui.Column(gui.ContainerCfg{
			Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{
				gui.Button(gui.ButtonCfg{
					ID: tabID + t.ID, Padding: gui.NewPadding(4, 12, 4, 12), SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(3), A11YRole: gui.AccessRoleTabItem, A11YState: state,
					Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
					A11YCfg: gui.A11YCfg{A11YLabel: t.Label, A11YDescription: from}, Content: content,
					OnClick: func(ctx gui.EventCtx) {
						if t.ID == detail.Terminal {
							a.showTerminal(ctx.Window)
						} else {
							a.choose(ctx.Window, t.ID)
						}
						ctx.Consume()
					},
				}),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 2, Color: line, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0)}),
			},
		})
	}
	if p.logs() != "" || p.has(detail.Terminal) {
		// It has its room on every tab: a bar that wraps on some of them would
		// move what is below, and tell a shell another size each time.
		const id, room, high = "object:to-bottom", 28, 28
		var to []gui.View
		if detail.IsLogs(on) || on == detail.Terminal {
			says := "Open in the bottom panel"
			to = []gui.View{look.Tip(w, id, says+", where it stays while you go elsewhere (Alt+J)", look.Button{ID: id, Icon: gui.IconArrowDown, Says: says, Bare: true, Do: a.toBottom}.View(c))}
		}
		items = append(items, gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: room, Height: look.Room(high), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: to}))
	}
	return []gui.View{gui.Wrap(gui.ContainerCfg{
		ID: "object:tabs", Sizing: gui.FixedFit, Width: width, Padding: gui.NewPadding(0, 8, 0, 4), Spacing: gui.SpacingPx(2), SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleTab, A11YCfg: gui.A11YCfg{A11YLabel: "What to show of the " + strings.ToLower(p.o.Kind)}, Content: items,
	})}
}

// object is the open one: its name, where it belongs, and one of its tabs. For
// a moment it is still what was there before, while the next one loads.
func (a *App) object(w *gui.Window, c *look.Colors, width float32) gui.View {
	p, t := a.page, a.tab()
	view := a.tabView(w, t, width)
	if a.held.page != nil {
		if !settled(t) && a.now().Before(a.held.until) {
			held := a.held
			on := held.page.on
			if held.page == p {
				on = p.on // the bar follows at once
			}
			return a.pane(w, c, held.page, on, a.tabView(w, held.tab, width), width)
		}
		a.release()
	}
	for _, other := range p.open {
		switch other := other.(type) {
		case *panelTab:
			if other != t {
				other.rest()
			}
		case *usage.View:
			if other != t {
				other.Rest()
			}
		case *podlogs.View:
			if other != t {
				other.Model.Rest(true)
			}
		}
	}
	if p.edit && a.yaml.HasText() {
		p.edit = false
		w.QueueCommand(a.yaml.Edit)
	}
	if a.entering && t.HasText() {
		a.entering = false
		focusFrom(w, objectPane, t, a.tab)
	}
	return a.pane(w, c, p, p.on, view, width)
}

// tabView is a tab in the room there is.
func (a *App) tabView(w *gui.Window, t tab, width float32) gui.View {
	switch t := t.(type) {
	case *yamlview.View:
		t.Width = width
	case *yamlview.Drift:
		t.Width = width
	case *podlogs.View:
		t.Width = width
		t.SetFontSize(a.term.shells.Size())
	case *podshell.Tab:
		t.Width = width
	case *usage.View:
		t.Width = width
	case *panelTab:
		t.width = width
	case *volumeTab:
		t.width = width
	}
	return gui.State[safety](w).part(a.partOf(t), func() gui.View { return t.View(w) })
}

// focusFrom gives t the keyboard after this frame, if it is still at the pane then, and
// t the tab that is on there.
func focusFrom(w *gui.Window, pane string, t tab, on func() tab) {
	w.QueueCommand(func(w *gui.Window) {
		if w.FocusID() == pane && on() == t {
			t.Focus(w)
		}
	})
}

// pane is an object on screen.
func (a *App) pane(w *gui.Window, c *look.Colors, p *page, on string, content gui.View, width float32) gui.View {
	o := p.o
	full, says := "Full page", "Give the object the whole page"
	if a.sh.Place().Full {
		full, says = "Beside the list", "Put the object beside the list"
	}
	room := width - look.Room(250)
	copies := []gui.View{look.Button{ID: "object:copy", Label: "Copy name", Bare: true, Do: func(w *gui.Window) { w.SetClipboard(o.ID.Name) }}.View(c)}
	if room < 80 { // large text; the menu of the row copies it too
		room, copies = room+look.Room(90), nil
	}
	head := []gui.View{look.Strong(look.Cut(w, o.ID.Name, 14, true, max(room, 80)), c.Fg, 14)}
	head = append(append(head, copies...), look.Gap())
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
	for _, own := range a.sh.OwnersOf(o) {
		where = append(where, look.Small("of", c.Muted))
		link("owner-"+own.Kind+"-"+own.Name, look.Cut(w, own.Kind+" "+own.Name, 12, false, width/2), "Owner "+own.Kind+" "+own.Name, own.ID)
	}
	line := func(height float32, content []gui.View) gui.View {
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFixed, Height: look.Room(height), Padding: gui.NewPadding(0, 8, 0, 12), Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder,
			VAlign: gui.VAlignMiddle, Clip: true, Content: content,
		})
	}
	parts := append([]gui.View{line(34, head), line(24, where)}, a.toolbar(w, c, p, width)...)
	if text, tone := a.pageNote(o); text != "" {
		parts = append(parts, note("object:note", text, tone, c))
	}
	if p.banner != nil {
		parts = append(parts, p.banner.above(w, c, width)...)
	}
	return gui.Column(gui.ContainerCfg{
		ID: objectPane, Focusable: true, FocusSkip: true, Sizing: gui.FixedFill, Width: width, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Radius: gui.RadiusPx(0), Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: o.Kind + " " + o.ID.Name},
		Content: append(append(parts, a.tabBar(w, p, on, c, width)...), look.Rule(c), content),
	})
}

// above is the panel between the head of an object and its tabs, and no more than
// what is in it: nothing for one that is fine, or gone.
func (t *panelTab) above(w *gui.Window, c *look.Colors, width float32) []gui.View {
	if phase, _ := t.a.sh.PhaseOf(t.page.o); phase == detail.Gone {
		t.rest()
		return nil
	}
	if t.look(true); t.p.Blank() {
		return nil
	}
	_, height := w.WindowSize()
	t.p.Width = width - 24
	return []gui.View{gui.Column(gui.ContainerCfg{
		ID: t.id, Sizing: gui.FillFit, MaxHeight: float32(height) * 0.4, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Padding: gui.NewPadding(6, 12, 6, 12), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "What is wrong with " + t.page.o.Kind + " " + t.page.o.ID.Name}, Content: []gui.View{t.p.View(w)},
	})}
}

const gone = "This object no longer exists in the cluster. Actions are disabled."

// pageNote is what the page says of its object above the tabs.
func (a *App) pageNote(o *shell.Object) (string, list.Tone) {
	if o.Seen.Record == nil {
		return "", list.Neutral // the tab says why
	}
	switch phase, message := a.sh.PhaseOf(o); {
	case phase == detail.Gone:
		return gone, list.Bad
	case phase != detail.Live:
		return message, list.Warn
	case o.Seen.Replaced:
		return "The object was deleted and created again under this name. This is the new one.", list.Info
	}
	return "", list.Neutral
}

// note is a line across the pane that a screen reader says when it comes.
func note(id, text string, tone list.Tone, c *look.Colors, content ...gui.View) gui.View {
	t := c.Tones[tone]
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), Padding: gui.NewPadding(4, 12, 4, 12), Spacing: gui.SpacingPx(12), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text}, Content: append([]gui.View{wrapped(text, t.Text, 12)}, content...),
	})
}

// logs is the tab with the logs of the object, "" for none.
func (p *page) logs() string {
	for _, id := range []string{detail.Logs, detail.AggregateLogs} {
		if p.has(id) {
			return id
		}
	}
	return ""
}

// showLogs shows the logs of the open pod or workload, or what was there before.
func (a *App) showLogs(w *gui.Window, on bool) {
	switch {
	case on:
		a.choose(w, a.page.logs())
	case a.page.was != "" && a.page.was != a.page.logs():
		a.choose(w, a.page.was)
	default:
		a.choose(w, a.page.tabs[0].ID)
	}
}

// hasLogs says whether the open object has any.
func (a *App) hasLogs() bool { return a.page.logs() != "" }

// editYAML begins an edit, or ends it; from another tab it goes to the YAML.
func (a *App) editYAML(w *gui.Window) {
	if v := a.yamlHere(); v != nil {
		v.Edit(w)
		return
	}
	shown := a.page.on == detail.YAML
	if !shown {
		a.choose(w, detail.YAML)
	}
	switch {
	case !a.yaml.HasText():
		a.page.edit = true
	case shown || !a.yaml.Model.Editing():
		a.bottom.Whole = false
		a.yaml.Edit(w)
	}
}
