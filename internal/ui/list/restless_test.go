package list

import (
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// A list sorted by what changes by itself: it is still under the hands of the
// user, and at its top stays the top.
func TestRestless(t *testing.T) {
	r := newRig(t, 40)
	r.table.SetLayout(Layout{Shown: []Column{{ID: "name", Title: "Name"}, {ID: "n", Title: "N", Restless: true}}})
	r.table.ToggleSort("n")
	testza.AssertEqual(t, realtime.Sort{ColumnID: "n", Descending: true}, r.table.Sort(), "the most first")
	says, _ := r.table.Order()
	testza.AssertEqual(t, "sorting…", says)
	r.table.SetSource(r.view)
	r.poll()

	backwards := func() {
		recs := slices.Clone(r.recs)
		slices.Reverse(recs)
		r.set(recs)
	}
	r.table.Select(2)
	r.table.Point(25)
	was := r.shown()
	backwards()
	testza.AssertEqual(t, was, r.shown(), "about to be clicked")
	testza.AssertEqual(t, r.table.touched.Add(calm), r.table.Wake())
	r.now = r.now.Add(calm)
	r.poll()
	testza.AssertEqual(t, []string{name(39), name(38)}, r.shown()[:2], "whoever is at the top looks at the first ones")
	testza.AssertEqual(t, name(2), r.selected())

	// Scrolled, the row under the pointer stays in its place.
	r.table.ScrollBy(100, false)
	r.poll()
	r.table.Point(35)
	held := r.shown()[3]
	backwards()
	r.now = r.now.Add(calm)
	r.poll()
	testza.AssertEqual(t, 3, r.place(held))

	r.table.ToggleSort("n")
	testza.AssertFalse(t, r.table.Sort().Descending)
}

func TestOrderSaid(t *testing.T) {
	r := newRig(t, 3)
	r.table.SortBy("n", true)
	r.table.SetSource(r.view)
	var learnt []*realtime.Reading
	r.table.learn = func(by *realtime.Reading) { learnt = append(learnt, by) }
	by := &realtime.Reading{At: noon}
	r.view.SetReading(nil, "no answer")
	r.poll()
	says, why := r.table.Order()
	testza.AssertEqual(t, "not sorted by N: No answer", says+": "+why)
	r.view.SetReading(by, "")
	r.poll()
	says, _ = r.table.Order()
	testza.AssertEqual(t, "", says)
	r.view.SetReading(by, "no answer")
	r.poll()
	says, _ = r.table.Order()
	testza.AssertEqual(t, "order of "+noon.Local().Format("15:04:05"), says)
	r.view.SetReading(nil, "")
	r.poll()
	testza.AssertEqual(t, []*realtime.Reading{by, nil}, learnt)
}

// What pods use is the first to give way, but for what the list is sorted by.
func TestFit_Usage(t *testing.T) {
	kind := &resource.Descriptor{}
	for _, c := range []resource.Column{{Name: "Name"}, {Name: "Namespace"}, {Name: "Status"}, {Name: "Age", Width: 80}, {ID: "cpu", Name: "CPU", RenderType: resource.RenderUsage}, {ID: "memory", Name: "Memory", RenderType: resource.RenderUsage}} {
		kind.Columns = append(kind.Columns, c)
	}
	fitted := func(room float32, sorted string) (ids []string, name float32) {
		l := Columns(kind, nil)
		l.Sort.ColumnID = sorted
		for _, c := range l.fit(room, false) {
			ids = append(ids, c.ID)
			if c.ID == NameID {
				name = c.Width
			}
		}
		return ids, name
	}
	in := []string{"Name", "Namespace", "Status", "Age", "cpu", "memory"}
	ids, width := fitted(1020, "Age")
	testza.AssertEqual(t, in, ids)
	testza.AssertEqual(t, float32(340), width)
	_, width = fitted(900, "Age")
	testza.AssertEqual(t, float32(220), width, "all fit with a narrower name")
	ids, width = fitted(800, "Age")
	testza.AssertEqual(t, in, ids)
	testza.AssertEqual(t, float32(270), width, "as if there was no memory")
	_, width = fitted(700, "Age")
	testza.AssertEqual(t, float32(320), width, "nor CPU")
	ids, _ = fitted(700, "memory")
	testza.AssertEqual(t, []string{"Name", "memory", "Namespace", "Status", "Age", "cpu"}, ids)
	ids, _ = fitted(800, "memory")
	testza.AssertEqual(t, []string{"Name", "Namespace", "Status", "Age", "memory", "cpu"}, ids)
}

func TestSortBy_RevealsWhatMoves(t *testing.T) {
	kind := &resource.Descriptor{Columns: []resource.Column{{Name: "Name"}, {Name: "Namespace"}, {Name: "Status"}, {Name: "Node"}, {ID: "cpu", Name: "CPU", RenderType: resource.RenderUsage}}}
	table := New(Options{RowHeight: 10, Layout: Columns(kind, nil), Now: func() time.Time { return noon }})
	table.SetSource(realtimetest.NewView())
	table.OneNamespace(true)
	table.Frame(650, 100)
	testza.AssertLen(t, table.Columns(), 5)
	table.ScrollLeft(1000)
	table.SortBy("cpu", true)
	testza.AssertEqual(t, "cpu", table.Columns()[1].ID)
	testza.AssertLen(t, table.Columns(), 4, "and the namespace, which is the same in all, went")
	testza.AssertEqual(t, float32(0), table.Left())
	testza.AssertTrue(t, table.Sees(resource.RenderUsage))
}

func TestSees(t *testing.T) {
	table := New(Options{RowHeight: 10, Layout: Layout{Shown: []Column{{ID: NameID, Pinned: true}, {ID: "a", Width: 200}, {ID: "b", Width: 200, Type: resource.RenderUsage}}}, Now: func() time.Time { return noon }})
	table.SetSource(realtimetest.NewView())
	table.Frame(500, 100)
	testza.AssertFalse(t, table.Sees(resource.RenderUsage))
	table.ScrollLeft(150)
	testza.AssertTrue(t, table.Sees(resource.RenderUsage))
}
