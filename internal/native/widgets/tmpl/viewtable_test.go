package tmpl

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail/detailtest"
	"github.com/Vilsol/klados/internal/ui/list"
)

// source is a cluster whose lists the test fills.
type source struct {
	*detailtest.Cluster
	rows, version int
	state         realtime.SourceState
	lists         []*opened
	// more are cells that all rows have.
	more  []string
	cells []realtime.Cell
}

type opened struct {
	*realtimetest.View
	ctx     context.Context
	id      cluster.ContextID
	gvr     string
	q       backend.Query
	asked   int
	changed func()
}

func (o *opened) Pending() bool                                                { return false }
func (o *opened) LoadDetails()                                                 {}
func (o *opened) Query() backend.Query                                         { return o.q }
func (o *opened) SetQuery(q backend.Query)                                     { o.q, o.asked = q, o.asked+1 }
func (o *opened) Descriptor() *resource.Descriptor                             { return nil }
func (o *opened) Facets([]realtime.FacetRequest, func([]realtime.FacetResult)) {}

func (s *source) OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List {
	o := &opened{View: realtimetest.NewView(), ctx: ctx, id: id, gvr: gvr, q: q, changed: changed}
	s.lists = append(s.lists, o)
	s.fill(o)
	return o
}

func (s *source) fill(o *opened) {
	columns := realtime.NewColumnSet(1, append([]string{"cel:name", "cel:n"}, s.more...))
	recs := make([]*realtime.Record, s.rows)
	for i := range recs {
		s.version++
		name := fmt.Sprintf("pod-%03d", i)
		recs[i] = &realtime.Record{UID: "u" + name, Name: name, Namespace: "shop", Version: uint64(s.version), Columns: columns, Cells: append([]realtime.Cell{realtime.StringCell(name), realtime.IntCell(int64(i))}, s.cells...)}
	}
	if s.rows > 0 || s.state != realtime.StateUnspecified {
		o.Set(recs...)
	}
	o.SetStatus(realtime.Status{State: s.state})
}

// open are the lists that somebody looks at.
func (s *source) open() (out []*opened) {
	for _, o := range s.lists {
		if o.ctx.Err() == nil {
			out = append(out, o)
		}
	}
	return out
}

func viewTableOf(k, more string) string {
	return fmt.Sprintf(`{"t":"table","k":%q,"source":"view","title":"Pods %s","columns":[
		{"id":"name","label":"Name","cell":{"t":"text","main":"text","parts":{"text":"cel:name"}},"sort":"cel:name"},
		{"id":"n","label":"N","align":"end","cell":{"t":"number","main":"number","parts":{"number":"cel:n"}},"sort":"cel:n"}],
		"view":{"query":{"context":"another","gvr":"core.v1.pods","namespaces":["shop"]}},"defaultSort":{"column":"name"}%s}`, k, k, more)
}

// viewRig is a rig at a table over a view of so many pods.
func viewRig(t testing.TB, width int, rows int, state realtime.SourceState, data string) (*rig, *source) {
	t.Helper()
	r := newRig(t, width, 700, page(""))
	s := &source{Cluster: r.cluster, rows: rows, state: state}
	r.p.opt.Site.Reads = s
	r.set(data)
	r.later(time.Second)
	return r, s
}

// later is the window after a while.
func (r *rig) later(d time.Duration) {
	r.now = r.now.Add(d)
	for _, v := range r.p.views {
		v.l.Changed(r.w)
	}
	r.w.InvalidateLayout()
	r.frames(4)
}

func (r *rig) podsShown() (out []string) {
	for i := range r.desk.nodes {
		if n := &r.desk.nodes[i]; n.Role == gui.AccessRoleListItem {
			out = append(out, n.Label)
		}
	}
	return out
}

// A panel that nobody looks at has no View, and neither has a table in a tab
// that is not the chosen one. Who comes back finds the place where they were.
func TestViewTableHoldsAViewWhileItIsLookedAt(t *testing.T) {
	tabs := `{"t":"tabs","k":"t","tabs":[{"id":"a","label":"A","blocks":[` + viewTableOf("one", "") + `]},{"id":"b","label":"B","blocks":[{"t":"text","k":"x","text":"nothing"}]}]}`
	r, s := viewRig(t, 800, 100, realtime.StateLive, page(tabs+","+viewTableOf("two", "")))
	testza.AssertLen(t, s.open(), 2)
	testza.AssertLen(t, r.w.TestDuplicateIDs(), 0)
	testza.AssertEqual(t, "k0a1b2c3d4e", string(s.lists[0].id), "the panel's cluster, not what the model names")

	one := r.p.views["one"].l
	one.T.ScrollTo(36 * 50)
	r.later(time.Second)
	testza.AssertContains(t, r.podsShown(), "pod-050")
	r.click("panel:t:tab-b")
	testza.AssertLen(t, s.open(), 1)
	r.click("panel:t:tab-a")
	r.later(time.Second)
	testza.AssertLen(t, s.open(), 2)
	testza.AssertContains(t, r.podsShown(), "pod-050")

	r.p.Rest()
	testza.AssertLen(t, s.open(), 0)
	r.later(time.Second)
	testza.AssertLen(t, s.open(), 2)
	r.p.Close()
	testza.AssertLen(t, s.open(), 0)
}

// The template, the search and the order are one query; another one is asked for
// only when it is another.
func TestViewTableAsks(t *testing.T) {
	r, s := viewRig(t, 800, 100, realtime.StateLive, page(viewTableOf("0", `,"search":true`)))
	o := s.lists[0]
	want := backend.Query{Namespaces: []string{"shop"}, Sort: realtime.Sort{ColumnID: "cel:name"}}
	testza.AssertEqual(t, want, o.q)
	r.click("panel:0:col:n")
	want.Sort = realtime.Sort{ColumnID: "cel:n"}
	testza.AssertEqual(t, want, o.q)
	r.p.views["0"].search = "web ns:shop"
	r.later(0)
	r.later(time.Second)
	want.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: "web"}, {Field: realtime.FilterNamespace, Value: "shop"}}
	testza.AssertEqual(t, want, o.q)
	asked := o.asked
	r.set(page(viewTableOf("0", `,"search":true,"footer":"new"`)))
	r.later(time.Second)
	testza.AssertEqual(t, asked, o.asked)
	r.set(page(strings.Replace(viewTableOf("0", `,"search":true`), `["shop"]`, `["shop","web"]`, 1)))
	r.later(time.Second)
	want.Namespaces = []string{"shop", "web"}
	testza.AssertEqual(t, want, o.q)
	testza.AssertLen(t, s.lists, 1)
	r.set(page(strings.Replace(viewTableOf("0", ""), "core.v1.pods", "core.v1.nodes", 1)))
	r.later(time.Second)
	testza.AssertEqual(t, "core.v1.nodes", s.open()[0].gvr)
	testza.AssertLen(t, s.open(), 1)
	testza.AssertEqual(t, "cel:n", s.open()[0].q.Sort.ColumnID, "the order is kept for the session")
}

func TestStatesOfAViewTable(t *testing.T) {
	for _, c := range []struct {
		state       realtime.SourceState
		rows        int
		says, grids string
	}{
		{realtime.StateSyncing, 0, "", ""},
		{realtime.StateSyncing, 5, "5 items · Syncing…", "5 items, Syncing…"},
		{realtime.StateLive, 1, "1 item", "1 items, Live"},
		{realtime.StateLive, 0, "Nobody", "0 items, Live"},
		{realtime.StatePartial, 5, "5 items · Partial", "5 items, Partial"},
		{realtime.StateForbidden, 0, "You are not allowed to list these objects", "0 items, Forbidden"},
		{realtime.StateDisconnected, 0, "Cluster unreachable", "0 items, Cluster unreachable"},
		{realtime.StateDisconnected, 5, "5 items · Cluster unreachable: The list goes on by itself once the cluster answers", "5 items, Cluster unreachable"},
	} {
		r, _ := viewRig(t, 800, c.rows, c.state, page(viewTableOf("0", `,"empty":"Nobody"`)))
		r.later(time.Second)
		grid := r.hears(gui.AccessRoleGrid, "Pods 0")
		testza.AssertEqual(t, c.grids, grid.Description)
		testza.AssertEqual(t, c.says == "", grid.State.Has(gui.AccessStateBusy))
		testza.AssertTrue(t, c.says == "" || r.reads(c.says), c.says+" in\n"+r.outline())
		testza.AssertLen(t, r.podsShown(), c.rows)
	}

	r, s := viewRig(t, 800, 5, realtime.StateLive, page(""))
	set := plugin.NewPermissionSet(&types.Permissions{})
	r.p.opt.Site.Access = &set
	r.set(page(viewTableOf("0", "")))
	r.later(time.Second)
	testza.AssertTrue(t, r.reads(`Not available: plugin "example" is not permitted to list core.v1.pods`))
	testza.AssertLen(t, s.lists, 0)
}

// As high as its rows up to twelve, and at its ends the wheel turns the page.
func TestViewTableInAPageThatScrolls(t *testing.T) {
	blocks := []string{viewTableOf("0", "")}
	for i := range 30 {
		blocks = append(blocks, fmt.Sprintf(`{"t":"text","k":"t%d","text":"line %d"}`, i, i))
	}
	r, s := viewRig(t, 800, 100, realtime.StateLive, page(strings.Join(blocks, ",")))
	table := r.p.views["0"].l.T
	height := func() float32 { return r.hears(gui.AccessRoleGrid, "Pods 0").H }
	testza.AssertEqual(t, float32(32+12*36), height())
	wheel := func(notches float32) {
		r.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: 300, MouseY: 200, ScrollY: -notches})
		for range 20 { // eased
			r.now = r.now.Add(50 * time.Millisecond)
			r.w.InvalidateLayout()
			r.frames(1)
		}
	}
	wheel(-1)
	testza.AssertEqual(t, float64(0), table.Top())
	testza.AssertTrue(t, r.w.ScrollVerticalOffset("page") == 0)
	wheel(1)
	testza.AssertTrue(t, table.Top() > 0)
	testza.AssertTrue(t, r.w.ScrollVerticalOffset("page") == 0, "the table has more")
	table.ScrollTo(table.MaxTop())
	r.later(time.Second)
	wheel(1)
	testza.AssertTrue(t, r.w.ScrollVerticalOffset("page") < 0, "it has no more")

	s.rows = 5
	s.fill(s.lists[0])
	r.later(time.Second)
	testza.AssertEqual(t, float32(32+5*36), height())
	testza.AssertEqual(t, list.BodyRows, table.Body())
	testza.AssertEqual(t, []string{"pod-000", "pod-001", "pod-002", "pod-003", "pod-004"}, slices.Compact(r.podsShown()))
}

// Every type of value in a cell, which only pictures show: NATIVE_SCREENSHOTS.
func TestGalleryOfViewTables(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	str, raw := realtime.StringCell, func(s string) realtime.Cell { return realtime.JSONCell([]byte(s)) }
	var columns, ids []string
	var cells []realtime.Cell
	add := func(label, kind, main, options string, parts ...any) {
		var of []string
		for i := 0; i < len(parts); i += 2 {
			id := "cel:" + label + parts[i].(string)
			of = append(of, fmt.Sprintf(`%q:%q`, parts[i], id))
			ids, cells = append(ids, id), append(cells, parts[i+1].(realtime.Cell))
		}
		columns = append(columns, fmt.Sprintf(`{"id":%q,"label":%q,"sort":"cel:n","cell":{"t":%q,"main":%q,"options":{%s},"parts":{%s}}}`, label, label, kind, main, options, strings.Join(of, ",")))
	}
	add("Mono", "text", "text", `"mono":true`, "text", str("sha256:0a1b2c"))
	add("Tone", "text", "text", `"tone":"warn"`, "text", str("watch out"))
	add("Dot", "badge", "badge", `"variant":"dot"`, "badge", str("Ready"), "tone", str("ok"))
	add("Chips", "chips", "chips", ``, "chips", raw(`["http","grpc","metrics","admin"]`))
	add("Progress", "progress", "progress", ``, "progress", realtime.DoubleCell(0.42))
	add("Meter", "meter", "meter.value", `"unit":"bytes"`, "meter.value", str("950Mi"), "meter.max", str("1Gi"))
	add("Ref", "ref", "ref", `"showKind":true`, "ref", raw(`{"kind":"Node","name":"n1","gvr":"core.v1.nodes"}`))
	add("Since", "duration", "since", ``, "since", str("2026-12-20T10:12:00Z"))
	add("Failed", "number", "number", ``, "number", str("x"))
	add("Empty", "text", "text", `"empty":"none"`, "text", str(""))
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, width := range []int{280, 1640} {
			r := newRig(t, width, 420, page(""))
			r.w.SetTheme(th)
			r.p.opt.Site.Reads = &source{Cluster: r.cluster, rows: 40, state: realtime.StateLive, more: ids, cells: cells}
			r.set(page(strings.Replace(viewTableOf("0", `,"search":true,"footer":"A footer of the template","select":"multi","rowActions":[{"t":"action","k":"0:row:a","id":"a","label":"Restart","kind":"patch","mutates":true},{"t":"action","k":"0:row:b","id":"b","label":"Drain","kind":"patch","mutates":true,"intent":"danger"},{"t":"action","k":"0:row:c","id":"c","label":"More of it","kind":"patch","mutates":true}]`), `"columns":[`, `"columns":[`+strings.Join(columns, ",")+",", 1)))
			r.later(time.Second)
			r.shoot(fmt.Sprintf("view-values-%s-%d", theme, width))
		}
	}
}
