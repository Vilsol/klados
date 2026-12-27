package app

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const listRows, yamlText = listID + ":rows", yamlID + ":text"

func TestWithTheKeyboardAlone(t *testing.T) {
	r := open(t, uitest.New(t, two()), 1280, 800)
	testza.AssertEqual(t, "klados-native", r.WindowCfg().WMClass)
	testza.AssertContains(t, r.WindowCfg().Title, "native preview, read-only")
	testza.AssertTrue(t, r.shows(Mark(false)))
	r.focused(clusterID)

	// Typing filters, Enter opens.
	r.typed("stagx")
	r.key(gui.KeyBackspace, 0)
	testza.AssertEqual(t, "stag", r.clusters.filter)
	testza.AssertTrue(t, r.shows("staging"))
	testza.AssertFalse(t, r.shows("prod"))
	r.key(gui.KeyEscape, 0)
	testza.AssertTrue(t, r.shows("prod"))
	r.typed("/")
	r.focused(clusterBox)
	r.typed("prod")
	testza.AssertEqual(t, "prod", r.clusters.filter)
	r.key(gui.KeyEscape, 0)
	r.key(gui.KeyEscape, 0)
	r.focused(clusterID)
	r.key(gui.KeyEnter, 0)
	r.rows(30)
	testza.AssertTrue(t, r.shows(Mark(false)))
	r.focused(listRows)

	r.key(gui.KeyDown, 0)
	r.key(gui.KeyEnter, 0)
	r.reads("overview")
	r.focused(listRows)
	r.key(gui.KeyPageUp, gui.ModCtrl)
	r.key(gui.KeyPageUp, gui.ModCtrl)
	r.until("the YAML", func() bool { return r.yaml != nil && r.yaml.HasText() })
	r.focused(yamlText)
	r.key(gui.KeyF6, gui.ModShift)
	r.focused(listRows)
	first := r.sh.Place().Object
	r.key(gui.KeyDown, 0)
	r.key(gui.KeyEnter, 0)
	testza.AssertNotEqual(t, first, r.sh.Place().Object, "on through the rows")
	r.until("the YAML", func() bool { return r.yaml != nil && r.yaml.HasText() })
	r.key(gui.KeyEnter, 0)
	r.focused(yamlText)
	r.key(gui.KeyF, gui.ModCtrl)
	r.focused(yamlText + ":find")
	r.key(gui.KeyEscape, 0)
	r.focused(yamlText)
	testza.AssertNotNil(t, r.sh.Object(), "Escape closed the search alone")
	r.key(gui.KeyEnter, gui.ModAlt)
	testza.AssertTrue(t, r.sh.Place().Full)
	r.focused(yamlText)
	r.key(gui.KeyEscape, 0)
	testza.AssertNil(t, r.sh.Object())
	r.focused(listRows)

	// The palette, and back to what had the keyboard.
	r.key(gui.KeyK, gui.ModCtrl)
	r.focused(inputID)
	r.typed("depl")
	testza.AssertTrue(t, r.shows("Deployments"))
	r.key(gui.KeyEnter, 0)
	testza.AssertEqual(t, synthetic.GVRDeployments, r.sh.Place().GVR)
	r.rows(1)
	r.focused(listRows)
	r.key(gui.KeyK, gui.ModCtrl)
	r.key(gui.KeyEscape, 0)
	r.focused(listRows)

	// Back and forward.
	r.key(gui.KeyLeft, gui.ModAlt)
	testza.AssertEqual(t, synthetic.GVRPods, r.sh.Place().GVR)
	r.key(gui.KeyRight, gui.ModAlt)
	testza.AssertEqual(t, synthetic.GVRDeployments, r.sh.Place().GVR)
	r.w.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseBack})
	r.settle()
	testza.AssertEqual(t, synthetic.GVRPods, r.sh.Place().GVR)
	r.w.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseForward})
	r.settle()
	testza.AssertEqual(t, synthetic.GVRDeployments, r.sh.Place().GVR)

	// The sidebar.
	r.key(gui.KeyF6, gui.ModShift)
	r.focused(sideID)
	r.typed("/")
	r.focused(sideFilter)
	r.typed("node")
	r.key(gui.KeyEnter, 0)
	testza.AssertEqual(t, "core.v1.nodes", r.sh.Place().GVR)
	r.until("the nodes", func() bool { return r.listShown() })
	r.focused(listRows)
	testza.AssertEqual(t, "", r.sh.Sidebar.Filter)
	r.key(gui.KeyB, gui.ModCtrl)
	testza.AssertFalse(t, r.shows("Workloads"))
	r.key(gui.KeyB, gui.ModCtrl)
	testza.AssertTrue(t, r.shows("Workloads"))

	// The other cluster.
	r.key(gui.KeyC, gui.ModAlt)
	r.typed("stag")
	r.key(gui.KeyEnter, 0)
	testza.AssertEqual(t, r.id("staging"), r.sh.Place().Context)

	r.typed("?")
	r.focused(helpID)
	testza.AssertTrue(t, r.shows("Go forward"))
	r.key(gui.KeyEscape, 0)
	r.until("the nodes", func() bool { return r.listShown() })
	r.focused(listRows)

	r.key(gui.KeyQ, gui.ModCtrl)
	testza.AssertTrue(t, r.w.CloseRequested())
}

func TestNamespaces(t *testing.T) {
	r := open(t, uitest.New(t, two()), 1280, 800)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.until("the namespaces", func() bool { return len(r.sh.Snapshot().Namespaces.Names) == 3 })
	r.key(gui.KeyN, gui.ModAlt)
	r.focused(inputID)
	r.typed("002")
	r.key(gui.KeyEnter, 0)
	r.rows(10)
	r.focused(listRows)
	testza.AssertTrue(t, r.shows("ns-002"))
	r.click("header:namespaces")
	r.click("over:row-2") // ns-000, after the one that is selected
	r.click("over:row-3")
	testza.AssertEqual(t, []string{"ns-000", "ns-001", "ns-002"}, r.sh.Snapshot().Selected)
	r.focused(inputID)
	r.click("over:row-0")
	testza.AssertLen(t, r.sh.Snapshot().Selected, 0)
	r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyEscape})
	r.rows(30)
}

// Wherever the user goes, something has the keyboard, no ID is there twice,
// and go-gui finds nothing wrong.
func TestTheKeyboardIsNeverLost(t *testing.T) {
	m := uitest.New(t, two())
	r := open(t, m, 1280, 800)
	pod := shell.ObjectID{GVR: synthetic.GVRPods, Namespace: "ns-001", Name: "pod-0000001"}
	step := func(name string, do func()) {
		t.Helper()
		do()
		r.settle()
		testza.AssertNotEqual(t, "", r.w.FocusID(), name)
		testza.AssertLen(t, r.w.TestDuplicateIDs(), 0, name)
	}
	step("a cluster", func() { r.click("clusters:row-" + string(r.id("prod"))); r.rows(30) })
	r.focused(listRows)
	step("an object", func() { r.sh.OpenObject(pod); r.reads("overview") })
	r.until("its owner", func() bool { return len(r.sh.OwnersOf(r.sh.Object())) == 1 })
	step("its namespace", func() { r.click("object:namespace") })
	testza.AssertEqual(t, "core.v1.namespaces", r.sh.Place().Object.GVR)
	r.until("the overview", func() bool { return r.w.FocusID() == r.tab().FocusID() && r.tab().HasText() })
	step("full", func() { r.click("object:full") })
	step("closed", func() { r.click("object:close") })
	r.focused(listRows)
	step("a press on nothing", func() {
		r.w.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseX: 700, MouseY: 20})
		r.w.EventFn(&gui.Event{Type: gui.EventMouseUp, MouseX: 700, MouseY: 20})
	})
	r.focused(listRows)
	step("another kind", func() { r.click("side:kind:" + synthetic.GVRDeployments); r.rows(1) })
	r.focused(listRows)
	step("disconnected", func() { r.sh.Store.Disconnect(r.id("prod")) })
	r.until("the clusters", func() bool { return r.sh.Place() == shell.Place{} })
	r.focused(clusterID)
	step("not connected", func() { r.key(gui.KeyLeft, gui.ModAlt) })
	r.see("is not connected")
	r.focused(pageButton)
	step("connected", func() { r.key(gui.KeyEnter, 0); r.rows(1) })
	r.until("the rows to have the keyboard", func() bool { return r.w.FocusID() == listRows })
	step("gone", func() {
		m.WriteKubeconfig(t, "staging")
		r.see("not in your kubeconfigs any more")
	})
	r.focused(clusterID)
}

func TestStates(t *testing.T) {
	m := uitest.New(t, two())
	r := open(t, m, 1280, 800)
	prod := m.Clusters["prod"]

	forbid(prod, "/pods")
	held, release := prod.Hold(func(q *http.Request) bool { return q.URL.Path == "/version" || q.URL.Path == "/readyz" })
	r.sh.OpenCluster(r.id("prod"))
	r.see("Connecting to prod")
	<-held
	release()
	r.see("Forbidden")
	testza.AssertTrue(t, r.shows("No permission to list"))

	prod.Net.Refuse()
	r.sh.OpenKind(synthetic.GVRDeployments)
	r.see("Retry now")
	testza.AssertTrue(t, r.shows("connection refused"))
	r.focused(pageButton)
	prod.Net.Restore()
	r.key(gui.KeyEnter, 0)
	r.rows(1)
	testza.AssertFalse(t, r.shows("Retry now"))
	prod.Net.Refuse()
	r.see("Klados keeps trying")
	testza.AssertEqual(t, 1, r.list.T.Total(), "the rows stay")

	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, []byte("contexts: ["), 0o600))
	r.see(m.Kubeconfig + ": ")
	m.WriteKubeconfig(t)
	r.see("No clusters")
	r.focused(clusterFirst)
	r.key(gui.KeyEnter, 0)
	r.focused(sheetID + "path")
	r.key(gui.KeyEscape, 0)
	m.WriteKubeconfig(t, "staging")
	r.see("staging")
	r.until("the keyboard", func() bool { return r.w.FocusID() == clusterID })
}

func TestNarrowWindow(t *testing.T) {
	r := open(t, uitest.New(t, two()), 1280, 800)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.key(gui.KeyDown, 0)
	r.key(gui.KeyEnter, 0)
	r.toYAML()
	r.resize(600, 400)
	testza.AssertFalse(t, r.inDrawer())
	testza.AssertFalse(t, r.shows("Workloads"))
	r.focused(yamlText)
	r.key(gui.KeyB, gui.ModCtrl)
	r.focused(sideID)
	r.key(gui.KeyEscape, 0)
	testza.AssertFalse(t, r.shows("Workloads"))
	r.key(gui.KeyEscape, 0)
	r.focused(listRows)
	r.resize(1280, 800)
	testza.AssertTrue(t, r.shows("Workloads"))
}

func TestLoadDetails(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"realtime":{"loading":{"metadataFirst":true,"fullSweep":"onDemand"}}}`)
	r := open(t, m, 1280, 800)
	r.sh.OpenCluster(r.id("prod"))
	r.see("Load details")
	r.shot("15-load-details", 1)
	r.click("list:details")
	r.until("the details", func() bool { return !r.shows("Load details") })
	r.rows(30)
}

// settings is the user's config.json.
func settings(t *testing.T, config string) {
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testza.AssertNoError(t, os.WriteFile(path, []byte(config), 0o600))
}

func TestTheme(t *testing.T) {
	for theme, want := range map[string]*look.Colors{"system": &look.Dark, "dark": &look.Dark, "light": &look.Light} {
		m := uitest.New(t, two())
		settings(t, `{"theme":"`+theme+`"}`)
		r := open(t, m, 1280, 800)
		got := r.w.Theme().Cfg.ColorBackground
		testza.AssertEqual(t, want.Bg, got, theme)
		r.close()
	}
}

// The client is closed while everything is under way, and comes back with the
// size, the cluster and the kind it had.
func TestCloseAndComeBack(t *testing.T) {
	m := uitest.New(t, two())
	r := open(t, m, 0, 0)
	testza.AssertEqual(t, firstWidth, r.WindowCfg().Width)
	r.resize(900, 600)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	held, release := m.Clusters["prod"].Hold(func(q *http.Request) bool { return q.URL.Path == "/apis/apps/v1/deployments" })
	defer release()
	r.sh.OpenKind(synthetic.GVRDeployments)
	r.sh.OpenObject(shell.ObjectID{GVR: synthetic.GVRPods, Namespace: "ns-001", Name: "pod-0000001"})
	r.settle()
	<-held
	id := r.id("prod")
	r.close()
	kept, err := session.LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 900, kept.Window.Width)
	testza.AssertEqual(t, 600, kept.Window.Height)

	release()
	r = open(t, m, 0, 0)
	testza.AssertEqual(t, 900, r.WindowCfg().Width)
	testza.AssertEqual(t, shell.Place{Context: id, GVR: synthetic.GVRDeployments, Object: shell.ObjectID{GVR: synthetic.GVRPods, Namespace: "ns-001", Name: "pod-0000001"}}, r.sh.Place())
	r.sh.CloseObject()
	r.rows(1)
	r.focused(listRows)
}

func TestScreens(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, size := range []struct {
			name          string
			width, height int
			scale         float32
		}{{"narrow", 620, 480, 1}, {"1280", 1280, 800, 1}, {"4k", 1920, 1080, 2}} {
			t.Run(theme+size.name, func(t *testing.T) {
				m := uitest.New(t, two())
				m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(60, api) })
				r := open(t, m, size.width, size.height)
				if theme == "light" {
					r.w.SetTheme(look.ThemeLight)
				}
				shot := func(name string) { r.shot(name+"-"+theme+"-"+size.name, size.scale) }
				shot("01-clusters")
				r.key(gui.KeyEnter, 0)
				r.rows(30)
				r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
				shot("02-list")
				r.key(gui.KeyDown, 0)
				r.key(gui.KeyDown, 0)
				r.key(gui.KeyEnter, 0)
				r.toYAML()
				shot("03-beside")
				r.key(gui.KeyEnter, gui.ModAlt)
				shot("04-full")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyK, gui.ModCtrl)
				shot("05-palette")
				r.typed("kind")
				shot("06-palette-query")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyN, gui.ModAlt)
				r.key(gui.KeyDown, 0)
				r.key(gui.KeySpace, 0)
				r.key(gui.KeyD, gui.ModCtrl)
				shot("07-namespaces")
				r.key(gui.KeyEscape, 0)
				if size.name == "narrow" {
					r.sh.CloseObject()
					r.settle()
				}
				r.sh.SaveFilter("Web pods in production", "label:app=web -ns:kube-system", true)
				r.sh.SaveFilter("Crashing", "column:status=CrashLoopBackOff", false)
				r.typed("/ns:ns-001 pod")
				r.key(gui.KeyF, gui.ModAlt)
				r.key(gui.KeyDown, 0)
				shot("19-filters")
				r.key(gui.KeyF2, 0)
				shot("20-filter-name")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyEscape, 0)
				r.openExport(r.w)
				r.settle()
				shot("21-export")
				r.key(gui.KeyEscape, 0)
				if size.name == "narrow" {
					return
				}
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyO, gui.ModAlt)
				shot("15-columns")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyTab, 0)
				r.key(gui.KeyEnd, 0)
				r.key(gui.KeyLeft, 0)
				shot("16-scrolled")
				r.key(gui.KeyF10, gui.ModShift)
				shot("17-column-menu")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyEscape, 0)
				r.sh.CloseObject()
				r.settle()
				u := sit(t, r.w)
				h := u.point("button", "Status")
				u.mouse(gui.EventMouseDown, gui.MouseLeft, h.x, h.y)
				u.mouse(gui.EventMouseMove, gui.MouseInvalid, h.x-h.W, h.y)
				u.mouse(gui.EventMouseMove, gui.MouseInvalid, h.x-3*h.W, h.y)
				shot("18-moving")
				u.mouse(gui.EventMouseUp, gui.MouseLeft, h.x, h.y)
				r.settle()
				r.typed("?")
				shot("08-keys")
				r.key(gui.KeyEscape, 0)
				r.key(gui.KeyF6, gui.ModShift)
				r.typed("/")
				r.typed("kind001")
				shot("09-sidebar-filter")
				r.key(gui.KeyEnter, 0)
				r.until("an empty list", func() bool { return r.list != nil && r.list.T.Status().Label == "Live" })
				shot("10-empty")
				m.Clusters["prod"].Net.Refuse()
				r.until("the problem", func() bool { return r.sh.Banner().Retry })
				shot("11-unreachable")
				r.sh.Back()
				r.settle()
				shot("12-unreachable-rows")
				r.key(gui.KeyHome, gui.ModAlt)
				shot("13-clusters-problem")
				m.WriteKubeconfig(t)
				r.until("no clusters", func() bool { return len(r.sh.Snapshot().Contexts) == 0 })
				shot("14-none")
			})
		}
	}
}

func TestFilterBeforeTheListIsThere(t *testing.T) {
	m := uitest.New(t, two())
	prod := m.Clusters["prod"]
	held, release := prod.Hold(func(q *http.Request) bool { return q.URL.Path == "/version" || q.URL.Path == "/readyz" })
	u := start(t, m)

	u.click("item", "prod")
	<-held
	u.misses("textbox", "Filter Pods")
	u.types("/ns:ns-000 pod-000")
	u.sees("text", "ns:ns-000 pod-000")
	u.isAt("textbox", "Filter Pods")
	release()
	u.sees("button", "Remove …") // the box of the list
	u.isAt("textbox", "Filter Pods")
	u.types("0000")
	u.sees("text", "pod-0000000")
	u.until("the one pod", func() bool { return slices.Equal(u.items(), []string{pod(0)}) })

	u.check("a list that was never open, at once", func(u *user) {
		u.press("Enter") // to the rows
		u.client.sh.OpenKind(synthetic.GVRDeployments)
		u.types("/dep")
		u.sees("text", "dep")
		u.isAt("textbox", "Filter Deployments")
	})
	u.check("the events", func(u *user) {
		u.press("Enter")
		u.client.sh.OpenKind(events.GVR)
		u.types("/pull")
		u.isAt("textbox", "Search message, reason, object")
		u.sees("text", "pull")
	})
	u.check("Escape empties it, and then leaves it", func(u *user) {
		staging := m.Clusters["staging"]
		held, release := staging.Hold(func(q *http.Request) bool { return q.URL.Path == "/version" || q.URL.Path == "/readyz" })
		defer release()
		u.press("Enter")
		u.client.sh.OpenCluster(u.client.id("staging"))
		<-held
		u.types("/x")
		u.sees("text", "x")
		u.press("Escape")
		u.sees("text", "Filter Event Stream")
		u.press("Escape")
		u.misses("textbox", "Filter Event Stream")
		u.types("/pull")
		release()
		u.isAt("textbox", "Search message, reason, object")
		u.sees("text", "pull")
	})
}

func TestScreensOfAListThatComes(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := uitest.New(t, two())
			settings(t, `{"theme":"`+theme+`"}`)
			held, release := m.Clusters["prod"].Hold(func(q *http.Request) bool { return q.URL.Path == "/version" || q.URL.Path == "/readyz" })
			defer release()
			u := start(t, m)
			u.click("item", "prod")
			<-held
			u.types("/web")
			u.sees("text", "web")
			u.client.shot("filter-early-"+theme, 1)
		})
	}
}
