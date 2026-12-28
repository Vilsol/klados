package list

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	core "github.com/Vilsol/klados/internal/ui/list"
)

func TestTheListOfALiveCluster(t *testing.T) {
	e := startEngine(t, "pods=2000,churn=0")
	r := openList(t, e, synthetic.GVRPods, 1200, 700)
	r.live(2000)
	testza.AssertTrue(t, r.shows("2,000 items"))
	names := r.names()
	testza.AssertGreater(t, len(names), 15)
	testza.AssertEqual(t, len(names), len(r.rowIDs()))
	testza.AssertTrue(t, r.shows(names[0]))
	testza.AssertEqual(t, 0, len(r.w.TestDuplicateIDs()))
	testza.AssertEqual(t, 0, len(r.w.TestFindings(gui.DebugAll)), r.w.TestFindings(gui.DebugAll))

	// A click selects and opens; the keys move from there.
	testza.AssertNoError(t, r.w.TestClick(r.rowIDs()[3]))
	testza.AssertEqual(t, names[3], r.selected())
	testza.AssertEqual(t, []string{names[3]}, r.opened)
	r.key(gui.KeyDown)
	testza.AssertEqual(t, names[4], r.selected())
	testza.AssertEqual(t, []string{names[3]}, r.opened)
	r.key(gui.KeyEnter)
	testza.AssertEqual(t, []string{names[3], names[4]}, r.opened)
	testza.AssertEqual(t, []string{names[3], names[4]}, r.picked)
	r.key(gui.KeyEnd)
	testza.AssertEqual(t, r.selected(), r.names()[len(r.names())-1])
	r.key(gui.KeyHome)
	testza.AssertEqual(t, names[0], r.selected())

	// Sort by a click on a title, and again for the other way round.
	testza.AssertNoError(t, r.w.TestClick("list:col:Name"))
	r.until("a sort", func() bool { return r.names()[0] != names[0] })
	up := r.names()
	testza.AssertNoError(t, r.w.TestClick("list:col:Name"))
	r.until("the other order", func() bool { return r.names()[0] != up[0] })
	testza.AssertTrue(t, sort.IsSorted(sort.Reverse(sort.StringSlice(r.names()[:3]))))
	testza.AssertEqual(t, names[0], r.selected())

	// Filter: / goes to the box, Enter back to the rows.
	testza.AssertNoError(t, r.w.TestType("list:rows", "/"))
	testza.AssertTrue(t, r.w.IsFocus("list:filter"))
	testza.AssertEqual(t, "", r.l.T.Filter())
	testza.AssertNoError(t, r.w.TestType("list:filter", "77"))
	r.until("the filtered rows", func() bool { return r.l.T.Total() < 2000 })
	for _, name := range r.names() {
		testza.AssertContains(t, name, "77")
	}
	testza.AssertNoError(t, r.w.TestKey("list:filter", gui.KeyEnter, gui.ModNone))
	testza.AssertTrue(t, r.w.IsFocus("list:rows"))
	testza.AssertNoError(t, r.w.TestType("list:filter", " nothing-has-this"))
	r.until("no rows", func() bool { return r.l.T.Body() == core.BodyEmpty })
	testza.AssertTrue(t, r.shows("No resources match this filter"))
	testza.AssertNoError(t, r.w.TestClick("list:clear-empty"))
	testza.AssertTrue(t, r.w.IsFocus("list:rows"))
	r.until("all rows", func() bool { return r.l.T.Total() == 2000 })
}

func (r *rig) mouse(kind gui.EventType, x, y float32) {
	r.event(gui.Event{Type: kind, MouseX: x, MouseY: y, MouseButton: gui.MouseLeft})
}

func (r *rig) shape(id string) *gui.Shape {
	s, ok := r.w.TestRender(nil).FindByID(id)
	testza.AssertTrue(r, ok, id)
	return s.Shape
}

// sort clicks a title and waits for the answer, which shows from its top.
func (r *rig) sort(col string) {
	r.Helper()
	r.l.T.ScrollTo(50)
	testza.AssertNoError(r, r.w.TestClick("list:col:"+col))
	r.until("the sorted rows", func() bool { return r.l.T.Top() == 0 })
}

func TestTheMouse(t *testing.T) {
	e := startEngine(t, "pods=2000,churn=0")
	r := openList(t, e, synthetic.GVRPods, 1200, 700)
	r.live(2000)
	first := r.names()[0]

	// The wheel, over several frames, to where 3 lines of it lead.
	body := r.shape("list:body-main")
	r.event(gui.Event{Type: gui.EventMouseScroll, MouseX: body.X + 50, MouseY: body.Y + 50, ScrollY: -3})
	r.until("the wheel", func() bool { return r.l.T.Top() == 60 })
	testza.AssertNotEqual(t, first, r.names()[0])

	// The scrollbar's thumb, dragged to the end.
	bar := r.shape("list:vbar")
	r.mouse(gui.EventMouseDown, bar.X+5, bar.Y+5)
	r.mouse(gui.EventMouseMove, bar.X+5, bar.Y+bar.Height+500)
	r.mouse(gui.EventMouseUp, bar.X+5, bar.Y+bar.Height+500)
	testza.AssertEqual(t, r.l.T.MaxTop(), r.l.T.Top())

	// A column's edge, dragged: this one gets wider, the others keep theirs.
	was := slices.Clone(r.l.T.Spans())
	col := r.shape("list:col:Namespace")
	edgeX, y := col.X+col.Width-2, col.Y+10
	r.mouse(gui.EventMouseDown, edgeX, y)
	r.mouse(gui.EventMouseMove, edgeX+70, y)
	r.mouse(gui.EventMouseUp, edgeX+70, y)
	testza.AssertEqual(t, was[1].W+70, r.l.T.Spans()[1].W)
	testza.AssertEqual(t, was[2].W, r.l.T.Spans()[2].W)
	testza.AssertEqual(t, was[2].X+70, r.l.T.Spans()[2].X)
	testza.AssertEqual(t, 2000, r.l.T.Total()) // and nothing was sorted
	testza.AssertEqual(t, "Age", r.l.T.Sort().ColumnID)

	// Now they are wider than the window: they scroll, the name does not.
	name := r.shape("list:col:Name").X
	restarts := r.shape("list:col:Restarts").X
	r.event(gui.Event{Type: gui.EventMouseScroll, MouseX: body.X + 50, MouseY: body.Y + 50, ScrollX: -3})
	testza.AssertEqual(t, name, r.shape("list:col:Name").X)
	testza.AssertLess(t, r.shape("list:col:Restarts").X, restarts)

	// Twice on the edge: as wide as what it has.
	col = r.shape("list:col:Name")
	for range 2 {
		r.mouse(gui.EventMouseDown, col.X+col.Width-2, y)
		r.mouse(gui.EventMouseUp, col.X+col.Width-2, y)
	}
	testza.AssertEqual(t, r.l.natural(0), r.l.T.Spans()[0].W)

	// Hovering a row marks it, leaving the list no more.
	r.mouse(gui.EventMouseMove, body.X+50, body.Y+3*look.ListRow.Px()/2)
	testza.AssertGreaterOrEqual(t, r.l.T.Hovered(), 0)
	pinned := r.shape("list:body-pinned")
	r.mouse(gui.EventMouseMove, pinned.X+50, body.Y+3*look.ListRow.Px()/2)
	r.w.FrameFn()
	testza.AssertGreaterOrEqual(t, r.l.T.Hovered(), 0)
	r.mouse(gui.EventMouseMove, 5, 5)
	r.until("the pointer to leave", func() bool { return r.l.T.Hovered() < 0 })
}

// Under churn, sorted by a column that changes, the row under the pointer and
// the selected one stay where they are.
func TestChurnMovesNothingHeld(t *testing.T) {
	e := startEngine(t, "pods=3000,churn=2000")
	r := openList(t, e, synthetic.GVRPods, 1200, 700)
	r.until("the rows", func() bool { return r.l.T.Total() > 2000 && !r.l.T.Provisional() })
	r.sort("Restarts")
	r.l.T.ScrollTo(20000)
	r.w.TestRender(nil)

	row := r.rowIDs()[7]
	testza.AssertNoError(t, r.w.TestClick(row))
	key, _ := r.l.T.Selected()
	at := r.shape(row).Y
	// Until the list was drawn 20 times for changes, or the pod itself was
	// replaced at the source, which happens to few of them.
	seen, changes := r.l.T.Version(), 0
	for late := time.Now().Add(patience); changes < 20 && slices.Contains(r.rowIDs(), row); {
		testza.AssertEqual(t, at, r.shape(row).Y)
		r.w.FrameFn()
		time.Sleep(5 * time.Millisecond)
		if v := r.l.T.Version(); v != seen {
			seen = v
			changes++
		}
		if time.Now().After(late) {
			t.Fatal("nothing changed")
		}
	}
	testza.AssertGreater(t, changes, 2)
	now, ok := r.l.T.Selected()
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, key, now)
}

// A list at rest is not drawn, and changes off screen do not draw it.
func TestAtRestNothingIsDrawn(t *testing.T) {
	e := startEngine(t, "pods=2000,churn=0")
	r := openList(t, e, synthetic.GVRPods, 1200, 700)
	r.live(2000)
	r.sort("Name")
	for range 5 {
		r.w.FrameFn()
		time.Sleep(20 * time.Millisecond)
	}
	draws, version := r.l.Draws, r.l.T.Version()
	shown := map[string]bool{}
	for _, n := range r.names() {
		shown[n] = true
	}
	changed := 0
	for i := 0; changed < 200; i++ {
		if shown[e.api.Name(synthetic.GVRPods, i)] {
			continue
		}
		testza.AssertNoError(t, e.api.Update(synthetic.GVRPods, i))
		changed++
		if r.w.FrameFn() && r.l.T.Version() == version {
			t.Fatal("a frame was drawn for a change that does not show")
		}
	}
	if r.l.T.Version() == version { // no age turned meanwhile
		testza.AssertEqual(t, draws, r.l.Draws)
	}
}

func TestTheStatesOfAList(t *testing.T) {
	e := startEngine(t, "pods=500,churn=0,ttfb_ms=700")
	for name, theme := range map[string]gui.Theme{"dark": gui.ThemeDark, "light": gui.ThemeLight} {
		gui.SetTheme(theme)
		r := openList(t, e, synthetic.GVRDeployments, 1000, 420)
		r.until("rows", func() bool { return r.l.T.Body() == core.BodyRows })
		r.l.T.SetFilter("nothing-has-this")
		r.l.Changed(r.w)
		r.until("no rows", func() bool { return r.l.T.Body() == core.BodyEmpty })
		r.shoot("empty-"+name, 1)
	}
	gui.SetTheme(gui.ThemeDark)
	r := openList(t, e, synthetic.GVRPods, 1200, 600)
	r.live(500)
	r.l.T.ScrollTo(3000)
	r.w.TestRender(nil)
	names := r.names()
	testza.AssertNoError(t, r.w.TestClick(r.rowIDs()[5]))

	// The cluster goes away: the rows stay, and say what they are.
	e.api.SetDown(true)
	r.until("the outage", func() bool { return r.l.T.Status().Stale })
	testza.AssertEqual(t, names, r.names())
	testza.AssertTrue(t, r.shows(r.l.T.Status().Label))
	r.shoot("unreachable-with-rows", 1)
	fresh := openList(t, e, "core.v1.configmaps", 1000, 420)
	fresh.until("a list of nothing to say why", func() bool { return fresh.l.T.Body() == core.BodyStatus })
	fresh.shoot("unreachable", 1)

	// And comes back: not a row has moved, the selection is the same.
	e.api.SetDown(false)
	r.until("the way back", func() bool {
		testza.AssertEqual(t, names, r.names())
		return !r.l.T.Status().Stale
	})
	testza.AssertEqual(t, names[5], r.selected())

	e.api.Forbid(synthetic.GVRNodes, true)
	nodes := openList(t, e, synthetic.GVRNodes, 1000, 420)
	nodes.until("the refusal", func() bool { return nodes.l.T.Body() == core.BodyStatus })
	testza.AssertTrue(t, nodes.shows("Forbidden"))
	nodes.shoot("forbidden", 1)
}

// The connection is given up and made again: the rows and the selection stay.
func TestAReconnect(t *testing.T) {
	e := startEngine(t, "pods=2000,churn=0")
	r := openList(t, e, synthetic.GVRPods, 1200, 600)
	r.live(2000)
	r.l.T.ScrollTo(30000)
	r.w.TestRender(nil)
	testza.AssertNoError(t, r.w.TestClick(r.rowIDs()[5]))
	names := r.names()
	same := func() {
		if !slices.Equal(names, r.names()) || r.l.T.Body() != core.BodyRows {
			t.Fatalf("the rows moved: %+v, %d rows", r.l.T.Status(), r.l.T.Total())
		}
	}
	testza.AssertNoError(t, e.svc.Cluster.Disconnect(e.ctx))
	r.until("the end of the connection", func() bool { same(); return r.l.T.Status().Stale })
	testza.AssertTrue(t, r.shows("Cluster unreachable"))
	r.shoot("disconnected-with-rows", 1)
	gone := openList(t, e, synthetic.GVRDeployments, 1000, 420)
	gone.until("a list that says why it is empty", func() bool { return gone.l.T.Body() == core.BodyStatus })
	testza.AssertTrue(t, gone.shows("Cluster unreachable"))
	gone.shoot("disconnected", 1)

	testza.AssertNoError(t, e.svc.Cluster.Connect(e.ctx))
	testza.AssertNoError(t, e.svc.Cluster.Activate(e.ctx))
	r.until("the new connection", func() bool { same(); return r.l.T.Status().Label == "Live" })
	testza.AssertEqual(t, names[5], r.selected())
	r.key(gui.KeyDown)
	testza.AssertEqual(t, names[6], r.selected())
	gone.until("its rows", func() bool { return gone.l.T.Body() == core.BodyRows })
}

// Every kind of cell in every tone, over a View of the test's own.
func TestEveryCell(t *testing.T) {
	str, state := realtime.StringCell, realtime.StateCell
	cols := []core.Column{
		{ID: "Name", Title: "Name", Pinned: true}, {ID: "Status", Title: "Status", Type: resource.RenderBadge},
		{ID: "Containers", Title: "Containers", Type: resource.RenderContainers}, {ID: "Done", Title: "Done", Type: resource.RenderProgress},
		{ID: "Owner", Title: "Controlled By", Type: resource.RenderControlledBy}, {ID: "Age", Title: "Age", Type: resource.RenderAge, Align: resource.AlignRight},
	}
	set := realtime.NewColumnSet(1, []string{"Name", "Name:health", "Status", "Containers", "Done", "Owner", "Age"})
	view := realtimetest.NewView()
	var recs []*realtime.Record
	add := func(name, health string, metadata bool, cells ...realtime.Cell) {
		recs = append(recs, &realtime.Record{
			UID: name, Name: name, Version: uint64(len(recs) + 1), Columns: set, MetadataOnly: metadata,
			Cells: append([]realtime.Cell{str(name), realtime.JSONCell([]byte(`{"level":"` + health + `"}`))}, cells...),
		})
	}
	pod := func(states ...string) realtime.Cell {
		out := `{"terminating":false,"containers":[`
		for i, s := range states {
			group, name, _ := strings.Cut(s, "/")
			if i > 0 {
				out += ","
			}
			out += fmt.Sprintf(`{"name":"c%d","group":%q,"state":%q,"restarts":%d}`, i, group, name, i%2)
		}
		return realtime.JSONCell([]byte(out + "]}"))
	}
	owner := realtime.JSONCell([]byte(`{"kind":"ReplicaSet","name":"x"}`))
	ago := func(d time.Duration) realtime.Cell { return realtime.TimeCell(time.Now().Add(-d)) }
	add("running", "healthy", false, str("Running"), pod("init/completed", "main/healthy", "main/healthy"), str("3/3"), owner, ago(100*time.Hour))
	add("pending", "progressing", false, str("ContainerCreating"), pod("init/starting", "main/creating", "main/unscheduled"), str("1/3"), owner, ago(90*time.Second))
	add("failing", "unhealthy", false, str("CrashLoopBackOff"), pod("main/crashloop", "main/failed", "main/blocked"), str("0/3"), owner, ago(5*time.Hour))
	add("terminating-with-a-name-that-is-far-too-long-for-the-column-it-is-in", "", false, str("Terminating"), pod("main/healthy", "ephemeral/healthy"), str("40%"), realtime.Cell{}, ago(time.Second))
	add("no-tone", "", false, str("ClusterIP"), pod("main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy", "main/healthy"), str("some"), owner, realtime.Cell{})
	add("computing", "", false, state(realtime.CellPending), state(realtime.CellPending), state(realtime.CellPending), state(realtime.CellPending), state(realtime.CellPending))
	add("details-on-their-way", "", true, state(realtime.CellPending), state(realtime.CellPending), state(realtime.CellPending), state(realtime.CellPending), ago(time.Hour))
	add("unavailable", "", false, state(realtime.CellUnavailable), state(realtime.CellUnavailable), state(realtime.CellUnavailable), state(realtime.CellUnavailable), state(realtime.CellUnavailable))
	add("failed-to-compute", "", false, state(realtime.CellError), state(realtime.CellError), state(realtime.CellError), state(realtime.CellError), state(realtime.CellError))
	view.Set(recs...)
	for name, theme := range map[string]gui.Theme{"dark": gui.ThemeDark, "light": gui.ThemeLight} {
		gui.SetTheme(theme)
		r := newRig(t, 1100, 420, core.Options{Layout: core.Layout{Shown: cols}})
		r.l.T.SetSource(view)
		r.l.Changed(r.w)
		r.w.TestRender(nil)
		for _, text := range []string{"Running", "CrashLoopBackOff", "3/3", "40%", "ReplicaSet", "4d", "…", "—", "!"} {
			testza.AssertTrue(t, slices.Contains(r.texts(), text), text)
		}
		r.shoot("cells-"+name+"-1x", 1)
		r.shoot("cells-"+name+"-2x", 2)
	}
	gui.SetTheme(gui.ThemeDark)
}

func TestLoading(t *testing.T) {
	view := realtimetest.NewView()
	view.SetStatus(realtime.Status{State: realtime.StateSyncing, Loaded: 0, Expected: 100000})
	r := newRig(t, 1000, 420, core.Options{Layout: core.Layout{Shown: []core.Column{{ID: "name", Title: "Name", Pinned: true}, {ID: "n", Title: "N"}}}})
	r.l.T.SetSource(view)
	r.l.Changed(r.w)
	r.until("placeholders", func() bool { return r.l.T.Body() == core.BodyLoading })
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.shows("Syncing 0 of 100,000"))
	r.shoot("loading", 1)

	// The first rows show while the rest loads.
	view.SetStatus(realtime.Status{State: realtime.StateSyncing, Loaded: 1, Expected: 100000})
	view.SetProvisional(true)
	view.Set(realtimetest.Rec("a", "first", 1, 1))
	r.l.Changed(r.w)
	r.until("the first row", func() bool { return r.shows("first") })
	testza.AssertTrue(t, r.shows("in load order"))
}

func TestScreenshots(t *testing.T) {
	e := startEngine(t, "pods=5000,churn=0")
	for name, theme := range map[string]gui.Theme{"dark": gui.ThemeDark, "light": gui.ThemeLight} {
		gui.SetTheme(theme)
		r := openList(t, e, synthetic.GVRPods, 1600, 900)
		r.live(5000)
		testza.AssertNoError(t, r.w.TestClick(r.rowIDs()[4]))
		r.key(gui.KeyDown)
		r.key(gui.KeyDown)
		body := r.shape("list:body-main")
		r.mouse(gui.EventMouseMove, body.X+50, body.Y+10*look.ListRow.Px()+5)
		r.shoot("pods-"+name+"-1x", 1)
		r.shoot("pods-"+name+"-2x", 2)

		narrow := openList(t, e, synthetic.GVRPods, 760, 420)
		narrow.live(5000)
		narrow.l.T.ScrollLeft(90)
		narrow.l.T.ScrollTo(1010)
		narrow.w.TestRender(nil)
		narrow.shoot("narrow-"+name, 1)
	}
	gui.SetTheme(gui.ThemeDark)
	for _, gvr := range []string{synthetic.GVRDeployments, synthetic.GVRNodes, synthetic.GVREvents} {
		r := openList(t, e, gvr, 1600, 500)
		r.until("rows", func() bool { return r.l.T.Total() > 0 && !r.l.T.Provisional() })
		r.shoot(gvr, 1)
	}
}
