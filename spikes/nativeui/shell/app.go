package shell

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// ConnState is a context's connection as the header dot shows it.
type ConnState int

const (
	Disconnected ConnState = iota
	Connecting
	Connected
	ConnError
)

func (s ConnState) String() string {
	return [...]string{"disconnected", "connecting", "connected", "error"}[s]
}

// Conn is a context's connection and what was loaded once connected.
type Conn struct {
	State      ConnState
	Err        string
	Namespaces []string
	Kinds      map[string]Kind
	Served     map[string]bool
	Sidebar    []SidebarGroup
}

// Tab is one open page.
type Tab struct {
	ID    int
	Route Route
	Hist  History
}

// Sidebar sizes (frontend/src/lib/stores/session.svelte.ts).
const (
	SidebarMin     = 180
	SidebarMax     = 480
	SidebarDefault = 240
)

// Bottom panel sizes (bottom-panel.svelte.ts): the max is 0.8 of the
// window height.
const (
	PanelMin     = 120
	PanelDefault = 300
)

// PanelKind is a bottom panel tab's content.
type PanelKind int

const (
	PanelLogs PanelKind = iota
	PanelTerminal
	PanelYAML
)

// PanelTab is one bottom panel tab (PanelTab in bottom-panel.svelte.ts).
type PanelTab struct {
	ID        int
	Kind      PanelKind
	Context   string
	GVR       string
	Namespace string
	Name      string
	Container string
	PoppedOut bool
}

// Title is the tab's label.
func (p PanelTab) Title() string {
	k := [...]string{"Logs", "Shell", "YAML"}[p.Kind]
	return k + ": " + p.Name
}

// Panel is the bottom panel.
type Panel struct {
	Collapsed bool
	Height    int
	Tabs      []PanelTab
	Active    int // index into Tabs, -1 none
}

// Confirm is a pending confirmation dialog (DeleteConfirmDialog): Typed,
// when set, must be typed to enable the action.
type Confirm struct {
	Title, Body string
	Typed       string
	Action      string // button label
	Destructive bool
	Run         func()
}

// App is the client state. Every method runs on the UI thread; Post moves
// a goroutine's result there and Changed asks for a redraw.
type App struct {
	be      Backend
	post    func(func())
	changed func()
	Now     func() time.Time

	Contexts []ContextInfo
	Active   string
	conns    map[string]*Conn
	// Selected namespaces per context; empty is all namespaces.
	selected map[string][]string

	Tabs      []Tab
	ActiveTab int
	nextTab   int

	Panel     Panel
	nextPanel int

	SidebarCollapsed bool
	SidebarWidth     int
	Expanded         map[string]bool

	TerminalFontSize int
	Window           Geometry
	WindowH          int

	Toasts     Toasts
	Prefs      Prefs
	SystemDark bool
	Theme      Tokens

	Cmds    *Commands
	Confirm *Confirm
	Palette Palette
	Help    bool
	Hooks   Hooks
}

// New loads the contexts, the settings and the last session.
func New(be Backend, post func(func()), changed func()) (*App, error) {
	a := &App{
		be: be, post: post, changed: changed, Now: time.Now,
		conns: map[string]*Conn{}, selected: map[string][]string{},
		SidebarWidth: SidebarDefault, Expanded: map[string]bool{"Workloads": true},
		Panel:            Panel{Collapsed: true, Height: PanelDefault, Active: -1},
		TerminalFontSize: 13, SystemDark: true,
		Cmds: NewCommands(),
	}
	a.Contexts = be.Contexts()
	p, err := be.Prefs()
	if err != nil {
		return nil, fmt.Errorf("reading settings: %w", err)
	}
	a.applyPrefs(p)
	ui, err := be.UI()
	if err != nil {
		return nil, fmt.Errorf("reading the session: %w", err)
	}
	a.restore(ui)
	return a, nil
}

func (a *App) notify() {
	if a.changed != nil {
		a.changed()
	}
}

// --- contexts ---

// Context returns a context by id.
func (a *App) Context(id string) (ContextInfo, bool) {
	for _, c := range a.Contexts {
		if c.ID == id {
			return c, true
		}
	}
	return ContextInfo{}, false
}

// Label is a context's display name (the id if unknown).
func (a *App) Label(id string) string {
	if c, ok := a.Context(id); ok {
		return c.DisplayName
	}
	return id
}

// Conn is a context's connection state.
func (a *App) Conn(id string) Conn {
	if c, ok := a.conns[id]; ok {
		return *c
	}
	return Conn{}
}

// Activate makes id the active context and connects it if needed; the
// result arrives through Post.
func (a *App) Activate(id string) {
	if _, ok := a.Context(id); !ok {
		a.Toast(ToastError, "Unknown cluster "+id, "")
		return
	}
	a.Active = id
	c := a.conns[id]
	if c == nil {
		c = &Conn{}
		a.conns[id] = c
	}
	if c.State == Connected || c.State == Connecting {
		a.persist()
		a.notify()
		return
	}
	c.State, c.Err = Connecting, ""
	if _, ok := a.selected[id]; !ok {
		if ns := a.be.ActiveNamespace(id); ns != "" {
			a.selected[id] = []string{ns}
		}
	}
	a.persist()
	a.notify()
	go func() {
		err := a.be.Connect(id)
		var ns []string
		var kinds map[string]Kind
		var served map[string]bool
		if err == nil {
			ns, err = a.be.Namespaces(id)
		}
		if err == nil {
			kinds, served, err = a.be.Kinds(id)
		}
		a.post(func() {
			if err != nil {
				c.State, c.Err = ConnError, err.Error()
				a.Toast(ToastError, "Cannot connect to "+a.Label(id), err.Error())
				return
			}
			c.State, c.Namespaces, c.Kinds, c.Served = Connected, ns, kinds, served
			c.Sidebar = BuildSidebar(kinds, served)
			a.notify()
		})
	}()
}

// SelectedNamespaces of the active context; empty is all.
func (a *App) SelectedNamespaces() []string { return a.selected[a.Active] }

// SetNamespaces selects namespaces in the active context. As the app does,
// session.json remembers one namespace, or "" for any other choice.
func (a *App) SetNamespaces(ns []string) {
	ns = slices.Clone(ns)
	slices.Sort(ns)
	ns = slices.Compact(ns)
	a.selected[a.Active] = ns
	keep := ""
	if len(ns) == 1 {
		keep = ns[0]
	}
	if err := a.be.SetActiveNamespace(a.Active, keep); err != nil {
		a.Toast(ToastError, "Saving the namespace failed", err.Error())
	}
	a.notify()
}

// ToggleNamespace adds or removes one namespace from the selection.
func (a *App) ToggleNamespace(ns string) {
	cur := a.SelectedNamespaces()
	if i := slices.Index(cur, ns); i >= 0 {
		a.SetNamespaces(slices.Delete(slices.Clone(cur), i, i+1))
		return
	}
	a.SetNamespaces(append(slices.Clone(cur), ns))
}

// NamespaceLabel is the selector's text.
func (a *App) NamespaceLabel() string {
	ns := a.SelectedNamespaces()
	switch len(ns) {
	case 0:
		return "All Namespaces"
	case 1:
		return ns[0]
	}
	return fmt.Sprintf("%s +%d", ns[0], len(ns)-1)
}

// KindOf is a kind of the active context, with a fallback for unknown ones.
func (a *App) KindOf(ctx, gvr string) Kind {
	if c, ok := a.conns[ctx]; ok {
		if k, ok := c.Kinds[gvr]; ok {
			return k
		}
	}
	return Kind{GVR: gvr}
}

// --- routing and tabs ---

// Route is the active tab's route (Home without tabs).
func (a *App) Route() Route {
	if a.ActiveTab < 0 || a.ActiveTab >= len(a.Tabs) {
		return Route{Kind: RouteHome}
	}
	return a.Tabs[a.ActiveTab].Route
}

// Navigate shows r in the active tab (opening one if none), recording
// history; a cluster route activates its context.
func (a *App) Navigate(r Route) {
	if len(a.Tabs) == 0 {
		a.OpenTab(r)
		return
	}
	t := &a.Tabs[a.ActiveTab]
	if t.Route != r {
		t.Hist.Push(t.Route)
		t.Route = r
	}
	a.routeChanged()
}

// NavigatePath parses and navigates.
func (a *App) NavigatePath(path string) error {
	r, err := ParseRoute(path)
	if err != nil {
		return err
	}
	a.Navigate(r)
	return nil
}

// OpenTab opens r in a new tab, or activates a tab already showing it
// (session.svelte.ts deduplicates the same way).
func (a *App) OpenTab(r Route) {
	for i, t := range a.Tabs {
		if t.Route == r {
			a.ActiveTab = i
			a.routeChanged()
			return
		}
	}
	a.nextTab++
	a.Tabs = append(a.Tabs, Tab{ID: a.nextTab, Route: r})
	a.ActiveTab = len(a.Tabs) - 1
	a.routeChanged()
}

// CloseTab closes tab i, keeping the active tab where it was if it stays.
func (a *App) CloseTab(i int) {
	if i < 0 || i >= len(a.Tabs) {
		return
	}
	a.Tabs = slices.Delete(a.Tabs, i, i+1)
	switch {
	case len(a.Tabs) == 0:
		a.ActiveTab = -1
	case a.ActiveTab > i || a.ActiveTab >= len(a.Tabs):
		a.ActiveTab--
	}
	a.routeChanged()
}

// ActivateTab selects tab i.
func (a *App) ActivateTab(i int) {
	if i >= 0 && i < len(a.Tabs) {
		a.ActiveTab = i
		a.routeChanged()
	}
}

// CycleTab moves to the next (+1) or previous (-1) tab.
func (a *App) CycleTab(step int) {
	if n := len(a.Tabs); n > 0 {
		a.ActivateTab(((a.ActiveTab+step)%n + n) % n)
	}
}

// MoveTab reorders, keeping the active tab active.
func (a *App) MoveTab(from, to int) {
	n := len(a.Tabs)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		return
	}
	activeID := a.Tabs[a.ActiveTab].ID
	t := a.Tabs[from]
	a.Tabs = slices.Delete(a.Tabs, from, from+1)
	a.Tabs = slices.Insert(a.Tabs, to, t)
	for i, x := range a.Tabs {
		if x.ID == activeID {
			a.ActiveTab = i
		}
	}
	a.persist()
	a.notify()
}

// Back and Forward step through the active tab's history.
func (a *App) Back() { a.step(true) }

// Forward undoes Back.
func (a *App) Forward() { a.step(false) }

func (a *App) step(back bool) {
	if len(a.Tabs) == 0 {
		return
	}
	t := &a.Tabs[a.ActiveTab]
	var ok bool
	if back {
		t.Route, ok = t.Hist.Back(t.Route)
	} else {
		t.Route, ok = t.Hist.Forward(t.Route)
	}
	if ok {
		a.routeChanged()
	}
}

// TabTitle is a tab's label: the object's name, the kind, the cluster.
func (a *App) TabTitle(r Route) string {
	switch r.Kind {
	case RouteHome:
		return "Clusters"
	case RouteSettings:
		if r.Section != "" {
			return "Settings: " + r.Section
		}
		return "Settings"
	case RoutePlugins:
		return "Plugins"
	case RouteCluster:
		return a.Label(r.Context)
	case RouteEvents:
		return "Events"
	case RoutePortForwards:
		return "Port Forwards"
	case RouteList:
		return a.KindOf(r.Context, r.GVR).Title()
	case RouteDetail:
		return r.Name
	}
	return "?"
}

func (a *App) routeChanged() {
	r := a.Route()
	if r.Context != "" && r.Context != a.Active {
		a.Activate(r.Context)
		return
	}
	if r.Context != "" {
		if c := a.conns[r.Context]; c == nil || c.State == ConnError {
			a.Activate(r.Context)
			return
		}
	}
	a.persist()
	a.notify()
}

// --- sidebar and panel ---

// ToggleSidebar collapses or expands the sidebar (Ctrl+B).
func (a *App) ToggleSidebar() {
	a.SidebarCollapsed = !a.SidebarCollapsed
	a.persist()
	a.notify()
}

// SetSidebarWidth resizes the sidebar within its limits.
func (a *App) SetSidebarWidth(w int) {
	a.SidebarWidth = min(max(w, SidebarMin), SidebarMax)
	a.persist()
	a.notify()
}

// ToggleGroup expands or collapses a sidebar group.
func (a *App) ToggleGroup(name string) {
	a.Expanded[name] = !a.Expanded[name]
	a.notify()
}

// PanelMax is the panel's height limit for the current window.
func (a *App) PanelMax() int {
	if a.WindowH <= 0 {
		return 1 << 30
	}
	return max(PanelMin, a.WindowH*8/10)
}

// SetPanelHeight resizes the bottom panel within its limits.
func (a *App) SetPanelHeight(h int) {
	a.Panel.Height = min(max(h, PanelMin), a.PanelMax())
	a.notify()
}

// SetWindowHeight records the window height and re-clamps the panel.
func (a *App) SetWindowHeight(h int) {
	a.WindowH = h
	a.Panel.Height = min(max(a.Panel.Height, PanelMin), a.PanelMax())
}

// TogglePanel collapses or expands the bottom panel.
func (a *App) TogglePanel() {
	a.Panel.Collapsed = !a.Panel.Collapsed
	a.notify()
}

// OpenPanelTab opens (or re-activates) a panel tab and expands the panel.
func (a *App) OpenPanelTab(p PanelTab) int {
	for i, t := range a.Panel.Tabs {
		if t.Kind == p.Kind && t.Context == p.Context && t.Namespace == p.Namespace && t.Name == p.Name && t.Container == p.Container {
			a.Panel.Active, a.Panel.Collapsed = i, false
			a.notify()
			return t.ID
		}
	}
	a.nextPanel++
	p.ID = a.nextPanel
	a.Panel.Tabs = append(a.Panel.Tabs, p)
	a.Panel.Active, a.Panel.Collapsed = len(a.Panel.Tabs)-1, false
	a.notify()
	return p.ID
}

// ClosePanelTab closes a panel tab by id; the last one collapses the panel.
func (a *App) ClosePanelTab(id int) {
	for i, t := range a.Panel.Tabs {
		if t.ID != id {
			continue
		}
		a.Panel.Tabs = slices.Delete(a.Panel.Tabs, i, i+1)
		if a.Panel.Active >= len(a.Panel.Tabs) || a.Panel.Active > i {
			a.Panel.Active--
		}
		if len(a.Panel.Tabs) == 0 {
			a.Panel.Collapsed = true
		}
		a.notify()
		return
	}
}

// SetPoppedOut marks a panel tab as shown in its own window.
func (a *App) SetPoppedOut(id int, on bool) {
	for i := range a.Panel.Tabs {
		if a.Panel.Tabs[i].ID == id {
			a.Panel.Tabs[i].PoppedOut = on
		}
	}
	a.notify()
}

// ActivePanelTab is the shown panel tab.
func (a *App) ActivePanelTab() (PanelTab, bool) {
	if a.Panel.Active < 0 || a.Panel.Active >= len(a.Panel.Tabs) {
		return PanelTab{}, false
	}
	return a.Panel.Tabs[a.Panel.Active], true
}

// --- toasts, dialogs ---

// Toast shows a notification.
func (a *App) Toast(level ToastLevel, msg, details string) {
	a.Toasts.Add(level, msg, details, a.Now())
	a.notify()
}

// Tick expires toasts; the host calls it on a timer (it returns when the
// next is due, zero for none).
func (a *App) Tick() time.Time {
	changed, next := a.Toasts.Expire(a.Now())
	if changed {
		a.notify()
	}
	return next
}

// AskConfirm opens a confirmation dialog.
func (a *App) AskConfirm(c Confirm) {
	a.Confirm = &c
	a.notify()
}

// Allowed reports whether the dialog's action may run with typed.
func (c *Confirm) Allowed(typed string) bool {
	return c.Typed == "" || strings.TrimSpace(typed) == c.Typed
}

// ResolveConfirm closes the dialog, running its action when ok.
func (a *App) ResolveConfirm(ok bool, typed string) {
	c := a.Confirm
	if c == nil {
		return
	}
	if ok && !c.Allowed(typed) {
		return
	}
	a.Confirm = nil
	if ok && c.Run != nil {
		c.Run()
	}
	a.notify()
}

// --- settings and theme ---

func (a *App) applyPrefs(p Prefs) {
	a.Prefs = p
	a.Theme = ResolveTheme(p.Theme, a.SystemDark, p.AccentColor)
	for _, err := range a.Cmds.SetOverrides(p.Keybindings) {
		a.Toasts.Add(ToastError, "Keybinding ignored", err.Error(), a.Now())
	}
}

// UpdatePrefs edits the settings and writes config.json; on failure the
// old settings stay.
func (a *App) UpdatePrefs(fn func(*Prefs)) error {
	p := a.Prefs
	p.Keybindings = cloneMap(p.Keybindings)
	fn(&p)
	if err := a.be.SetPrefs(p); err != nil {
		a.Toast(ToastError, "Saving settings failed", err.Error())
		return err
	}
	a.applyPrefs(p)
	a.notify()
	return nil
}

// SetSystemDark is the desktop's colour-scheme preference changing.
func (a *App) SetSystemDark(dark bool) {
	a.SystemDark = dark
	a.applyPrefs(a.Prefs)
	a.notify()
}

// CycleTheme steps system, light, dark.
func (a *App) CycleTheme() {
	next := map[string]string{"system": "light", "": "light", "light": "dark", "dark": "system"}
	_ = a.UpdatePrefs(func(p *Prefs) { p.Theme = next[p.Theme] })
}

// FontSize is the UI font size (config.FontSize, default 13).
func (a *App) FontSize() int {
	if a.Prefs.FontSize == 0 {
		return 13
	}
	return a.Prefs.FontSize
}

func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// --- session ---

// SetWindow records the window's geometry for the next start.
func (a *App) SetWindow(g Geometry) {
	if g == a.Window {
		return
	}
	a.Window = g
	a.persist()
}

// SetTerminalFontSize is the font size shared by terminal and logs.
func (a *App) SetTerminalFontSize(px int) {
	a.TerminalFontSize = min(max(px, 8), 24)
	a.persist()
	a.notify()
}

func (a *App) persist() {
	ui := UIState{
		ActiveTab: a.ActiveTab, SidebarCollapsed: a.SidebarCollapsed, SidebarWidth: a.SidebarWidth,
		TerminalFontSize: a.TerminalFontSize, Window: a.Window, LastContext: a.Active,
	}
	for _, t := range a.Tabs {
		ui.Tabs = append(ui.Tabs, tabState(t.Route))
	}
	if err := a.be.SaveUI(ui); err != nil {
		a.Toasts.Add(ToastError, "Saving the session failed", err.Error(), a.Now())
	}
}

// tabState maps a route onto session.TabState, which has no path: routes
// outside a cluster keep their path in GVR with no context.
func tabState(r Route) TabState {
	switch r.Kind {
	case RouteCluster, RouteList, RouteDetail:
		return TabState{Context: r.Context, GVR: r.GVR, Namespace: r.Namespace, Name: r.Name}
	}
	return TabState{GVR: r.Path()}
}

func routeOf(t TabState) (Route, bool) {
	if t.Context == "" {
		r, err := ParseRoute(t.GVR)
		return r, err == nil
	}
	switch {
	case t.Name != "":
		return Route{Kind: RouteDetail, Context: t.Context, GVR: t.GVR, Namespace: t.Namespace, Name: t.Name}, true
	case t.GVR != "":
		return Route{Kind: RouteList, Context: t.Context, GVR: t.GVR}, true
	}
	return Route{Kind: RouteCluster, Context: t.Context}, true
}

func (a *App) restore(ui UIState) {
	a.SidebarCollapsed = ui.SidebarCollapsed
	if ui.SidebarWidth > 0 {
		a.SidebarWidth = min(max(ui.SidebarWidth, SidebarMin), SidebarMax)
	}
	if ui.TerminalFontSize > 0 {
		a.TerminalFontSize = ui.TerminalFontSize
	}
	a.Window = ui.Window
	a.ActiveTab = -1
	for _, ts := range ui.Tabs {
		r, ok := routeOf(ts)
		if !ok {
			continue
		}
		if _, known := a.Context(r.Context); r.Context != "" && !known {
			continue
		}
		a.nextTab++
		a.Tabs = append(a.Tabs, Tab{ID: a.nextTab, Route: r})
	}
	if len(a.Tabs) > 0 {
		a.ActiveTab = min(max(ui.ActiveTab, 0), len(a.Tabs)-1)
	}
	if _, ok := a.Context(ui.LastContext); ok {
		a.Active = ui.LastContext
	}
}

// Start connects what the session left open: the active tab's context, or
// the startup behaviour's cluster. The caller runs it once the UI is up.
func (a *App) Start() {
	r := a.Route()
	switch {
	case r.Context != "":
		a.Activate(r.Context)
	case a.Prefs.StartupBehavior == "specific" && a.Prefs.StartupCluster != "":
		if _, ok := a.Context(a.Prefs.StartupCluster); ok {
			a.Navigate(Route{Kind: RouteCluster, Context: a.Prefs.StartupCluster})
		}
	case a.Prefs.StartupBehavior != "chooser" && a.Active != "":
		a.Navigate(Route{Kind: RouteCluster, Context: a.Active})
	default:
		if len(a.Tabs) == 0 {
			a.OpenTab(Route{Kind: RouteHome})
		}
	}
}
