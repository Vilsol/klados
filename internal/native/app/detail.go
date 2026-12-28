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
		v := objectTab{id: tabID + t.ID, label: t.Label, on: t.ID == on, do: func(w *gui.Window) {
			if t.ID == detail.Terminal {
				a.showTerminal(w)
			} else {
				a.choose(w, t.ID)
			}
		}}
		if t.Template != "" {
			v.from = plugins.Mark(t.Plugin)
		}
		if goesBelow(t.ID) {
			v.button = a.belowButton(w, c, t.ID)
		}
		items[i] = v.view(c)
	}
	// The word of the first one stands under the name of the object.
	left := max(look.ObjectPadX.Px()-look.TabPadX.Px()-1, 0)
	return []gui.View{gui.Wrap(gui.ContainerCfg{
		ID: "object:tabs", Sizing: gui.FixedFit, Width: width, Padding: gui.NewPadding(0, look.SpaceM.Px(), 0, left), Spacing: look.SpaceXXS.Gap(), SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleTab, A11YCfg: gui.A11YCfg{A11YLabel: "What to show of the " + strings.ToLower(p.o.Kind)}, Content: items,
	})}
}

// objectTab is how a tab looks.
type objectTab struct {
	id, label string
	on        bool
	// from is the plugin that it is of, "" for klados' own, and button what there is to
	// press on it, nil for nothing.
	from   string
	button gui.View
	do     func(*gui.Window)
}

func (t objectTab) view(c *look.Colors) gui.View {
	line, ink, state := c.Bg, c.Muted, gui.AccessStateNone
	if t.on {
		line, ink, state = c.Accent, c.Fg, gui.AccessStateSelected
	}
	clear := c.Bg.WithOpacity(0)
	word := []gui.View{look.Text(t.label, ink, look.TabText.Set())}
	if t.from != "" {
		word = append(word, markOf(c))
	}
	left, right, end := look.TabPadX.Px(), look.TabPadX.Px(), float32(0)
	if t.button != nil {
		right, end = look.SpaceXXS.Px(), look.SpaceXS.Px()
	}
	y := look.TabPadY.Px()
	parts := []gui.View{gui.Button(gui.ButtonCfg{
		ID: t.id, Padding: gui.NewPadding(y, right, y, left), SizeBorder: gui.BorderPx(1), Radius: look.TabRadius.Radius(), A11YRole: gui.AccessRoleTabItem, A11YState: state,
		Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
		A11YCfg: gui.A11YCfg{A11YLabel: t.label, A11YDescription: t.from},
		Content: []gui.View{gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FitFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Content: word}))},
		OnClick: func(ctx gui.EventCtx) {
			t.do(ctx.Window)
			ctx.Consume()
		},
	})}
	if t.button != nil {
		parts = append(parts, t.button)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(0, end, 0, 0), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: parts}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: look.TabLine.Set(), Color: line, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius}),
		},
	})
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
		full, says = "Over the list", "Put the object over the list"
	}
	copies := look.Button{ID: "object:copy", Label: "Copy name", Bare: true, Do: func(w *gui.Window) { w.SetClipboard(o.ID.Name) }}
	ends := []look.Button{{ID: "object:close", Icon: gui.IconClose, Says: "Close the object", Bare: true, Do: func(*gui.Window) { a.sh.CloseObject() }}}
	if a.room >= narrowContent {
		ends = slices.Insert(ends, 0, look.Button{ID: "object:full", Label: full, Says: says, Do: func(*gui.Window) { a.sh.SetFull(!a.sh.Place().Full) }})
	}
	inside, gap := width-2*look.ObjectPadX.Px(), look.SpaceM.Px()
	room := inside - gap // that before what is at the end
	for _, b := range ends {
		room -= b.Width(w) + gap
	}
	size := look.ObjectText.Set()
	head := []gui.View{nil}
	if with := room - copies.Width(w) - gap; with >= look.Px(160) { // the menu of the row copies it too
		room, head = with, append(head, copies.View(c))
	}
	head[0] = look.Strong(look.Cut(w, o.ID.Name, size, true, max(room, look.Px(80))), c.Fg, size)
	head = append(head, look.Gap())
	for _, b := range ends {
		head = append(head, b.View(c))
	}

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
		link("namespace", look.Cut(w, ns, look.TextSmall.Set(), false, inside/3), "Namespace "+ns, shell.ObjectID{GVR: "core.v1.namespaces", Name: ns})
	}
	for _, own := range a.sh.OwnersOf(o) {
		where = append(where, look.Small("of", c.Muted))
		link("owner-"+own.Kind+"-"+own.Name, look.Cut(w, own.Kind+" "+own.Name, look.TextSmall.Set(), false, inside/2), "Owner "+own.Kind+" "+own.Name, own.ID)
	}
	parts := append([]gui.View{headOf(width, head, where)}, a.toolbar(w, c, p, width)...)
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

// headOf is the head of an object: its name with the buttons beside it, and below that
// where it belongs.
func headOf(width float32, name, where []gui.View) gui.View {
	inside := width - 2*look.ObjectPadX.Px()
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: width, Padding: look.Pad(look.ObjectPadY, look.ObjectPadX), Spacing: look.ObjectLineGap.Gap(), SizeBorder: gui.NoBorder, Content: []gui.View{
			gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: inside, Spacing: look.SpaceM.Gap(), VAlign: gui.VAlignMiddle, Clip: true, Content: name})),
			// As high without a link: the owner is found out later.
			gui.Wrap(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: inside, MinHeight: look.Px(20), Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Content: where})),
		},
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
	t.p.Width = width - 2*look.ObjectPadX.Px()
	return []gui.View{gui.Column(gui.ContainerCfg{
		ID: t.id, Sizing: gui.FillFit, MaxHeight: float32(height) * 0.4, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Padding: look.Pad(look.SpaceM, look.ObjectPadX), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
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
		ID: id, Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), Padding: look.Pad(look.NoticePadY, look.NoticePadX), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text}, Content: append([]gui.View{wrapped(text, t.Text, look.NoticeText.Set())}, content...),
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
