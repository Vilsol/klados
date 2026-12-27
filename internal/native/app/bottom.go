package app

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/bottom"
	"github.com/Vilsol/klados/internal/ui/detail"
)

// IDs of the bottom panel. Those in a tab begin with the tab's.
const (
	bottomID    = "bottom:"
	bottomPane  = bottomID + "pane"
	bottomGrip  = bottomID + "grip"
	bottomTabs  = bottomID + "tabs"
	bottomTabID = bottomID + "tab-"
)

// below is what the window keeps of the bottom panel. The tabs are in
// App.bottom.
type below struct {
	last     int        // of the tabs that there were
	entering bool       // its tab is to get the keyboard once there is something in it
	revealed *bottomTab // was scrolled to last
}

// bottomTab is a tab of the bottom panel. It belongs to the window: what it
// shows goes on wherever the user is.
type bottomTab struct {
	tab
	n    int
	id   string
	icon string
	// what it shows of which object, and of which container.
	what      string
	ref       realtime.ObjectRef
	container func() string
	// cluster is what that was called last.
	cluster string
	// left: it is from the last run, and nobody has looked at it since.
	left bool
	// end closes what is in it, and loses says what that would end, "" for
	// nothing.
	end   func()
	loses func() string
}

// button is the ID of the tab in the bar.
func (t *bottomTab) button() string { return bottomTabID + strconv.Itoa(t.n) }

func (a *App) newBottom() {
	var was session.BottomPanel
	a.svc.Session.Read(func(s *session.Session) {
		if s.BottomPanel != nil {
			was = *s.BottomPanel
		}
	})
	a.bottom = bottom.New[*bottomTab](was.Height, was.Open, func(height int, open bool) {
		a.svc.Session.Update(func(s *session.Session) { s.BottomPanel = &session.BottomPanel{Height: height, Open: open} })
	})
}

// newTab is a tab that is not in the panel yet, and has nothing in it.
func (a *App) newTab(icon, what string, ref realtime.ObjectRef) *bottomTab {
	a.below.last++
	n := a.below.last
	return &bottomTab{tab: noTab{}, n: n, id: bottomID + strconv.Itoa(n), icon: icon, what: what, ref: ref, loses: func() string { return "" }}
}

func (a *App) logsTabOf(ref realtime.ObjectRef) *bottomTab {
	return a.newTab(gui.IconTextAlignLeft, "Logs", ref)
}

func (t *bottomTab) shows(v *podlogs.View, end context.CancelFunc) *bottomTab {
	t.tab, t.end = v, end
	t.container = func() string {
		if v.Model.Set() {
			return v.Model.Says()
		} else if name, one := v.Model.Container(); one {
			return name
		}
		return "all containers"
	}
	return t
}

// logsBelow is the tab with the logs of a pod, a new one if there is none.
func (a *App) logsBelow(w *gui.Window, ref realtime.ObjectRef) *bottomTab {
	if t := a.belowOf("Logs", ref); t != nil {
		return t
	}
	t := a.logsTabOf(ref)
	return t.shows(a.readLogs(w, ref, t.id, ""))
}

// shellsOf is the tab of the bottom panel or a window that has the shells of a pod,
// nil for none.
func (a *App) shellsOf(ref realtime.ObjectRef) *bottomTab {
	for _, t := range a.allBelow() {
		if v, ok := t.tab.(*volumeTab); t.what == "Terminal" && t.ref == ref || ok && v.pod == ref {
			return t
		}
	}
	return nil
}

// shellsBelow is the tab with the shells of a pod that are in the bottom panel.
func (a *App) shellsBelow(ref realtime.ObjectRef) *bottomTab {
	if t := a.shellsOf(ref); t != nil {
		return t
	}
	t := a.newTab(gui.IconTerminal, "Terminal", ref)
	ctx, cancel := context.WithCancel(a.ctx)
	v := a.term.shells.Docked(ctx, ref, t.id)
	t.tab = v
	t.container = func() string {
		if x := v.Model.Shown(); x != nil {
			return x.In.Name
		}
		return v.Model.Container()
	}
	t.end = func() {
		v.Close()
		cancel()
	}
	t.loses = func() string {
		switch n := running(v); n {
		case 0:
			return ""
		case 1:
			return "A shell still runs in it. It ends with the tab, and so does what runs in it."
		default:
			return strconv.Itoa(n) + " shells still run in it. They end with the tab, and so does what runs in them."
		}
	}
	return t
}

// yamlBelow is the tab with the YAML of an object, which can be edited there as
// on its page, but not in both at once.
func (a *App) yamlBelow(w *gui.Window, ref realtime.ObjectRef) *bottomTab {
	if t := a.belowOf("YAML", ref); t != nil {
		return t
	}
	t := a.newTab(gui.IconFile, "YAML", ref)
	kind := a.sh.KindOf(ref.GVR)
	ctx, end := context.WithCancel(a.ctx)
	v := a.openYAML(ctx, w, ref, kind, t.id)
	t.tab, t.end = v, end
	t.container = func() string { return kind }
	t.loses = func() string { return unsaved(v, kind) }
	return t
}

// showBelow shows the logs, the shells or the YAML of an object in the bottom panel,
// of the container if that is not "". If the pod has no shell yet one opens.
func (a *App) showBelow(w *gui.Window, id string, ref realtime.ObjectRef, container string) {
	var t *bottomTab
	switch id {
	case detail.YAML:
		t = a.yamlBelow(w, ref)
	case detail.Terminal:
		t = a.shellsBelow(ref)
		if v, ok := t.tab.(*podshell.Tab); ok {
			v.Model.Want(container)
		}
	default:
		t = a.logsBelow(w, ref)
		if container != "" && id == detail.Logs {
			t.tab.(*podlogs.View).Model.Show(container)
		}
	}
	a.goBelow(w, t)
}

// running is how many shells of a tab have not ended.
func running(v *podshell.Tab) (n int) {
	for _, x := range v.Model.Sessions() {
		if !x.Ended() {
			n++
		}
	}
	return n
}

func (a *App) belowOf(what string, ref realtime.ObjectRef) *bottomTab {
	tabs := a.allBelow()
	if i := slices.IndexFunc(tabs, func(t *bottomTab) bool { return t.what == what && t.ref == ref }); i >= 0 {
		return tabs[i]
	}
	return nil
}

// goesBelow says whether a tab of an object can be one of the bottom panel.
func goesBelow(id string) bool {
	return detail.IsLogs(id) || id == detail.Terminal || id == detail.YAML
}

// canGoToBottom says whether the tab on screen can go there.
func (a *App) canGoToBottom() bool {
	return !a.bottom.Whole && a.page != nil && goesBelow(a.page.on)
}

func (a *App) toBottom(w *gui.Window) {
	if a.canGoToBottom() {
		a.putBelow(w, a.page.on)
	}
}

// putBelow has a tab of the open object in the bottom panel, whichever the page shows.
// The logs and the shells that it has go there as they are, and the page back to what it
// showed before; the YAML can be read in both.
func (a *App) putBelow(w *gui.Window, id string) {
	p := a.page
	if p == nil || !p.has(id) {
		return
	}
	a.release()
	var t *bottomTab
	switch {
	case id == detail.YAML:
		t = a.yamlBelow(w, p.o.Ref)
	case id == detail.Terminal:
		here := a.term.view
		if here == nil {
			ctx, end := context.WithCancel(p.o.Ctx)
			defer end()
			here = a.term.shells.Tab(ctx, p.o.Ref)
		}
		here.Model.Dock()
		here.Model.Drop() // what was to open there opens below
		t = a.shellsBelow(p.o.Ref)
		if there, ok := t.tab.(*podshell.Tab); ok {
			container := here.Model.Container()
			if len(there.Model.Sessions()) == 0 {
				there.Model.Want(container)
			} else if container != "" {
				there.Model.Choose(container)
			}
		}
	case a.logs.view == nil:
		t = a.logsBelow(w, p.o.Ref)
	default:
		t = a.logsTabOf(p.o.Ref).shows(a.logs.view, p.endLogs)
		a.logs.view.SetID(t.id)
		delete(p.open, id)
		p.endLogs, a.logs.view = nil, nil
	}
	if id == p.on && id != detail.YAML {
		before := p.was
		if before == p.on || !p.has(before) {
			before = p.tabs[0].ID
		}
		a.chosen[p.o.ID.GVR] = before
		a.show(w, before)
	}
	a.goBelow(w, t)
}

// belowButton is the one for that on a tab of the open object.
func (a *App) belowButton(w *gui.Window, c *look.Colors, id string) gui.View {
	what := map[string]string{detail.Terminal: "the terminal", detail.YAML: "the YAML"}[id]
	says := "Open " + cmp.Or(what, "the logs") + " in the bottom panel"
	return a.tabButton(w, c, "object:below-"+id, gui.IconLinkExternal, says, "to-bottom", func(w *gui.Window) { a.putBelow(w, id) })
}

// tabButton is a small one on a tab, and key the command that does the same for the tab
// on screen.
func (a *App) tabButton(w *gui.Window, c *look.Colors, id, icon, says, key string, do func(*gui.Window)) gui.View {
	tip := says
	if k := a.keyOf(key); k != "" {
		tip += " (" + k + " on this tab)"
	}
	return look.Tip(w, id, tip, smallTabButton(c, id, icon, says, do))
}

func smallTabButton(c *look.Colors, id, icon, says string, do func(*gui.Window)) gui.View {
	clear := c.Bg.WithOpacity(0)
	return gui.Button(gui.ButtonCfg{
		ID: id, Padding: look.PadAll(look.TabButtonPad), SizeBorder: look.TabButtonBorder.Border(), Radius: look.TabButtonRadius.Radius(), A11YCfg: gui.A11YCfg{A11YLabel: says},
		Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
		Content: []gui.View{look.Icon(icon, c.Muted, look.TabButtonIcon.Set())},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do(ctx.Window)
		},
	})
}

// iconRoom is the width of an icon of a size, which is a little wider than high.
func iconRoom(size *look.Length) float32 { return look.Size(size.Set() + 2) }

// belowTab is what the bottom panel shows.
func (a *App) belowTab() tab {
	if t := a.bottom.On(); t != nil && a.bottom.Open() {
		return t.tab
	}
	return noTab{}
}

// inBottom says whether the keyboard is in the bottom panel.
func (a *App) inBottom() bool { return strings.HasPrefix(a.w.FocusID(), bottomID) }

func (a *App) belowGrabs(w *gui.Window) bool { return grabs(a.belowTab(), w) }

// grabs says whether all keys are those of a shell in t.
func grabs(t tab, w *gui.Window) bool {
	shell, ok := t.(interface{ Grabs(*gui.Window) bool })
	return ok && shell.Grabs(w)
}

// belowFocus is what has the keyboard in the bottom panel.
func (a *App) belowFocus() string {
	if t := a.belowTab(); t.HasText() {
		return t.FocusID()
	}
	if t := a.bottom.On(); t != nil && !a.bottom.Open() {
		return t.button()
	}
	return bottomPane
}

// goBelow shows a tab of the bottom panel, and gives it the keyboard. One in a
// window of its own comes back: nothing else brings it before the user for sure.
func (a *App) goBelow(w *gui.Window, t *bottomTab) {
	a.sh.Visit(cluster.ContextID(t.ref.Context))
	if p := a.windowOf(t.tab); p != nil {
		p.leave()
		return
	}
	a.bottom.Go(t)
	a.enterBelow(w)
}

func (a *App) enterBelow(w *gui.Window) {
	a.home = false
	w.SetFocus(bottomPane)
	a.below.entering = true
	w.InvalidateLayout()
}

// openBottom opens the panel, or leaves the bar alone or nothing of it.
func (a *App) openBottom(w *gui.Window, open bool) {
	if !open && (a.inBottom() || a.bottom.Whole) {
		a.home = true
	}
	a.bottom.SetOpen(open)
	if open {
		a.enterBelow(w)
	}
	w.InvalidateLayout()
}

// wholeBottom gives the panel all the room, or the list its own back. The keyboard
// is in the panel after both.
func (a *App) wholeBottom(w *gui.Window) {
	a.bottom.Whole = !a.bottom.Whole
	a.lastHome, a.wasHome = a.homeID(), false
	a.enterBelow(w)
}

// closeBelow closes a tab, unless the user wants to keep what runs in it.
func (a *App) closeBelow(w *gui.Window, t *bottomTab) {
	inBar := strings.HasPrefix(w.FocusID(), bottomTabID)
	do := func() {
		if !slices.Contains(a.bottom.Tabs(), t) {
			return
		}
		t.end()
		a.takeOut(w, t, inBar)
	}
	if t.loses() == "" {
		do()
		return
	}
	a.asks(w, a.toClose(t, func(lose bool) {
		if lose {
			do()
		} else if a.belowTab() == t.tab {
			a.enterBelow(w)
		}
	}))
}

// toClose asks whether to close a tab in which something runs.
func (a *App) toClose(t *bottomTab, done func(lose bool)) *question {
	of, _ := t.tab.(*yamlview.View)
	return &question{title: "Close " + a.nameOf(t) + "?", text: t.loses(), keep: "Keep it", lose: "Close it", of: of, done: done}
}

// takeOut takes a tab out of the panel, and gives the keyboard to the next.
func (a *App) takeOut(w *gui.Window, t *bottomTab, inBar bool) {
	a.bottom.Remove(t)
	switch next := a.bottom.On(); {
	case next == nil:
		a.home = true
	case inBar || !a.bottom.Open():
		w.SetFocus(next.button())
	default:
		a.enterBelow(w)
	}
}

// clusterOf is what the cluster of a tab is called.
func (a *App) clusterOf(t *bottomTab) string {
	kc, ok := a.sh.Snapshot().Context(cluster.ContextID(t.ref.Context))
	if ok {
		t.cluster = kc.DisplayName
		return t.cluster
	}
	return t.cluster + " (not in your kubeconfigs any more)"
}

// nameOf is all there is to say about which tab it is.
func (a *App) nameOf(t *bottomTab) string {
	name := t.what + " of " + t.ref.Name
	if k := t.container(); k != "" {
		name += ", " + k
	}
	return name + ", " + a.clusterOf(t)
}

// bottomRoom is the height that the panel shares with what is above it.
func bottomRoom(w *gui.Window) float32 {
	_, height := w.WindowSize()
	return float32(height) - look.HeaderHeight.Px() - look.StatusBarHeight.Px() - 2
}

// overBottom has the bottom panel below what a function draws, if it leaves room
// for that.
func (a *App) overBottom(w *gui.Window, c *look.Colors, width float32, above func(*gui.Window, *look.Colors) gui.View) gui.View {
	a.dressWindows()
	// A log that somebody put here is read also while it is hidden: its pod may
	// be gone when they look. One of the last run waits for that look.
	for _, t := range a.bottom.Tabs() {
		if t.left = t.left && t.tab != a.belowTab(); t.left {
			t.tab.(*podlogs.View).Model.Rest(true)
		}
	}
	if !a.bottom.Shown() {
		return above(w, c)
	}
	var parts []gui.View
	if a.bottom.Whole {
		a.restPage()
	} else {
		parts = append(parts, above(w, c))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: append(parts, a.bottomPanel(w, c, width)...),
	})
}

// restPage has the page that is not on screen do no more than it must.
func (a *App) restPage() {
	a.release()
	if a.page == nil {
		return
	}
	for _, t := range a.page.open {
		switch t := t.(type) {
		case *panelTab:
			t.rest()
		case *podlogs.View:
			t.Model.Rest(true)
		}
	}
}

func (a *App) bottomPanel(w *gui.Window, c *look.Colors, width float32) []gui.View {
	open := a.bottom.Open()
	content := []gui.View{a.net.part(&part{of: "tabs below", name: "the tabs of the bottom panel", line: true}, func() gui.View { return a.bottomTabBar(w, c, width) })}
	size, height := gui.FillFit, float32(0)
	if open {
		content = append(content, look.Rule(c), a.belowView(w, c, width))
		size, height = gui.FillFixed, a.bottom.Height(bottomRoom(w))
		if a.bottom.Whole {
			size = gui.FillFill
		}
	}
	pane := gui.Column(gui.ContainerCfg{
		ID: bottomPane, Focusable: true, FocusSkip: true, Sizing: size, Height: height, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Radius: gui.NoRadius, Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Bottom panel"}, Content: content,
	})
	if !open || a.bottom.Whole {
		return []gui.View{look.Rule(c), pane}
	}
	return []gui.View{a.bottomGripView(w, c), pane}
}

// belowView is what the tab shows.
func (a *App) belowView(w *gui.Window, c *look.Colors, width float32) gui.View {
	t := a.bottom.On()
	if t == nil {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFill, Padding: look.PadAll(look.PagePad), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Content: []gui.View{
				look.Strong("Nothing is open here", c.Fg, look.TextBody.Set()),
				para("Logs, shells and YAML in this panel stay while you go elsewhere. The button on the tab of an object, Logs, Terminal or YAML, opens it here, and so does the menu of a row in a list.", c.Muted),
			},
		})
	}
	view := a.tabView(w, t.tab, width)
	if a.below.entering && t.HasText() {
		a.below.entering = false
		focusFrom(w, bottomPane, t.tab, a.belowTab)
	}
	return view
}

// bottomTabBar has the tabs, and what can be done with the panel.
func (a *App) bottomTabBar(w *gui.Window, c *look.Colors, width float32) gui.View {
	tabs := a.bottom.Tabs()
	label, icon := "Open the bottom panel", gui.IconArrowUp
	var tools []look.Button
	if a.bottom.Open() {
		label, icon = "Close the bottom panel to its tabs", gui.IconArrowDown
		if len(tabs) == 0 {
			label = "Close the bottom panel"
		}
		says := "Give the bottom panel all the room"
		if a.bottom.Whole {
			says = "Give the list its room back"
		}
		tools = append(tools, look.Button{ID: bottomID + "whole", Icon: gui.IconExpand, Says: says, On: a.bottom.Whole, Bare: true, Do: a.wholeBottom})
	}
	tools = append(tools, look.Button{ID: bottomID + "open", Icon: icon, Says: label, Bare: true, Do: func(w *gui.Window) { a.openBottom(w, !a.bottom.Open()) }})
	room, gap := width-look.SpaceS.Px(), look.SpaceXS
	views := []gui.View{nil}
	for _, b := range tools {
		room -= b.Width(w) + gap.Px()
		views = append(views, b.View(c))
	}
	size := belowTabWidth(room, len(tabs))
	items := make([]gui.View, len(tabs))
	for i, t := range tabs {
		items[i] = a.bottomTabView(w, c, t, size)
	}
	if on := a.bottom.On(); on != a.below.revealed {
		a.below.revealed = on
		at := float32(slices.Index(tabs, on))
		w.QueueCommand(func(w *gui.Window) {
			from := -w.ScrollHorizontalOffset(bottomTabs)
			w.ScrollHorizontalTo(bottomTabs, -min(max(from, (at+1)*size-room), at*size))
			w.InvalidateLayout()
		})
	}
	views[0] = gui.Row(gui.ContainerCfg{
		ID: bottomTabs, Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Scrollable: true, ScrollMode: gui.ScrollHorizontalOnly, ScrollbarCfgX: &gui.ScrollbarCfg{Overflow: gui.ScrollbarHidden},
		A11YRole: gui.AccessRoleTab, A11YCfg: gui.A11YCfg{A11YLabel: "Tabs of the bottom panel"}, Content: items,
	})
	return belowBar(c, views)
}

// belowBar has the tabs of the bottom panel and the buttons beside them.
func belowBar(c *look.Colors, content []gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: bottomID + "bar", Sizing: gui.FillFixed, Height: look.BelowTabHeight.Px(), Color: c.Surface, Padding: gui.NewPadding(0, look.SpaceS.Px(), 0, 0), Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder,
		Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Content: content,
	})
}

// belowTabWidth is how wide each of n tabs is there.
func belowTabWidth(room float32, n int) float32 {
	return min(max(room/float32(max(n, 1)), look.BelowTabLeast.Px()), look.BelowTabMost.Px())
}

func (a *App) bottomTabView(w *gui.Window, c *look.Colors, t *bottomTab, width float32) gui.View {
	says, n := a.nameOf(t), strconv.Itoa(t.n)
	return belowTab{
		id: t.button(), icon: t.icon, kind: t.what + ": ", name: t.ref.Name, says: says, where: strings.TrimPrefix(says, t.what+" of "+t.ref.Name+", "), on: t == a.bottom.On(), open: a.bottom.Open(),
		buttons: []gui.View{
			a.tabButton(w, c, bottomID+"out-"+n, gui.IconBrowser, "Open "+says+", in a window of its own", "pop-out", func(w *gui.Window) { a.popTab(w, t) }),
			a.tabButton(w, c, bottomID+"close-"+n, gui.IconClose, "Close "+says, "close-bottom-tab", func(w *gui.Window) { a.closeBelow(w, t) }),
		},
		do: func(w *gui.Window) { a.goBelow(w, t) },
	}.view(w, c, width)
}

// belowTab is how a tab of the bottom panel looks.
type belowTab struct {
	id, icon string
	// kind and name are what it is of, where the rest, and says all of it.
	kind, name, where, says string
	// on: it is the one that is shown, if the panel is open.
	on, open bool
	buttons  []gui.View
	do       func(*gui.Window)
}

func (t belowTab) view(w *gui.Window, c *look.Colors, width float32) gui.View {
	line, ink, ground, state := c.Surface, c.Muted, c.Surface, gui.AccessStateNone
	if t.on {
		ink, state = c.Fg, gui.AccessStateSelected
		if t.open {
			line, ground = c.Accent, c.Bg
		}
	}
	size, pad, gap, edge := look.BelowTabText.Set(), look.BelowTabPadX.Px(), look.BelowTabGap.Px(), look.SpaceXS.Px()
	wide := func(s string) float32 { return look.TextWidth(w, s, size, false) }
	button := width - 2*edge - float32(len(t.buttons))*(iconRoom(look.TabButtonIcon)+2*look.TabButtonPad.Px()+2*look.TabButtonBorder.Set())
	room, tip := button-2*pad-2-iconRoom(look.BelowTabIcon)-gap, ""
	// A name that is cut is whole in a tooltip.
	if wide(t.kind+t.name) > room {
		t.kind = "" // the icon says it
	}
	object := t.kind + look.CutMiddle(w, t.name, size, false, room)
	left := room - wide(object) - gap
	where := look.Cut(w, t.where, size, false, max(left, 0))
	if object != t.kind+t.name || where != t.where {
		tip = t.says
	}
	label := []gui.View{look.Icon(t.icon, ink, look.BelowTabIcon.Set()), look.Text(object, ink, size)}
	if left > look.Px(34) {
		label = append(label, look.Text(where, c.Muted, size))
	}
	clear := ground.WithOpacity(0)
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFill, Width: width, Color: ground, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFill, Padding: gui.PadVH(0, edge), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: append([]gui.View{
					look.Tip(w, t.id, tip, gui.Button(gui.ButtonCfg{
						ID: t.id, Sizing: gui.FixedFit, Width: button, Padding: gui.PadVH(look.SpaceXS.Px(), pad), SizeBorder: gui.BorderPx(1), Radius: look.TabRadius.Radius(), HAlign: gui.Some(gui.HAlignLeft), A11YRole: gui.AccessRoleTabItem, A11YState: state,
						Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
						A11YCfg: gui.A11YCfg{A11YLabel: t.says},
						Content: []gui.View{gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FitFit, Spacing: look.BelowTabGap.Gap(), VAlign: gui.VAlignMiddle, Content: label}))},
						OnClick: func(ctx gui.EventCtx) {
							t.do(ctx.Window)
							ctx.Consume()
						},
					})),
				}, t.buttons...),
			}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: look.TabLine.Set(), Color: line, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius}),
		},
	})
}

// bottomGripView is the edge of the panel, to size it by with the mouse or the
// keyboard.
func (a *App) bottomGripView(w *gui.Window, c *look.Colors) gui.View {
	color := c.Border
	if a.grip == bottomGrip || w.IsFocus(bottomGrip) {
		color = c.Accent
	}
	return gui.Column(gui.ContainerCfg{
		ID: bottomGrip, Focusable: true, Sizing: gui.FillFixed, Height: look.Px(gripWidth), Color: c.Bg, Padding: gui.PadVH((look.Px(gripWidth)-1)/2, 0),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Hover: gui.HoverStyle{Color: c.Accent, Cursor: gui.CursorResizeNS}, A11YRole: gui.AccessRoleSplitter,
		A11YCfg: gui.A11YCfg{
			A11YLabel:       "Height of the bottom panel",
			A11YDescription: strconv.Itoa(int(a.bottom.Height(bottomRoom(w)))) + " pixels. Up and Down change it",
		},
		Content: []gui.View{box(gui.FillFill, color)},
		OnMouseDown: a.drags(bottomGrip, func(e *gui.Event) {
			_, height := w.WindowSize()
			a.bottom.SetHeight(float32(height)-look.StatusBarHeight.Px()-1-e.MouseY-look.Px(gripWidth)/2, bottomRoom(w))
		}),
	})
}

// canSizeBottom says whether the panel takes room that it could have more of.
func (a *App) canSizeBottom() bool { return a.bottom.Open() }

// sizeBottom makes the panel higher or lower.
func (a *App) sizeBottom(w *gui.Window, by float32) {
	room := bottomRoom(w)
	a.bottom.SetHeight(a.bottom.Height(room)+by, room)
}

// onBottomKey has the keys in the panel that nothing in its tab took.
func (a *App) onBottomKey(e *gui.Event, w *gui.Window) bool {
	id := w.FocusID()
	if e.Modifiers == 0 && (id == bottomGrip && a.onGripKey(e.KeyCode, w) || strings.HasPrefix(id, bottomTabID) && a.onBottomTabKey(e.KeyCode, w)) {
		w.InvalidateLayout()
		return true
	}
	return a.belowTab().Shortcut(e, w)
}

func (a *App) onGripKey(k gui.KeyCode, w *gui.Window) bool {
	switch room := bottomRoom(w); k {
	case gui.KeyUp:
		a.sizeBottom(w, bottom.Step)
	case gui.KeyDown:
		a.sizeBottom(w, -bottom.Step)
	case gui.KeyHome:
		a.bottom.SetHeight(room, room)
	case gui.KeyEnd:
		a.bottom.SetHeight(0, room)
	default:
		return false
	}
	return true
}

// onBottomTabKey handles the keys on the tabs: the arrows go from one to the
// next, and the keyboard stays there.
func (a *App) onBottomTabKey(k gui.KeyCode, w *gui.Window) bool {
	tabs := a.bottom.Tabs()
	at := slices.IndexFunc(tabs, func(t *bottomTab) bool { return t.button() == w.FocusID() })
	if at < 0 {
		return false
	}
	switch k {
	case gui.KeyLeft:
		at = max(at-1, 0)
	case gui.KeyRight:
		at = min(at+1, len(tabs)-1)
	case gui.KeyHome:
		at = 0
	case gui.KeyEnd:
		at = len(tabs) - 1
	case gui.KeyDelete:
		a.closeBelow(w, tabs[at])
		return true
	default:
		return false
	}
	a.bottom.Choose(tabs[at])
	w.SetFocus(tabs[at].button())
	return true
}

// leaveBottom is Escape: the panel gives back the room of the list, and then the
// keyboard.
func (a *App) leaveBottom(w *gui.Window) {
	switch {
	case a.belowTab().Escape(w):
	case a.bottom.Whole:
		a.wholeBottom(w)
	default:
		a.home = true
	}
}
