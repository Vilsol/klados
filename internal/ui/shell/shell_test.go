package shell

import (
	"context"
	"fmt"
	"net/http"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/export"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/state"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// window is a Shell over real services and synthetic clusters, and the UI
// goroutine it belongs to.
type window struct {
	*Shell
	*uitest.Loop
	t   *testing.T
	m   *uitest.Machine
	svc *boot.Services
	end func()
}

func open(t *testing.T, m *uitest.Machine) *window {
	t.Helper()
	w := &window{Loop: uitest.NewLoop(), t: t, m: m, svc: m.Boot(t)}
	w.svc.App.ClusterManager().QuickMonitorForTest()
	b := inproc.New(w.svc, w.Post)
	ctx, cancel := context.WithCancel(context.Background())
	poll := func(l *List) {
		if l.Table != nil {
			l.Table.Changed()
		}
	}
	w.Shell = New(ctx, b, w.Post, Options{Changed: func() {}, News: poll, RowHeight: 36, CompactRowHeight: 28})
	closed := false
	w.end = func() {
		if !closed {
			closed = true
			cancel()
			b.Close()
			w.svc.Close()
		}
	}
	t.Cleanup(w.end)
	w.until("the contexts", w.Ready)
	return w
}

// until draws, as the window would, until done.
func (w *window) until(what string, done func() bool) {
	w.t.Helper()
	w.Until(w.t, what, func() bool {
		if l := w.List(); l != nil && l.Table != nil {
			l.Table.Frame(800, 600)
			if !l.Table.Wake().IsZero() {
				defer w.Post(func() { l.Table.Poll() })
			}
		}
		return done()
	})
}

func (w *window) id(name string) cluster.ContextID { return w.m.Clusters[name].ID }

// rows waits for the list on screen to have n rows.
func (w *window) rows(n int) {
	w.t.Helper()
	w.until(fmt.Sprint(n, " rows"), func() bool {
		l := w.List()
		return l != nil && l.Table != nil && l.Table.Total() == n && l.Table.Status().Label == "Live"
	})
}

func two() map[string]synthetic.Config {
	return map[string]synthetic.Config{"a": uitest.Pods(30), "b": uitest.Pods(7)}
}

func pod(n int) ObjectID {
	return ObjectID{GVR: synthetic.GVRPods, Namespace: fmt.Sprintf("ns-%03d", n%3), Name: fmt.Sprintf("pod-%07d", n)}
}

func TestShell_FromAClusterToAnObjectAndBack(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	testza.AssertEqual(t, Place{}, w.Place())
	testza.AssertNil(t, w.List())
	testza.AssertFalse(t, w.CanGoBack())

	w.OpenCluster(w.id("a"))
	page, ok := w.Page()
	testza.AssertTrue(t, ok, "nothing to list yet")
	testza.AssertContains(t, page.Title, "a")
	w.rows(30)
	_, ok = w.Page()
	testza.AssertFalse(t, ok)
	pods := w.Place()
	testza.AssertEqual(t, synthetic.GVRPods, pods.GVR)

	list := w.List()
	list.Table.SetFilter("pod-000000")
	w.rows(10)

	w.OpenObject(pod(1))
	first := w.Object()
	w.OpenObject(pod(2))
	testza.AssertNotNil(t, first.Ctx.Err(), "the one before is let go of")
	testza.AssertEqual(t, pod(2), w.Object().ID)
	testza.AssertEqual(t, "Pod", w.Object().Kind)
	w.Back()
	testza.AssertEqual(t, pods, w.Place(), "going through the rows is one step")
	testza.AssertNil(t, w.Object())
	w.Forward()
	testza.AssertEqual(t, pod(2), w.Object().ID)
	w.SetFull(true)
	testza.AssertTrue(t, w.Place().Full)
	w.CloseObject()
	testza.AssertEqual(t, pods, w.Place())
	testza.AssertTrue(t, w.CanGoForward(), "closing went back")

	w.OpenKind(synthetic.GVRDeployments)
	w.rows(1)
	w.Back()
	testza.AssertTrue(t, w.List() == list, "the same list, with its filter")
	testza.AssertEqual(t, "pod-000000", w.List().Table.Filter())

	w.OpenCluster(w.id("b"))
	testza.AssertEqual(t, synthetic.GVRPods, w.Place().GVR)
	w.rows(7)
	w.Back()
	testza.AssertEqual(t, w.id("a"), w.Place().Context)
	testza.AssertFalse(t, w.List() == list, "another Scope, so nothing of the old one")
	w.rows(30)
	w.Back()
	testza.AssertEqual(t, Place{}, w.Place())
	testza.AssertEqual(t, cluster.ContextID(""), w.Snapshot().Active)
}

func TestKindOfBeforeTheClusterWasAsked(t *testing.T) {
	w := open(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(1)}))
	testza.AssertEqual(t, "CronJob", w.KindOf("batch.v1.cronjobs"))
	testza.AssertEqual(t, "widgets", w.KindOf("example.com.v1.widgets"))
}

func TestShell_OnlyTheLastListsStayOpen(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	pods := w.List()
	for i, gvr := range []string{synthetic.GVRDeployments, "core.v1.nodes", "core.v1.configmaps"} {
		testza.AssertLen(t, w.lists, i+1)
		w.OpenKind(gvr)
	}
	testza.AssertLen(t, w.lists, keptLists)
	w.OpenKind(synthetic.GVRPods)
	testza.AssertFalse(t, w.List() == pods)
	w.rows(30)
}

func TestShell_NamespacesOfEveryOpenList(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	w.OpenKind(synthetic.GVRDeployments)
	w.rows(1)
	w.ToggleNamespace("ns-001")
	testza.AssertEqual(t, "ns-001", w.Selection())
	w.Back()
	w.rows(10)
	w.ToggleNamespace("ns-000")
	testza.AssertEqual(t, "2 namespaces", w.Selection())
	w.rows(20)
	w.ToggleNamespace("ns-001")
	w.rows(10)
	w.ToggleNamespace("")
	testza.AssertEqual(t, "All namespaces", w.Selection())
	w.rows(30)
}

func TestShell_TheActiveContextGoes(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	was := w.Place()
	w.Store.Disconnect(w.id("a"))
	w.until("the list of clusters", func() bool { return w.Place() == Place{} })
	testza.AssertEqual(t, "", w.Notice(), "the user did that")
	w.Back()
	testza.AssertEqual(t, was, w.Place())
	w.until("a page in place of the list", func() bool {
		page, ok := w.Page()
		return ok && page.Connect == "Connect"
	})
	w.Store.Connect(w.id("a"))
	w.rows(30)

	w.m.WriteKubeconfig(t, "b")
	w.until("the list of clusters", func() bool { return w.Place() == Place{} })
	testza.AssertContains(t, w.Notice(), "not in your kubeconfigs any more")
	testza.AssertFalse(t, w.CanGoBack(), "its places are not there")
	testenv.Eventually(t, "nobody follows its port-forwards", func() bool {
		var b strings.Builder
		_ = pprof.Lookup("goroutine").WriteTo(&b, 2)
		return !strings.Contains(b.String(), "WatchForwards")
	})
	w.m.WriteKubeconfig(t, "a", "b")
	w.until("its context", func() bool { return len(w.Snapshot().Contexts) == 2 })
	testza.AssertTrue(t, w.CanGoBack())
	w.OpenCluster(w.id("b"))
	testza.AssertEqual(t, "", w.Notice())
}

func TestShell_AnUnreachableCluster(t *testing.T) {
	m := uitest.New(t, two())
	w := open(t, m)
	m.Clusters["a"].Net.Refuse()
	w.OpenCluster(w.id("a"))
	w.until("why there is no list", func() bool {
		page, ok := w.Page()
		return ok && page.Connect == "Retry now" && page.Text != ""
	})
	m.Clusters["a"].Net.Restore()
	w.Store.Connect(w.id("a"))
	w.rows(30)
	w.until("the banner to go", func() bool { return w.Banner() == Banner{} })

	m.Clusters["a"].Net.Refuse()
	w.until("the banner", func() bool { return w.Banner().Retry })
	testza.AssertContains(t, w.Banner().Text, "Klados keeps trying")
	_, ok := w.Page()
	testza.AssertFalse(t, ok, "the rows stay")
	w.until("the list to say so", func() bool { return w.List().Table.Status().Label == "Cluster unreachable" })
	testza.AssertEqual(t, 30, w.List().Table.Total())
	m.Clusters["a"].Net.Restore()
	w.rows(30)
}

func TestShell_GoingToAPlaceConnectsItsCluster(t *testing.T) {
	m := uitest.New(t, two())
	w := open(t, m)
	a, b := w.id("a"), w.id("b")
	status := func(id cluster.ContextID) cluster.KubeContext {
		kc, _ := w.Snapshot().Context(id)
		return kc
	}
	title := func() string {
		page, _ := w.Page()
		return page.Title
	}
	there := Place{Context: a, GVR: synthetic.GVRPods, Object: pod(1), Full: true}
	w.Go(there)
	page, _ := w.Page()
	testza.AssertEqual(t, Page{Title: "Connecting to a…", Text: "You will see pod-0000001 as soon as the cluster answers.", Busy: true, Cancel: true}, page, "at once")
	testza.AssertNil(t, w.Object(), "there is nothing to show of it")
	w.rows(30)
	testza.AssertEqual(t, there, w.Place())
	testza.AssertEqual(t, pod(1), w.Object().ID)
	testza.AssertEqual(t, cluster.StatusDisconnected, status(b).Status, "nobody went there")

	w.Go(Place{Context: b})
	w.rows(7)
	w.Back()
	w.Store.Disconnect(b)
	w.until("b to be left", func() bool { return status(b).ByHand })
	w.Forward()
	testza.AssertEqual(t, "b is not connected", title())
	page, _ = w.Page()
	testza.AssertContains(t, page.Text, "You disconnected it")
	testza.AssertEqual(t, "Connect", page.Connect)
	w.Back()
	w.Forward()
	testza.AssertEqual(t, cluster.StatusDisconnected, status(b).Status)

	m.Clusters["b"].Net.Silence()
	w.OpenKind(synthetic.GVRNodes) // a list that has rows from before stays
	w.Store.Connect(b)
	w.until("the try", func() bool { return title() == "Connecting to b…" })
	was := w.Place()
	w.Cancel()
	w.until("the end of it", func() bool { return title() == "b is not connected" })
	testza.AssertEqual(t, was, w.Place())
	testza.AssertTrue(t, w.Banner().Connect)
	m.Clusters["b"].Net.Restore()
	w.OpenCluster(b)
	w.OpenKind(synthetic.GVRPods)
	w.rows(7)
}

type fixedStatus struct {
	backend.List
	realtime.SourceState
}

func (f fixedStatus) Status() realtime.Status { return realtime.Status{State: f.SourceState} }

// A cluster that is silent tells no watch that it is gone.
func TestSource_IsNotLiveWhileTheClusterIsDown(t *testing.T) {
	down := false
	src := source{List: fixedStatus{SourceState: realtime.StateLive}, down: &down}
	testza.AssertEqual(t, realtime.StateLive, src.Status().State)
	down = true
	testza.AssertEqual(t, realtime.StateDisconnected, src.Status().State)
	src.List = fixedStatus{SourceState: realtime.StateError}
	testza.AssertEqual(t, realtime.StateDisconnected, src.Status().State)
	src.List = fixedStatus{SourceState: realtime.StateForbidden}
	testza.AssertEqual(t, realtime.StateForbidden, src.Status().State)
}

func TestShell_ComesBackToWhereItWasLeft(t *testing.T) {
	m := uitest.New(t, two())
	w := open(t, m)
	a, b := w.id("a"), w.id("b")
	w.OpenCluster(a)
	w.OpenKind("core.v1.nodes")
	w.OpenCluster(b)
	testza.AssertEqual(t, "core.v1.nodes", w.Place().GVR, "a new cluster opens with the kind on screen")
	w.OpenKind(synthetic.GVRDeployments)
	w.until("the connection", func() bool {
		kc, _ := w.Snapshot().Context(b)
		return kc.Status == cluster.StatusConnected
	})
	w.end()

	w = open(t, m)
	testza.AssertEqual(t, Place{Context: b, GVR: synthetic.GVRDeployments}, w.Place())
	w.rows(1)
	w.OpenCluster(a)
	testza.AssertEqual(t, "core.v1.nodes", w.Place().GVR)
}

func TestShell_ListsAsTheSettingsSay(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	testza.AssertNoError(t, w.svc.Settings.Update(func(c *config.Config) {
		c.CompactRows = true
		c.ColumnPrefs = map[string]*config.GVRColumnPrefs{synthetic.GVRPods: {Order: []string{"Name", "Age"}, KnownColumns: []string{"Name", "Age"}}}
	}))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	testza.AssertEqual(t, float32(28), w.List().Table.RowHeight())
	testza.AssertEqual(t, "Name", w.List().Table.Columns()[0].ID)
}

func TestShell_ColumnsStayAsTheUserHasThem(t *testing.T) {
	m := uitest.New(t, two())
	w := open(t, m)
	w.OpenCluster(w.id("a"))
	w.rows(30)
	table := w.List().Table
	last := func(t *list.Table) string { return t.Layout().Shown[len(t.Layout().Shown)-1].ID }
	table.ShowColumn("Node", false)
	table.MoveColumn("Namespace", 100)
	table.SortBy(list.NameID, false)
	testza.AssertFalse(t, w.Compact())
	w.SetCompact(true)
	testza.AssertEqual(t, float32(28), table.RowHeight())
	w.OpenCluster(w.id("b"))
	w.rows(7)
	testza.AssertNotEqual(t, "Namespace", last(w.List().Table), "the columns of this cluster are its own")
	testza.AssertTrue(t, w.Compact())
	w.Back()
	w.rows(30)
	w.end()

	w = open(t, m)
	w.rows(30)
	table = w.List().Table
	testza.AssertEqual(t, "Namespace", last(table))
	testza.AssertEqual(t, realtime.Sort{ColumnID: list.NameID}, table.Sort())
	testza.AssertTrue(t, w.Compact())
	table.ResetColumns()
	hidden := table.Layout().Hidden
	testza.AssertNotNil(t, hidden[len(hidden)-1].From, "what no cell of the server's has is still read")
	w.end()

	w = open(t, m)
	w.rows(30)
	testza.AssertNotEqual(t, "Namespace", last(w.List().Table))
}

func TestColumnPicker(t *testing.T) {
	kind := &resource.Descriptor{Columns: []resource.Column{{Name: "Name"}, {Name: "Node", Hidden: true}, {Name: "Age"}, {Name: "Namespace"}}}
	table := list.New(list.Options{Layout: list.Columns(kind, nil), RowHeight: 10})
	table.MoveColumn("Namespace", 0)
	p := OpenColumns(table.Layout())
	rows := func() (out []string) {
		for _, r := range p.Rows(table.Layout()) {
			out = append(out, map[bool]string{true: "+", false: "-"}[r.Shown]+r.Title)
		}
		return out
	}
	testza.AssertEqual(t, []string{"+Name", "+Namespace", "+Age", "-Node"}, rows())
	table.ShowColumn("Namespace", false)
	table.ShowColumn("Node", true)
	testza.AssertEqual(t, []string{"+Name", "-Namespace", "+Age", "+Node"}, rows(), "none moves")
	p.Move(2, 4)
	p.SetFilter("n ")
	testza.AssertEqual(t, 0, p.At)
	testza.AssertEqual(t, []string{"+Name", "-Namespace", "+Node"}, rows())
	p.SetFilter("node")
	testza.AssertEqual(t, []string{"+Node"}, rows())
}

func TestOwners(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.until("the kinds", func() bool { return w.Snapshot().KindsKnown })
	w.OpenObject(pod(1))
	w.until("the pod", func() bool { return w.object != nil && w.object.Seen.Record != nil })
	w.object.owners = []detail.OwnerRef{
		{APIVersion: "apps/v1", Kind: "Deployment", Name: "web"}, {APIVersion: "v1", Kind: "Node", Name: "node-1"},
		{APIVersion: "apps/v1beta1", Kind: "Deployment", Name: "old"}, {APIVersion: "example.com/v1", Kind: "Deployment", Name: "other"},
	}
	ns := pod(1).Namespace
	testza.AssertEqual(t, []Owner{
		{"Deployment", "web", ObjectID{synthetic.GVRDeployments, ns, "web"}},
		{"Node", "node-1", ObjectID{"core.v1.nodes", "", "node-1"}},
		{"Deployment", "old", ObjectID{synthetic.GVRDeployments, ns, "old"}},
		{"Deployment", "other", ObjectID{}},
	}, w.OwnersOf(w.object))
	before := w.Place()
	w.OpenObject(w.OwnersOf(w.object)[0].ID)
	testza.AssertEqual(t, synthetic.GVRPods, w.Place().GVR, "beside the same list")
	w.Back()
	testza.AssertEqual(t, before, w.Place(), "following a link is a step")
}

// A link to a list with a label puts it into the filter box, also of a list
// that was not open yet.
func TestOpenFiltered(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.until("the list", func() bool { return w.List() != nil && w.List().Table != nil })
	for _, gvr := range []string{synthetic.GVRDeployments, synthetic.GVRPods, synthetic.GVRDeployments} {
		w.OpenFiltered(gvr, "label:app="+gvr)
		w.until("the filter", func() bool {
			l := w.List()
			return l.GVR == gvr && l.Table != nil && l.Table.Filter() == "label:app="+gvr
		})
	}
}

func snapshot() *state.Snapshot {
	k := func(gvr, label string, ok bool) state.SidebarKind {
		return state.SidebarKind{GVR: gvr, Label: label, Available: ok}
	}
	return &state.Snapshot{
		Active: "k1",
		Contexts: []cluster.KubeContext{
			{ID: "k1", DisplayName: "prod-eu", Cluster: "eks", Status: cluster.StatusConnected},
			{ID: "k2", DisplayName: "Dev", User: "me"},
		},
		Groups: []state.Group{
			{Name: "Workloads", Kinds: []state.SidebarKind{k("core.v1.pods", "Pods", true), k("batch.v1.jobs", "Jobs", false)}},
			{Name: "Config", Kinds: []state.SidebarKind{k("core.v1.secrets", "Secrets", true)}},
		},
		Custom: []state.Node{{
			Label: "cert-manager.io", Suffix: "cert-manager.io", Kinds: []state.SidebarKind{k("cert-manager.io.v1.certificates", "Certificate", true)},
			Children: []state.Node{{Label: "acme", Suffix: "acme.cert-manager.io", Kinds: []state.SidebarKind{k("acme.cert-manager.io.v1.orders", "Order", true)}}},
		}},
	}
}

func labels(rows []SideRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprint(r.Depth, " ", r.Label))
	}
	return out
}

func TestSidebar(t *testing.T) {
	snap := snapshot()
	var b Sidebar
	rows := func() []SideRow { return b.Rows(snap) }
	testza.AssertEqual(t, []string{"0 Overview", "0 Workloads", "1 Pods", "1 Jobs", "0 Config", "0 Custom Resources", "0 Helm Releases", "0 Event Stream", "0 Port Forwards"}, labels(rows()))
	testza.AssertFalse(t, rows()[3].Available)
	holds := func(at int) (kinds []string) {
		for _, r := range rows()[at].Holds {
			kinds = append(kinds, r.GVR)
		}
		return kinds
	}
	testza.AssertLen(t, holds(1), 0, "it is open")
	testza.AssertTrue(t, slices.Contains(holds(5), "acme.cert-manager.io.v1.orders"), "deep in a closed group")

	b.Reveal(snap, "acme.cert-manager.io.v1.orders")
	testza.AssertEqual(t, []string{"0 Overview", "0 Workloads", "1 Pods", "1 Jobs", "0 Config", "0 Custom Resources", "1 cert-manager.io", "2 acme", "3 Order", "2 Certificate", "0 Helm Releases", "0 Event Stream", "0 Port Forwards"}, labels(rows()))
	testza.AssertEqual(t, "Order", rows()[b.At(rows())].Label)
	at := func() string { return rows()[b.At(rows())].Label }
	b.Out(rows())
	testza.AssertEqual(t, "acme", at())
	b.Out(rows())
	testza.AssertEqual(t, "acme", at(), "closed")
	testza.AssertLen(t, rows(), 12)
	b.In(rows())
	b.In(rows())
	testza.AssertEqual(t, "Order", at())
	b.Move(rows(), -100)
	testza.AssertEqual(t, "Overview", at())
	b.Move(rows(), 100)
	testza.AssertEqual(t, "Port Forwards", at())
	b.Move(rows(), -100)
	b.Reveal(snap, "core.v1.events")
	testza.AssertEqual(t, "Event Stream", at())
	b.Reveal(snap, "helm.v1.releases")
	testza.AssertEqual(t, "Helm Releases", at())

	b.Filter = "cert ORD"
	testza.AssertEqual(t, []string{"0 Custom Resources", "1 cert-manager.io", "2 acme", "3 Order"}, labels(rows()))
	first, ok := First(rows())
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "acme.cert-manager.io.v1.orders", first.GVR)
	b.Filter = "overv"
	first, ok = First(rows())
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, ClusterOverview, first.Page)
	b.Filter = "job"
	_, ok = First(rows())
	testza.AssertFalse(t, ok, "not served")
	b.Filter = "nothing of that name"
	testza.AssertLen(t, rows(), 0)
	b.Move(rows(), 1)
	b.In(rows())
	b.Out(rows())
}

func TestSidebar_FavouritesAndTyping(t *testing.T) {
	snap := snapshot()
	kept := 0
	b := Sidebar{Kept: func() { kept++ }}
	rows := func() []SideRow { return b.Rows(snap) }
	b.ToggleFavorite("acme.cert-manager.io.v1.orders")
	b.ToggleFavorite("core.v1.pods")
	b.ToggleFavorite("gone.example.com.v1.things")
	testza.AssertEqual(t, 3, kept)
	testza.AssertEqual(t, []string{"0 Overview", "0 Favourites", "1 Order", "1 Pods", "0 Workloads", "1 Pods", "1 Jobs", "0 Config", "0 Custom Resources", "0 Helm Releases", "0 Event Stream", "0 Port Forwards"}, labels(rows()))
	testza.AssertTrue(t, &rows()[0] == &rows()[0], "nothing changed, and nothing is made again")

	b.Move(rows(), 3)
	testza.AssertEqual(t, "core.v1.pods", b.Kind(snap))
	b.ToggleFavorite("core.v1.pods")
	testza.AssertEqual(t, "kind:core.v1.pods", rows()[b.At(rows())].Key)
	b.Out(rows())
	b.Out(rows())
	testza.AssertEqual(t, map[string]bool{"group:Workloads": false}, b.Open)

	b.Type(snap, "o")
	b.Type(snap, "r")
	b.Type(snap, "d")
	testza.AssertEqual(t, "acme.cert-manager.io.v1.orders", b.Kind(snap))
	testza.AssertEqual(t, []string{"0 Custom Resources", "1 cert-manager.io", "2 acme", "3 Order"}, labels(rows()))
	b.Type(snap, "")
	testza.AssertEqual(t, "or", b.Filter)
}

func BenchmarkSidebar(b *testing.B) {
	snap := &state.Snapshot{}
	for i := range 200 {
		n := state.Node{Label: fmt.Sprint("group", i), Suffix: fmt.Sprint("group", i)}
		for j := range 10 {
			n.Kinds = append(n.Kinds, state.SidebarKind{GVR: fmt.Sprintf("group%d.v1.kind%ds", i, j), Label: fmt.Sprint("Kind", j), Available: true})
		}
		snap.Custom = append(snap.Custom, n)
	}
	side := Sidebar{Open: map[string]bool{customKey: true}}
	for _, n := range snap.Custom {
		side.Open["node:"+n.Suffix] = true
	}
	for b.Loop() {
		side.rows = nil
		side.Rows(snap)
	}
}

func TestNamespaces_FavouritesAndTheLastUsedFirst(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(30), "b": uitest.Pods(7)})
	w := open(t, m)
	w.OpenCluster(w.id("a"))
	rows := func() []string {
		var out []string
		snap := w.Snapshot()
		for _, r := range w.OpenNamespaces().Rows(snap.Namespaces, snap.Selected, w.Favorites()) {
			out = append(out, strings.TrimSpace(r.Label+" "+r.Note))
		}
		return out
	}
	known := func() bool { return w.Snapshot().Namespaces.Status.State == realtime.StateLive }
	w.until("the namespaces", known)
	testza.AssertEqual(t, []string{"All namespaces", "ns-000", "ns-001", "ns-002"}, rows())
	w.SelectNamespaces("ns-001")
	w.SelectNamespaces("ns-002")
	w.SelectNamespaces()
	testza.AssertEqual(t, []string{"All namespaces", "ns-002 used last", "ns-001 used last", "ns-000"}, rows())
	w.ToggleFavorite("ns-000")
	w.ToggleFavorite("gone")
	want := []string{"All namespaces", "ns-000 favourite", "gone not in the cluster", "ns-002 used last", "ns-001 used last"}
	testza.AssertEqual(t, want, rows())
	w.end()

	w = open(t, m)
	w.OpenCluster(w.id("a"))
	w.until("the namespaces", known)
	testza.AssertEqual(t, want, rows(), "after a restart")
	w.ToggleFavorite("gone")
	w.ToggleFavorite("ns-000")
	testza.AssertLen(t, w.Favorites(), 0)
	w.OpenCluster(w.id("b"))
	w.until("the namespaces", known)
	testza.AssertEqual(t, "ns-000", rows()[1], "those of another cluster are its own")
}

func TestFilters(t *testing.T) {
	m := uitest.New(t, two())
	w := open(t, m)
	testza.AssertNoError(t, w.svc.Settings.Update(func(c *config.Config) {
		c.SavedFilters = map[string][]config.SavedFilter{synthetic.GVRPods: {{Name: "Web", Labels: map[string]string{"app": "web"}}}}
	}))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	rows := func(p *FilterPicker) []string {
		var out []string
		for _, r := range p.Rows(w.Filters()) {
			out = append(out, fmt.Sprintf("%s|%s|%s|%t|%t", r.Name, r.Query, r.Kept(), r.Save, r.Replaces))
		}
		return out
	}
	testza.AssertEqual(t, []string{"Web|l:app=web|all clusters, in config.json|false|false"}, rows(w.OpenFilters()))

	w.List().Table.SetFilter("ns:ns-001 ")
	p := w.OpenFilters()
	testza.AssertEqual(t, "|ns:ns-001|this cluster|true|false", rows(p)[1])
	p.SetText("mine")
	testza.AssertLen(t, rows(p), 1, "only the way to save it")
	p.Name()
	testza.AssertEqual(t, []string{"mine|ns:ns-001|this cluster|true|false", "mine|ns:ns-001|all clusters|true|false"}, rows(p))
	w.SaveFilter("mine", p.Query, false)
	w.SaveFilter("mine", "pod", true)
	testza.AssertEqual(t, "mine|ns:ns-001|this cluster|true|true", rows(p)[0])
	// The cursor stays at its filter when the desktop app saves another one.
	at := w.OpenFilters()
	at.Show(at.Rows(w.Filters()))
	at.Move(2, 4)
	on := at.Rows(w.Filters())[at.At]
	testza.AssertNoError(t, w.svc.Settings.Update(func(c *config.Config) {
		c.SavedFilters[synthetic.GVRPods] = append(c.SavedFilters[synthetic.GVRPods], config.SavedFilter{Name: "Another"})
	}))
	at.Show(at.Rows(w.Filters()))
	testza.AssertEqual(t, on, at.Rows(w.Filters())[at.At])
	at.Move(1, 5)
	at.Show(at.Rows(w.Filters()))
	testza.AssertEqual(t, 4, at.At, "a key moves it")
	testza.AssertNoError(t, w.svc.Settings.Update(func(c *config.Config) { c.SavedFilters[synthetic.GVRPods] = c.SavedFilters[synthetic.GVRPods][:1] }))
	w.SaveFilter("Mine too", "l:app=web", false)
	testza.AssertTrue(t, p.Return())
	testza.AssertFalse(t, p.Return())
	p.SetText("mine")
	testza.AssertEqual(t, []string{"mine|pod|all clusters|false|false", "mine|ns:ns-001|this cluster|false|false", "Mine too|l:app=web|this cluster|false|false"}, rows(p)[:3])

	here := w.Filters()[2]
	testza.AssertEqual(t, "ns:ns-001", here.Query)
	testza.AssertFalse(t, w.RenameFilter(here, "Mine too"), "another has it")
	testza.AssertFalse(t, w.RenameFilter(here, ""))
	testza.AssertTrue(t, w.RenameFilter(here, "first"))
	w.DeleteFilter(w.Filters()[1])
	w.end()

	w = open(t, m)
	w.OpenCluster(w.id("a"))
	w.rows(30)
	testza.AssertEqual(t, []string{"first|ns:ns-001|this cluster|false|false", "Mine too|l:app=web|this cluster|false|false"}, rows(w.OpenFilters()))
	w.OpenCluster(w.id("b"))
	w.rows(7)
	testza.AssertLen(t, w.Filters(), 0)
}

func TestNamespacePicker(t *testing.T) {
	known := backend.Namespaces{Names: []string{"a-web", "default", "web", "web-2"}, Status: realtime.Status{State: realtime.StateLive}}
	p := &NamespacePicker{first: []string{"web", "gone"}}
	names := func(selected ...string) []string {
		var out []string
		for _, r := range p.Rows(known, selected, nil) {
			mark := ""
			if r.Selected {
				mark = "*"
			}
			out = append(out, r.Label+mark)
		}
		return out
	}
	testza.AssertEqual(t, []string{"All namespaces", "web*", "gone*", "a-web", "default", "web-2"}, names("gone", "web"))
	testza.AssertEqual(t, "not in the cluster", p.Rows(known, nil, nil)[2].Note)
	testza.AssertEqual(t, "All namespaces*", names()[0])
	p.At = 3
	p.Type("WEB")
	testza.AssertEqual(t, 1, p.At, "the first name, not all of them")
	p.At = 2
	p.Type("WEB ")
	testza.AssertEqual(t, 2, p.At)
	testza.AssertEqual(t, []string{"All namespaces*", "web", "web-2", "a-web"}, names())
	p.Move(-1, 4)
	p.Move(-1, 4)
	testza.AssertEqual(t, 3, p.At, "around the names")
	p.Type("kube")
	testza.AssertEqual(t, []string{"All namespaces*"}, names())
	p.Move(0, 1)
	testza.AssertEqual(t, 1, p.At, "Enter would choose nothing")
	p.Type("")
	testza.AssertEqual(t, 0, p.At)
	p.Type("kube")
	known = backend.Namespaces{Status: realtime.Status{State: realtime.StateForbidden}}
	testza.AssertEqual(t, []string{"All namespaces*", "Use “kube”"}, names())
	testza.AssertEqual(t, "kube", p.Rows(known, nil, nil)[1].Name)
}

// The keys of the field of the namespaces, which are those of the web app's.
func TestNamespaces_Keys(t *testing.T) {
	w := open(t, uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(30)}))
	w.OpenCluster(w.id("a"))
	w.until("the namespaces", func() bool { return w.Snapshot().Namespaces.Status.State == realtime.StateLive })
	p := w.OpenNamespaces()
	press := func(chord string, closes bool) {
		t.Helper()
		c, ok := keys.Parse(chord)
		testza.AssertTrue(t, ok, chord)
		took, closed := w.NamespaceKey(p, c, 2)
		testza.AssertEqual(t, !strings.HasSuffix(chord, "Tab"), took, chord)
		testza.AssertEqual(t, closes, closed, chord)
	}
	is := func(text string, at int, selected ...string) {
		t.Helper()
		testza.AssertEqual(t, text, p.Text())
		testza.AssertEqual(t, at, p.At)
		testza.AssertEqual(t, selected, append([]string{}, w.Snapshot().Selected...))
	}

	is("", 0, []string{}...)
	press("Down", false)
	press("Enter", false)
	is("", 1, "ns-000")
	press("PgDn", false)
	press("Enter", false)
	is("", 3, "ns-000", "ns-002")
	press("Enter", false)
	is("", 3, "ns-000")
	press("Down", false)
	press("Enter", true)
	is("", 0, []string{}...)

	p.Type("001")
	press("Enter", false)
	is("001", 1, "ns-001")
	press("Shift+Tab", true)

	p = w.OpenNamespaces()
	is("ns-001", 1, "ns-001") // to be edited, and the list has all of them
	testza.AssertLen(t, w.NamespaceRows(p), 4)
	p.Type("ns-00")
	press("Down", false)
	press("Shift+Enter", true)
	is("ns-00", 2, "ns-002") // the last used come first
	p.Type("nowhere")
	press("Enter", false)
	press("Shift+Enter", false)
	is("nowhere", 1, "ns-002")
	press("Tab", true)
	press("Escape", true)

	took, closed := w.NamespaceKey(p, keys.Chord{Key: "Home"}, 2)
	testza.AssertFalse(t, took || closed, "that is the text's")
}

func TestNamespaces_WhereTheyAreNotKnown(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(30)})
	m.Clusters["a"].Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/namespaces" {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"namespaces is forbidden"}`))
		})
	})
	w := open(t, m)
	w.OpenCluster(w.id("a"))
	testza.AssertEqual(t, "Reading the namespaces…", w.NamespaceNote())
	w.until("an answer", func() bool { return w.Snapshot().Namespaces.Status.State == realtime.StateForbidden })
	testza.AssertEqual(t, "You may not list the namespaces: type the name of one", w.NamespaceNote())
	p := w.OpenNamespaces()
	p.Type("ns-001")
	w.NamespaceKey(p, keys.Chord{Key: "Enter"}, 2)
	testza.AssertEqual(t, []string{"ns-001"}, w.Snapshot().Selected)
	testza.AssertEqual(t, "ns-001", w.NamespaceText())
	testza.AssertTrue(t, w.NamespaceRows(p)[1].Selected)
	testza.AssertLen(t, w.NamespaceRows(p), 2)
	w.rows(10)
}

func TestCursor(t *testing.T) {
	var c Cursor
	for _, step := range []struct{ by, rows, at int }{{-1, 5, 4}, {1, 5, 0}, {10, 5, 4}, {1, 0, 0}, {-10, 5, 0}, {2, 5, 2}} {
		c.Move(step.by, step.rows)
		testza.AssertEqual(t, step.at, c.At)
	}
}

func TestPalette(t *testing.T) {
	commands := []Command{{Title: "Certificate", Detail: "cert-manager.io"}, {Title: "Pods"}, {Title: "PodDisruptionBudgets"}, {Title: "prod · work.yaml"}, {Title: "Go back"}, {Title: "HPAs"}}
	find := func(q string) (out []string) {
		for _, c := range grouped(search(entries(commands), q), false, q == "") {
			out = append(out, c.Title)
		}
		return out
	}
	testza.AssertLen(t, find(""), len(commands))
	testza.AssertEqual(t, []string{"Pods", "PodDisruptionBudgets"}, find("pod"))
	testza.AssertEqual(t, []string{"Pods"}, find("pods"))
	testza.AssertEqual(t, "prod · work.yaml", find("work prod")[0])
	testza.AssertEqual(t, "Go back", find("back")[0])
	testza.AssertEqual(t, []string{"PodDisruptionBudgets"}, find("pdb"))
	testza.AssertEqual(t, []string{"Certificate"}, find("manager"))
	testza.AssertLen(t, find("zzz"), 0)
}

func TestPalette_HasTheKindsAndClusters(t *testing.T) {
	w := open(t, uitest.New(t, two()))
	p := w.OpenPalette([]Command{{Title: "Quit", Kind: "Command"}})
	title := func(c Command) string { return c.Title }
	titles := func() (out []string) {
		for _, c := range w.Found(p) {
			out = append(out, title(c))
		}
		return out
	}
	testza.AssertEqual(t, []string{"Quit", "a", "b"}, titles())
	w.Found(p)[2].Do()
	testza.AssertEqual(t, w.id("b"), w.Place().Context)
	p.SetQuery("deploy")
	testza.AssertEqual(t, "Deployments", titles()[0])
	w.Found(p)[0].Do()
	testza.AssertEqual(t, synthetic.GVRDeployments, w.Place().GVR)
	p = w.OpenSwitcher()
	testza.AssertEqual(t, []string{"a", "b"}, titles())
	testza.AssertContains(t, w.Found(p)[1].Detail, "on screen")
}

func TestClusters(t *testing.T) {
	list := snapshot().Contexts
	names := func(filter string) (out []string) {
		for _, kc := range Clusters(list, filter, "", nil) {
			out = append(out, kc.DisplayName)
		}
		return out
	}
	testza.AssertEqual(t, []string{"Dev", "prod-eu"}, names(""))
	testza.AssertEqual(t, []string{"prod-eu"}, names("EKS prod"))
	testza.AssertLen(t, names("eks me"), 0)
}

func TestConnectionOf(t *testing.T) {
	problem := func(kind cluster.ProblemKind) *cluster.Problem { return &cluster.Problem{Kind: kind, Message: "why"} }
	for _, c := range []struct {
		status  cluster.ConnectionStatus
		problem *cluster.Problem
		want    Connection
	}{
		{cluster.StatusDisconnected, nil, Connection{Label: "not connected", Tone: list.Neutral}},
		{cluster.StatusConnecting, nil, Connection{Label: "connecting", Tone: list.Info, Up: true}},
		{cluster.StatusConnected, nil, Connection{Label: "connected", Tone: list.OK, Up: true}},
		{cluster.StatusConnected, problem(cluster.ProblemUnauthorized), Connection{Label: "connected, unauthorized", Message: "why", Tone: list.Warn, Up: true}},
		{cluster.StatusError, problem(cluster.ProblemUnreachable), Connection{Label: "unreachable", Message: "why", Tone: list.Bad, Up: true, Retry: true}},
		{cluster.StatusError, problem(cluster.ProblemCertificate), Connection{Label: "certificate refused", Message: "why", Tone: list.Bad, Up: true, Retry: true}},
		{cluster.StatusConnecting, problem(cluster.ProblemCredentials), Connection{Label: "waiting for credentials", Message: "why", Tone: list.Info, Up: true}},
		{cluster.StatusError, problem(cluster.ProblemKubeconfig), Connection{Label: "cannot connect", Message: "why", Tone: list.Bad, Retry: true}},
	} {
		testza.AssertEqual(t, c.want, ConnectionOf(cluster.KubeContext{Status: c.status, Problem: c.problem}))
	}
}

func TestNotes(t *testing.T) {
	testza.AssertEqual(t, "", notes(synthetic.GVRPods, backend.Exported{State: realtime.StateLive}))
	testza.AssertEqual(t, " (values of 1 Secret redacted, 2 metadata only)", notes(synthetic.GVRSecrets, backend.Exported{Counts: export.Counts{Redacted: 1, Partial: 2}}))
	testza.AssertEqual(t, " (binary values of 2 ConfigMaps redacted, 3 skipped, details forbidden, list was partial)",
		notes(synthetic.GVRConfigMaps, backend.Exported{Counts: export.Counts{Redacted: 2, Skipped: 3}, Details: realtime.StateForbidden, State: realtime.StatePartial}))
}

func TestClusters_OrderAndFavourites(t *testing.T) {
	list := []cluster.KubeContext{{ID: "1", DisplayName: "c"}, {ID: "2", DisplayName: "a"}, {ID: "3", DisplayName: "b", Status: cluster.StatusConnected}}
	for _, c := range []struct {
		order     string
		favorites []string
		want      string
	}{{"", nil, "abc"}, {ByState, nil, "bac"}, {ByFile, nil, "cab"}, {"", []string{"1"}, "cab"}, {ByFile, []string{"3", "2"}, "abc"}} {
		got := ""
		for _, kc := range Clusters(list, "", c.order, c.favorites) {
			got += kc.DisplayName
		}
		testza.AssertEqual(t, c.want, got, c.order, c.favorites)
	}
}

// A context that the settings call something else is found by its own name too.
func TestClusters_FoundByEitherName(t *testing.T) {
	list := []cluster.KubeContext{{ID: "1", Name: "arn:aws:eks:1", DisplayName: "Production"}, {ID: "2", Name: "dev", DisplayName: "dev · a.yaml"}}
	for _, words := range []string{"production", "aws:eks", "prod arn"} {
		found := Clusters(list, words, "", nil)
		testza.AssertLen(t, found, 1, words)
		testza.AssertEqual(t, "Production", found[0].DisplayName)
	}
	testza.AssertTrue(t, list[0].Renamed())
	testza.AssertFalse(t, list[1].Renamed())
}

func TestKept(t *testing.T) {
	p := services.ParkedContext{Name: "prod"}
	testza.AssertEqual(t, "nothing but the name", Kept(p))
	p.Settings = config.ParkedSettings{Settings: []string{"readOnly", "accentColor", "compactRows"}, Forwards: 1, PrometheusURL: true}
	p.Session = session.ParkedState{Tabs: 3}
	testza.AssertEqual(t, "read-only, 2 cluster settings, a Prometheus address, a port-forward, 3 open tabs", Kept(p))
}
