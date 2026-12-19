package shell

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// fakeBackend is an in-memory Backend; the klados one is tested in
// shell/demo/kbackend against the real services.
type fakeBackend struct {
	mu       sync.Mutex
	contexts []ContextInfo
	failing  map[string]error
	prefs    Prefs
	ui       UIState
	saves    int
	ns       map[string]string
	prefsErr error
}

func newFake() *fakeBackend {
	return &fakeBackend{
		contexts: []ContextInfo{
			{ID: "k0000000001", Name: "prod", DisplayName: "prod · a.yaml"},
			{ID: "k0000000002", Name: "prod", DisplayName: "prod · b.yaml"},
			{ID: "k0000000003", Name: "broken", DisplayName: "broken"},
		},
		failing: map[string]error{"k0000000003": errors.New("dial tcp: connection refused")},
		ns:      map[string]string{},
	}
}

func (f *fakeBackend) Contexts() []ContextInfo { return f.contexts }
func (f *fakeBackend) Connect(id string) error { return f.failing[id] }
func (f *fakeBackend) Namespaces(string) ([]string, error) {
	return []string{"default", "kube-system", "team-a"}, nil
}
func (f *fakeBackend) Kinds(string) (map[string]Kind, map[string]bool, error) {
	k := map[string]Kind{
		"core.v1.pods":                    {GVR: "core.v1.pods", Kind: "Pod", Described: true},
		"apps.v1.deployments":             {GVR: "apps.v1.deployments", Kind: "Deployment", Described: true},
		"helm.releases":                   {GVR: "helm.releases", Kind: "Release", GroupLabel: "Helm", Described: true},
		"cert-manager.io.v1.certificates": {GVR: "cert-manager.io.v1.certificates", Kind: "Certificate"},
	}
	return k, map[string]bool{"core.v1.pods": true, "apps.v1.deployments": true, "cert-manager.io.v1.certificates": true}, nil
}
func (f *fakeBackend) ActiveNamespace(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ns[id]
}
func (f *fakeBackend) SetActiveNamespace(id, ns string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ns[id] = ns
	return nil
}
func (f *fakeBackend) Prefs() (Prefs, error) { return f.prefs, nil }
func (f *fakeBackend) SetPrefs(p Prefs) error {
	if f.prefsErr != nil {
		return f.prefsErr
	}
	f.prefs = p
	return nil
}
func (f *fakeBackend) UI() (UIState, error) { return f.ui, nil }
func (f *fakeBackend) SaveUI(u UIState) error {
	f.ui = u
	f.saves++
	return nil
}

// loop is the test's UI thread: Post queues, run executes until cond.
type loop struct{ ch chan func() }

func newLoop() *loop           { return &loop{ch: make(chan func(), 64)} }
func (l *loop) post(fn func()) { l.ch <- fn }
func (l *loop) run(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case fn := <-l.ch:
			fn()
		case <-deadline:
			t.Fatal("condition not reached")
		}
	}
}

func newApp(t *testing.T, be *fakeBackend) (*App, *loop, *int) {
	t.Helper()
	l := newLoop()
	redraws := new(int)
	a, err := New(be, l.post, func() { *redraws++ })
	testza.AssertNoError(t, err)
	a.RegisterDefaults()
	return a, l, redraws
}

func TestActivateConnectsAndBuildsSidebar(t *testing.T) {
	be := newFake()
	a, l, _ := newApp(t, be)
	a.Navigate(Route{Kind: RouteList, Context: "k0000000001", GVR: "core.v1.pods"})
	testza.AssertEqual(t, "k0000000001", a.Active)
	testza.AssertEqual(t, Connecting, a.Conn("k0000000001").State)
	l.run(t, func() bool { return a.Conn("k0000000001").State == Connected })
	c := a.Conn("k0000000001")
	testza.AssertEqual(t, []string{"default", "kube-system", "team-a"}, c.Namespaces)
	names := []string{}
	for _, g := range c.Sidebar {
		names = append(names, g.Name)
	}
	testza.AssertEqual(t, []string{"Workloads", "Networking", "Config", "Storage", "Cluster", "RBAC", "Helm", "Custom Resources"}, names)
	testza.AssertEqual(t, "Pods", a.TabTitle(a.Route()))
	testza.AssertEqual(t, "prod · a.yaml", a.Label("k0000000001"))
}

func TestConnectFailureToasts(t *testing.T) {
	be := newFake()
	a, l, _ := newApp(t, be)
	a.Navigate(Route{Kind: RouteCluster, Context: "k0000000003"})
	l.run(t, func() bool { return a.Conn("k0000000003").State == ConnError })
	testza.AssertContains(t, a.Conn("k0000000003").Err, "refused")
	ts := a.Toasts.List()
	testza.AssertLen(t, ts, 1)
	testza.AssertEqual(t, ToastError, ts[0].Level)
	// Navigating there again retries.
	be.failing = nil
	a.Navigate(Route{Kind: RouteHome})
	a.Navigate(Route{Kind: RouteCluster, Context: "k0000000003"})
	l.run(t, func() bool { return a.Conn("k0000000003").State == Connected })
}

func TestNamespaceSelection(t *testing.T) {
	be := newFake()
	be.ns["k0000000001"] = "team-a"
	a, l, _ := newApp(t, be)
	a.Activate("k0000000001")
	l.run(t, func() bool { return a.Conn("k0000000001").State == Connected })
	// session.json's namespace is restored as the selection.
	testza.AssertEqual(t, []string{"team-a"}, a.SelectedNamespaces())
	a.ToggleNamespace("default")
	testza.AssertEqual(t, []string{"default", "team-a"}, a.SelectedNamespaces())
	testza.AssertEqual(t, "default +1", a.NamespaceLabel())
	// Two selected: session.json keeps "" as the app does.
	testza.AssertEqual(t, "", be.ns["k0000000001"])
	a.ToggleNamespace("team-a")
	testza.AssertEqual(t, "default", be.ns["k0000000001"])
	a.SetNamespaces(nil)
	testza.AssertEqual(t, "All Namespaces", a.NamespaceLabel())
	// Selections are per context.
	a.Activate("k0000000002")
	testza.AssertLen(t, a.SelectedNamespaces(), 0)
}

func TestTabsOpenDedupeCloseMoveHistory(t *testing.T) {
	be := newFake()
	a, l, _ := newApp(t, be)
	pods := Route{Kind: RouteList, Context: "k0000000001", GVR: "core.v1.pods"}
	deps := Route{Kind: RouteList, Context: "k0000000001", GVR: "apps.v1.deployments"}
	pod := Route{Kind: RouteDetail, Context: "k0000000001", GVR: "core.v1.pods", Namespace: "default", Name: "web-1"}
	a.OpenTab(pods)
	l.run(t, func() bool { return a.Conn("k0000000001").State == Connected })
	a.OpenTab(deps)
	a.OpenTab(Route{Kind: RouteSettings})
	testza.AssertLen(t, a.Tabs, 3)
	a.OpenTab(pods) // dedupe
	testza.AssertLen(t, a.Tabs, 3)
	testza.AssertEqual(t, 0, a.ActiveTab)
	a.Navigate(pod)
	testza.AssertEqual(t, "web-1", a.TabTitle(a.Route()))
	a.Back()
	testza.AssertEqual(t, pods, a.Route())
	a.Forward()
	testza.AssertEqual(t, pod, a.Route())
	// Move the active tab to the end; it stays active.
	a.MoveTab(0, 2)
	testza.AssertEqual(t, 2, a.ActiveTab)
	testza.AssertEqual(t, pod, a.Route())
	a.CycleTab(1)
	testza.AssertEqual(t, 0, a.ActiveTab)
	a.CloseTab(0)
	testza.AssertEqual(t, 0, a.ActiveTab)
	testza.AssertEqual(t, Route{Kind: RouteSettings}, a.Route())
	a.CloseTab(1)
	a.CloseTab(0)
	testza.AssertEqual(t, -1, a.ActiveTab)
	testza.AssertEqual(t, RouteHome, a.Route().Kind)
}

func TestSessionRoundTrip(t *testing.T) {
	be := newFake()
	a, l, _ := newApp(t, be)
	a.OpenTab(Route{Kind: RouteDetail, Context: "k0000000002", GVR: "core.v1.nodes", Name: "node-a"})
	l.run(t, func() bool { return a.Conn("k0000000002").State == Connected })
	a.OpenTab(Route{Kind: RouteSettings, Section: "appearance"})
	a.OpenTab(Route{Kind: RouteList, Context: "k0000000002", GVR: "core.v1.pods"})
	a.ActivateTab(1)
	a.SetSidebarWidth(1000)
	testza.AssertEqual(t, SidebarMax, a.SidebarWidth)
	a.ToggleSidebar()
	a.SetWindow(Geometry{X: 10, Y: 20, W: 1400, H: 900})
	a.SetTerminalFontSize(15)

	// A context that is gone drops its tab on restore.
	be.ui.Tabs = append(be.ui.Tabs, TabState{Context: "kgone000000", GVR: "core.v1.pods"})
	b, _, _ := newApp(t, be)
	testza.AssertLen(t, b.Tabs, 3)
	testza.AssertEqual(t, 1, b.ActiveTab)
	testza.AssertEqual(t, Route{Kind: RouteSettings, Section: "appearance"}, b.Route())
	testza.AssertEqual(t, Route{Kind: RouteDetail, Context: "k0000000002", GVR: "core.v1.nodes", Name: "node-a"}, b.Tabs[0].Route)
	testza.AssertTrue(t, b.SidebarCollapsed)
	testza.AssertEqual(t, SidebarMax, b.SidebarWidth)
	testza.AssertEqual(t, Geometry{X: 10, Y: 20, W: 1400, H: 900}, b.Window)
	testza.AssertEqual(t, 15, b.TerminalFontSize)
	testza.AssertEqual(t, "k0000000002", b.Active)
}

func TestStartupBehaviour(t *testing.T) {
	be := newFake()
	be.prefs.StartupBehavior = "specific"
	be.prefs.StartupCluster = "k0000000002"
	a, l, _ := newApp(t, be)
	a.Start()
	testza.AssertEqual(t, Route{Kind: RouteCluster, Context: "k0000000002"}, a.Route())
	l.run(t, func() bool { return a.Conn("k0000000002").State == Connected })

	be2 := newFake()
	be2.prefs.StartupBehavior = "chooser"
	b, _, _ := newApp(t, be2)
	b.Start()
	testza.AssertEqual(t, RouteHome, b.Route().Kind)
}

func TestBottomPanel(t *testing.T) {
	a, _, _ := newApp(t, newFake())
	a.SetWindowHeight(1000)
	testza.AssertTrue(t, a.Panel.Collapsed)
	id := a.OpenPanelTab(PanelTab{Kind: PanelLogs, Context: "k", Namespace: "ns", Name: "web-1"})
	testza.AssertFalse(t, a.Panel.Collapsed)
	again := a.OpenPanelTab(PanelTab{Kind: PanelLogs, Context: "k", Namespace: "ns", Name: "web-1"})
	testza.AssertEqual(t, id, again)
	sh := a.OpenPanelTab(PanelTab{Kind: PanelTerminal, Context: "k", Namespace: "ns", Name: "web-1", Container: "app"})
	testza.AssertEqual(t, 1, a.Panel.Active)
	testza.AssertEqual(t, "Shell: web-1", a.Panel.Tabs[1].Title())
	a.SetPanelHeight(5000)
	testza.AssertEqual(t, 800, a.Panel.Height)
	a.SetPanelHeight(10)
	testza.AssertEqual(t, PanelMin, a.Panel.Height)
	a.SetPanelHeight(400)
	a.SetWindowHeight(300) // shrinking the window shrinks the panel to 0.8 of it
	testza.AssertEqual(t, 240, a.Panel.Height)
	a.SetPoppedOut(sh, true)
	testza.AssertTrue(t, a.Panel.Tabs[1].PoppedOut)
	a.ClosePanelTab(sh)
	a.ClosePanelTab(id)
	testza.AssertTrue(t, a.Panel.Collapsed)
	_, ok := a.ActivePanelTab()
	testza.AssertFalse(t, ok)
}

func TestToasts(t *testing.T) {
	a, _, _ := newApp(t, newFake())
	now := time.Unix(1000, 0)
	a.Now = func() time.Time { return now }
	a.Toast(ToastInfo, "one", "")
	now = now.Add(2 * time.Second)
	a.Toast(ToastSuccess, "two", "")
	id := a.Toasts.List()[1].ID
	a.Toasts.SetHovered(id, true, now)
	now = now.Add(4 * time.Second)
	next := a.Tick()
	testza.AssertLen(t, a.Toasts.List(), 1) // "one" expired, "two" is hovered
	testza.AssertTrue(t, next.IsZero())
	a.Toasts.SetHovered(id, false, now)
	testza.AssertEqual(t, now.Add(ToastTTL), a.Tick())
	now = now.Add(ToastTTL)
	a.Tick()
	testza.AssertLen(t, a.Toasts.List(), 0)
	for i := range 8 {
		a.Toast(ToastError, string(rune('a'+i)), "")
	}
	testza.AssertLen(t, a.Toasts.List(), maxToasts)
	testza.AssertEqual(t, "h", a.Toasts.List()[maxToasts-1].Message)
}

func TestConfirm(t *testing.T) {
	a, _, _ := newApp(t, newFake())
	ran := 0
	a.AskConfirm(Confirm{Title: "Delete namespace", Typed: "team-a", Run: func() { ran++ }})
	a.ResolveConfirm(true, "team-b")
	testza.AssertNotNil(t, a.Confirm)
	testza.AssertEqual(t, 0, ran)
	a.ResolveConfirm(true, " team-a ")
	testza.AssertNil(t, a.Confirm)
	testza.AssertEqual(t, 1, ran)
	a.AskConfirm(Confirm{Title: "Delete pod", Run: func() { ran++ }})
	a.ResolveConfirm(false, "")
	testza.AssertEqual(t, 1, ran)
}

func TestSettingsFieldsAndTheme(t *testing.T) {
	be := newFake()
	a, _, _ := newApp(t, be)
	testza.AssertTrue(t, a.Theme.Dark) // system, and the system is dark by default
	fields := map[string]Field{}
	kinds := map[FieldKind]bool{}
	for _, f := range a.SettingsFields() {
		fields[f.ID] = f
		kinds[f.Kind] = true
	}
	testza.AssertLen(t, kinds, 7) // one of every control kind
	testza.AssertNoError(t, a.SetField(fields["theme"], "light"))
	testza.AssertFalse(t, a.Theme.Dark)
	testza.AssertEqual(t, "light", be.prefs.Theme)
	testza.AssertNotNil(t, a.SetField(fields["theme"], "sepia"))
	testza.AssertNotNil(t, a.SetField(fields["fontSize"], "99"))
	testza.AssertNoError(t, a.SetField(fields["fontSize"], "16"))
	testza.AssertEqual(t, 16, a.FontSize())
	testza.AssertNoError(t, a.SetField(fields["accent"], "#ec4899"))
	testza.AssertEqual(t, uint32(0xec4899), a.Theme.Accent)
	testza.AssertNotNil(t, a.SetField(fields["accent"], "pink"))
	testza.AssertNoError(t, a.SetField(fields["readOnly"], "true"))
	testza.AssertTrue(t, be.prefs.ReadOnly)
	testza.AssertNotNil(t, a.SetField(fields["volumeImage"], "busy box"))
	testza.AssertNoError(t, a.SetField(fields["volumeDeadline"], "600"))
	testza.AssertEqual(t, "600", fields["volumeDeadline"].Get(a.Prefs))
	a.CycleTheme()
	testza.AssertEqual(t, "dark", a.Prefs.Theme)
	a.SetSystemDark(false)
	testza.AssertTrue(t, a.Theme.Dark) // explicit dark ignores the system
	// A failed write keeps the old settings.
	be.prefsErr = errors.New("disk full")
	testza.AssertNotNil(t, a.SetField(fields["compactRows"], "true"))
	testza.AssertFalse(t, a.Prefs.CompactRows)
}

func TestPaletteKeyboardOnly(t *testing.T) {
	be := newFake()
	a, l, _ := newApp(t, be)
	a.Navigate(Route{Kind: RouteCluster, Context: "k0000000001"})
	l.run(t, func() bool { return a.Conn("k0000000001").State == Connected })
	ch, _ := ParseChord("Control+k")
	cmd, ok := a.Cmds.Lookup(ch, true) // global: works from a text field
	testza.AssertTrue(t, ok)
	cmd.Run()
	testza.AssertTrue(t, a.Palette.Open)
	testza.AssertGreater(t, len(a.Palette.Results), 10)
	a.SetPaletteQuery("depl")
	testza.AssertEqual(t, "Deployments", a.Palette.Results[0].Title)
	a.SetPaletteQuery("swb")
	testza.AssertEqual(t, "Switch to prod · b.yaml", a.Palette.Results[0].Title)
	a.SetPaletteQuery("pods")
	testza.AssertEqual(t, "Pods", a.Palette.Results[0].Title)
	a.MovePalette(-1) // wraps to the last
	a.MovePalette(1)
	a.RunPalette(-1)
	testza.AssertFalse(t, a.Palette.Open)
	testza.AssertEqual(t, Route{Kind: RouteList, Context: "k0000000001", GVR: "core.v1.pods"}, a.Route())
	// Hidden commands are bound but not listed.
	a.OpenPalette()
	for _, m := range a.Palette.Results {
		testza.AssertFalse(t, m.Hidden)
	}
}

func TestShortcutsAndOverrides(t *testing.T) {
	a, _, _ := newApp(t, newFake())
	ctrlB, _ := ParseChord("Ctrl+B")
	c, ok := a.Cmds.Lookup(ctrlB, false)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "toggleSidebar", c.ID)
	_, ok = a.Cmds.Lookup(ctrlB, true) // not global: a text field keeps Ctrl+B
	testza.AssertFalse(t, ok)
	testza.AssertNoError(t, a.UpdatePrefs(func(p *Prefs) {
		p.Keybindings = map[string]string{"toggleSidebar": "Control+Shift+B", "help": "", "back": "Bad+"}
	}))
	_, ok = a.Cmds.Lookup(ctrlB, false)
	testza.AssertFalse(t, ok)
	cs, _ := ParseChord("Control+Shift+b")
	c, _ = a.Cmds.Lookup(cs, false)
	testza.AssertEqual(t, "toggleSidebar", c.ID)
	q, _ := ParseChord("?")
	_, ok = a.Cmds.Lookup(q, false)
	testza.AssertFalse(t, ok) // unbound
	testza.AssertTrue(t, slices.ContainsFunc(a.Toasts.List(), func(t Toast) bool { return t.Message == "Keybinding ignored" }))
	testza.AssertLen(t, a.Cmds.Conflicts(), 0)
	_ = a.UpdatePrefs(func(p *Prefs) { p.Keybindings = map[string]string{"toggleSidebar": "Control+j"} })
	testza.AssertLen(t, a.Cmds.Conflicts(), 1)
}
