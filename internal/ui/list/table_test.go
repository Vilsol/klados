package list

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// rig is a Table over a scripted View, 10 rows of 10 pixels in view.
type rig struct {
	*testing.T
	view  *realtimetest.View
	table *Table
	now   time.Time
	asked []realtime.Query
	recs  []*realtime.Record
	ver   uint64
}

func (r *rig) rec(uid string, n int64) *realtime.Record {
	r.ver++
	return realtimetest.Rec(uid, uid, n, r.ver)
}

func name(i int) string { return fmt.Sprintf("p%03d", i) }

func newRig(t *testing.T, rows int) *rig {
	r := &rig{T: t, view: realtimetest.NewView(), now: noon}
	r.table = New(Options{
		Layout:    Layout{Shown: []Column{{ID: "name", Title: "Name"}, {ID: "n", Title: "N"}}},
		RowHeight: 10,
		Now:       func() time.Time { return r.now },
		Query: func(s realtime.Sort, f realtime.Filter) {
			r.asked = append(r.asked, realtime.Query{Sort: s, Filter: f})
		},
	})
	for i := range rows {
		r.recs = append(r.recs, r.rec(name(i), 0))
	}
	r.view.Set(r.recs...)
	r.table.SetSource(r.view)
	r.table.Poll()
	r.table.Frame(300, 100)
	return r
}

// set changes the rows at the source and lets the Table see them.
func (r *rig) set(recs []*realtime.Record) bool {
	r.recs = recs
	r.view.Set(recs...)
	return r.poll()
}

// filter types a filter, and waits.
func (r *rig) filter(text string) {
	r.table.SetFilter(text)
	r.now = r.now.Add(typing)
	r.poll()
}

func (r *rig) poll() bool {
	r.now = r.now.Add(pace)
	r.table.Changed()
	changed := r.table.Poll()
	r.table.Frame(300, 100)
	return changed
}

func (r *rig) insert(at int, uids ...string) {
	recs := slices.Clone(r.recs)
	for i, uid := range uids {
		recs = slices.Insert(recs, at+i, r.rec(uid, 0))
	}
	r.set(recs)
}

func (r *rig) remove(uids ...string) {
	r.set(slices.DeleteFunc(slices.Clone(r.recs), func(rec *realtime.Record) bool { return slices.Contains(uids, rec.UID) }))
}

// shown is the row at each place on screen.
func (r *rig) shown() (out []string) {
	r.table.Rows(func(_ int, _ float32, row *Row) {
		if row == nil {
			out = append(out, "?")
		} else {
			out = append(out, row.Key.UID)
		}
	})
	return out
}

func (r *rig) place(uid string) int { return slices.Index(r.shown(), uid) }

func (r *rig) selected() string {
	k, ok := r.table.Selected()
	if !ok {
		return ""
	}
	return k.UID
}

func names(from, to int) (out []string) {
	for i := from; i < to; i++ {
		out = append(out, name(i))
	}
	return out
}

func TestShowsTheWindow(t *testing.T) {
	r := newRig(t, 1000)
	testza.AssertEqual(t, names(0, 10), r.shown())
	testza.AssertEqual(t, 1000, r.table.Total())
	testza.AssertEqual(t, BodyRows, r.table.Body())

	r.table.ScrollTo(5005) // between two rows: both show in part
	r.table.Frame(300, 100)
	testza.AssertEqual(t, names(500, 511), r.shown())
	r.table.Rows(func(i int, y float32, _ *Row) { testza.AssertEqual(t, float32((i-500)*10-5), y) })

	r.table.ScrollTo(1e9)
	r.table.Frame(300, 100)
	testza.AssertEqual(t, names(990, 1000), r.shown())
	testza.AssertEqual(t, 992, r.table.RowAt(25))
	testza.AssertEqual(t, -1, r.table.RowAt(100))
}

// Frames without news do not read the source again, and a small scroll reads
// it only when it leaves what was read around the screen.
func TestReadsOnlyWhatItNeeds(t *testing.T) {
	r := newRig(t, 1000)
	calls := r.view.WindowCalls()
	for i := range overscan {
		r.table.ScrollTo(float64(i) * 10)
		r.table.Frame(300, 100)
		r.now = r.now.Add(time.Second)
		r.table.Poll()
	}
	testza.AssertEqual(t, calls, r.view.WindowCalls())
	r.table.ScrollTo(overscan*10 + 20)
	r.table.Frame(300, 100)
	testza.AssertEqual(t, calls+1, r.view.WindowCalls())
}

func TestAtTheTopNewRowsShow(t *testing.T) {
	r := newRig(t, 50)
	r.insert(0, "new")
	testza.AssertEqual(t, append([]string{"new"}, names(0, 9)...), r.shown())
}

func TestScrolledTheFirstRowStays(t *testing.T) {
	r := newRig(t, 100)
	r.table.ScrollTo(205)
	r.table.Frame(300, 100)
	want := r.shown()
	r.insert(3, "a", "b", "c")
	testza.AssertEqual(t, want, r.shown())
	testza.AssertEqual(t, 235.0, r.table.Top())
	r.remove("a", "p001", "p002", "p003")
	testza.AssertEqual(t, want, r.shown())
	// The first whole row goes: the one after it stays where it is.
	r.remove("p021")
	testza.AssertEqual(t, 2, r.place("p022"))
}

func TestTheRowUnderThePointerStays(t *testing.T) {
	r := newRig(t, 100)
	r.table.Point(45)
	r.insert(0, "a", "b")
	testza.AssertEqual(t, 4, r.place("p004"))
	r.insert(5, "c") // between the top and it
	testza.AssertEqual(t, 4, r.place("p004"))
	testza.AssertEqual(t, 4, r.place("p004"))
	r.remove("p004") // its neighbour takes over
	testza.AssertEqual(t, 5, r.place("p005"))
	r.table.Point(-1)
	r.table.ScrollTo(0)
	r.insert(0, "d")
	testza.AssertEqual(t, 0, r.place("d"))
}

func TestTheSelectedRowStays(t *testing.T) {
	r := newRig(t, 100)
	r.table.Select(3)
	r.insert(0, "a", "b", "c")
	testza.AssertEqual(t, 3, r.place("p003"))
	testza.AssertEqual(t, "p003", r.selected())

	// It moves in a sort by what changes: the view goes with it.
	recs := slices.Clone(r.recs)
	i := slices.IndexFunc(recs, func(rec *realtime.Record) bool { return rec.UID == "p003" })
	moved := r.rec("p003", 9)
	recs = slices.Insert(slices.Delete(recs, i, i+1), 60, moved)
	r.set(recs)
	testza.AssertEqual(t, 3, r.place("p003"))
	testza.AssertEqual(t, "p003", r.selected())
}

func TestKeysMoveByObject(t *testing.T) {
	r := newRig(t, 100)
	move := func(m Move) string {
		k, _ := r.table.Move(m)
		r.table.Frame(300, 100)
		testza.AssertEqual(t, k.UID, r.selected())
		testza.AssertGreaterOrEqual(t, r.place(k.UID), 0) // on screen
		return k.UID
	}
	testza.AssertEqual(t, "p000", move(Down))
	testza.AssertEqual(t, "p001", move(Down))
	testza.AssertEqual(t, "p000", move(Up))
	testza.AssertEqual(t, "p000", move(Up))
	testza.AssertEqual(t, "p009", move(PageDown))
	testza.AssertEqual(t, "p018", move(PageDown))
	testza.AssertEqual(t, "p009", move(PageUp))
	testza.AssertEqual(t, "p099", move(End))
	testza.AssertEqual(t, "p099", move(Down))
	testza.AssertEqual(t, "p000", move(Home))

	// From where it is now, also when that is far off screen.
	testza.AssertEqual(t, "p009", move(PageDown))
	r.table.ScrollTo(700)
	r.table.Frame(300, 100)
	r.insert(0, "a", "b", "c")
	testza.AssertEqual(t, "p010", move(Down))

	// From where it was, once it is gone: next is the one that took its place.
	r.remove("p010")
	testza.AssertEqual(t, "p010", r.selected())
	testza.AssertEqual(t, "p011", move(Down))
	r.remove("p011")
	testza.AssertEqual(t, "p009", move(Up))
	r.remove("p008", "p009", "p012")
	testza.AssertEqual(t, "p013", move(Down))

	r.set(nil)
	_, ok := r.table.Move(Down)
	testza.AssertFalse(t, ok)
}

func TestASelectedObjectThatComesBackIsSelected(t *testing.T) {
	r := newRig(t, 30)
	r.table.Select(4)
	all := r.recs
	r.remove("p004")
	r.set(all)
	testza.AssertEqual(t, "p004", r.selected())
	k, _ := r.table.Move(Down)
	testza.AssertEqual(t, "p005", k.UID)
}

// A new query: the rows of the old one stay until the new one answers, which
// shows from its top. The keys start there; the selection is the same object.
func TestQueryChange(t *testing.T) {
	r := newRig(t, 100)
	r.table.ScrollTo(300)
	r.table.Frame(300, 100)
	r.table.Select(31)
	old := r.shown()

	r.table.ToggleSort("n")
	testza.AssertEqual(t, realtime.Sort{ColumnID: "n"}, r.asked[0].Sort)
	r.poll()
	testza.AssertEqual(t, old, r.shown())
	next := realtimetest.NewView() // version 0: no answer yet
	r.table.SetSource(next)
	r.poll()
	testza.AssertEqual(t, old, r.shown())

	r.view = next
	slices.Reverse(r.recs)
	r.set(r.recs)
	testza.AssertEqual(t, "p099", r.shown()[0])
	testza.AssertEqual(t, "p031", r.selected())
	k, _ := r.table.Move(Down)
	testza.AssertEqual(t, "p099", k.UID)

	r.table.ToggleSort("n")
	testza.AssertEqual(t, realtime.Sort{ColumnID: "n", Descending: true}, r.asked[1].Sort)
	r.table.ToggleSort("name")
	testza.AssertEqual(t, realtime.Sort{ColumnID: "name"}, r.asked[2].Sort)
	r.filter("a ns:b")
	testza.AssertEqual(t, 2, len(r.asked[3].Filter.Terms))
	testza.AssertEqual(t, realtime.Sort{ColumnID: "name"}, r.asked[3].Sort)
	r.filter("a  ns:b ") // the same filter
	testza.AssertEqual(t, 4, len(r.asked))
}

// A filter waits until the user stops typing, as in the web list. One that
// cannot be asked for leaves the rows as they are and says why.
func TestAFilterIsAskedForOnceItIsTyped(t *testing.T) {
	r := newRig(t, 100)
	asked := len(r.asked)
	for _, s := range []string{"w", "we", "web"} {
		r.table.SetFilter(s)
		testza.AssertEqual(t, s, r.table.Filter())
		r.now = r.now.Add(typing - 1)
		r.table.Poll()
	}
	testza.AssertEqual(t, asked, len(r.asked))
	testza.AssertEqual(t, r.now.Add(1), r.table.Wake())
	r.now = r.table.Wake()
	r.table.Poll()
	testza.AssertEqual(t, asked+1, len(r.asked))
	web := []realtime.FilterTerm{{Field: realtime.FilterName, Value: "web"}}
	testza.AssertEqual(t, web, r.asked[asked].Filter.Terms)

	r.filter("web or ")
	testza.AssertContains(t, r.table.Refused(), "OR is not supported")
	testza.AssertEqual(t, asked+1, len(r.asked))
	testza.AssertEqual(t, 100, r.table.Total())
	r.table.ToggleSort("name")
	testza.AssertEqual(t, web, r.asked[asked+1].Filter.Terms, "the rows are still those of the last good one")
	r.filter("web orders")
	testza.AssertEqual(t, "", r.table.Refused())
	testza.AssertEqual(t, 2, len(r.asked[asked+2].Filter.Terms))
}

// Until a new filter is answered, an empty list still is what the one before
// left: not "nothing there at all" for the moment after clearing a filter.
func TestAnEmptyListIsDescribedByTheFilterItAnswers(t *testing.T) {
	r := newRig(t, 100)
	answer := func(recs []*realtime.Record) {
		next := realtimetest.NewView()
		r.table.SetSource(next)
		r.view = next
		r.set(recs)
	}
	all := r.recs
	testza.AssertFalse(t, r.table.Filtered())

	r.filter("nothing")
	testza.AssertFalse(t, r.table.Filtered())
	answer(nil)
	testza.AssertEqual(t, 0, r.table.Total())
	testza.AssertTrue(t, r.table.Filtered())

	r.filter("")
	testza.AssertEqual(t, 0, r.table.Total())
	testza.AssertTrue(t, r.table.Filtered())
	answer(all)
	testza.AssertEqual(t, 100, r.table.Total())
	testza.AssertFalse(t, r.table.Filtered())
}

// pendingSource answers for the old query for as long as it is pending.
type pendingSource struct {
	*realtimetest.View
	pending bool
}

func (p *pendingSource) Pending() bool { return p.pending }

func TestASourceThatSaysItIsPending(t *testing.T) {
	r := newRig(t, 100)
	src := &pendingSource{View: r.view}
	r.table.SetSource(src)
	r.poll()
	r.table.ScrollTo(300)
	r.table.Frame(300, 100)
	src.pending = true // other namespaces, say: the Table did not ask
	r.insert(0, "a")
	testza.AssertEqual(t, names(30, 40), r.shown())
	src.pending = false
	r.poll()
	testza.AssertEqual(t, "a", r.shown()[0])
}

func TestOnlyWhatShowsIsRedrawn(t *testing.T) {
	r := newRig(t, 100)
	change := func(i int, n int64) bool {
		recs := slices.Clone(r.recs)
		recs[i] = r.rec(recs[i].UID, n)
		return r.set(recs)
	}
	testza.AssertFalse(t, change(12, 5)) // read, but below the screen
	testza.AssertFalse(t, change(50, 5))
	testza.AssertFalse(t, change(3, 0)) // another version that shows the same
	testza.AssertTrue(t, change(3, 1))
	testza.AssertFalse(t, r.poll())

	// Two changes at once are read once, the second when its time has come.
	recs := slices.Clone(r.recs)
	recs[4] = r.rec(recs[4].UID, 7)
	r.view.Set(recs...)
	r.table.Changed()
	testza.AssertFalse(t, r.table.Poll())
	testza.AssertEqual(t, r.table.readAt.Add(pace), r.table.Wake())
	r.now = r.table.Wake()
	testza.AssertTrue(t, r.table.Poll())
	testza.AssertTrue(t, r.table.Wake().IsZero()) // and then never again
}

func TestAgesTickByThemselves(t *testing.T) {
	r := newRig(t, 0)
	cols := realtime.NewColumnSet(7, []string{"name", "age"})
	r.table.SetLayout(Layout{Shown: []Column{{ID: "name"}, {ID: "age", Type: resource.RenderAge}}})
	rec := func(uid string, d time.Duration) *realtime.Record {
		rec := r.rec(uid, 0)
		rec.Columns, rec.Cells = cols, []realtime.Cell{realtime.StringCell(uid), realtime.TimeCell(r.now.Add(pace).Add(-d))}
		return rec
	}
	r.set([]*realtime.Record{rec("a", 90*time.Second), rec("b", 3*time.Hour)})
	age := func(i int) string { return r.table.at(i).Cells[1].Text }
	testza.AssertEqual(t, "1m", age(0))
	calls := r.view.WindowCalls()

	testza.AssertEqual(t, r.now.Add(30*time.Second), r.table.Wake())
	r.now = r.now.Add(29 * time.Second)
	testza.AssertFalse(t, r.table.Poll())
	r.now = r.now.Add(time.Second)
	testza.AssertTrue(t, r.table.Poll())
	testza.AssertEqual(t, "2m", age(0))
	testza.AssertEqual(t, "3h", age(1))
	testza.AssertEqual(t, calls, r.view.WindowCalls())
}

func TestBodies(t *testing.T) {
	st := func(s realtime.SourceState) realtime.Status { return realtime.Status{State: s} }
	r := &rig{T: t, view: realtimetest.NewView(), now: noon}
	r.table = New(Options{RowHeight: 10, Now: func() time.Time { return r.now }})
	testza.AssertEqual(t, BodyBlank, r.table.Body())
	testza.AssertEqual(t, noon.Add(quiet), r.table.Wake())
	r.view.SetStatus(st(realtime.StateSyncing))
	r.table.SetSource(r.view)
	r.now = r.now.Add(quiet)
	testza.AssertTrue(t, r.table.Poll())
	testza.AssertEqual(t, BodyLoading, r.table.Body())

	// A state that may pass is drawn once it lasts.
	r.view.SetStatus(st(realtime.StateDisconnected))
	r.poll()
	testza.AssertEqual(t, BodyLoading, r.table.Body())
	r.now = r.table.Wake()
	testza.AssertTrue(t, r.table.Poll())
	testza.AssertEqual(t, BodyStatus, r.table.Body())
	testza.AssertEqual(t, "Cluster unreachable", r.table.Status().Label)

	r.view.SetStatus(st(realtime.StateLive))
	r.poll()
	testza.AssertEqual(t, BodyEmpty, r.table.Body())
	r.set([]*realtime.Record{r.rec("a", 0)})
	testza.AssertEqual(t, BodyRows, r.table.Body())

	r.view.SetStatus(st(realtime.StateForbidden))
	r.set(nil)
	r.now = r.now.Add(settle)
	r.poll()
	testza.AssertEqual(t, BodyStatus, r.table.Body())
	testza.AssertEqual(t, "You are not allowed to list these objects", r.table.Status().Message)
}

func TestStatusInWords(t *testing.T) {
	for want, st := range map[string]realtime.Status{
		"Live":                                     {State: realtime.StateLive},
		"Syncing 1,200 of 100,000":                 {State: realtime.StateSyncing, Loaded: 1200, Expected: 100000},
		"Syncing 77…":                              {State: realtime.StateSyncing, Synced: 77},
		"Computing 5,000 rows…":                    {State: realtime.StateSyncing, Message: "computing 5000 rows"},
		"Loading details 1,000 of 3,000":           {State: realtime.StateLive, Details: realtime.Details{Pending: 2000, Loaded: 1000}},
		"Details not loaded":                       {State: realtime.StateLive, Details: realtime.Details{Pending: 2000, OnDemand: true}},
		"Details failing":                          {State: realtime.StateLive, Details: realtime.Details{Pending: 2000, State: realtime.StateError}},
		"Details not loading":                      {State: realtime.StateLive, Details: realtime.Details{Pending: 2000, State: realtime.StateUnsupported}},
		"Partial · Details not loaded":             {State: realtime.StatePartial, Details: realtime.Details{Pending: 2, OnDemand: true}},
		"Filter waits for details 4,000 of 10,000": {State: realtime.StateSyncing, Message: "Filter waits for details: 4000 of 10000"},
		"Connecting…":                              {},
	} {
		testza.AssertEqual(t, want, statusOf(st).Label)
	}
	testza.AssertEqual(t, "boom", statusOf(realtime.Status{State: realtime.StateError, Message: "boom"}).Message)
	refused := statusOf(realtime.Status{State: realtime.StatePartial, Message: "ns-1 is forbidden", Details: realtime.Details{State: realtime.StateForbidden, Message: "no"}})
	testza.AssertEqual(t, "no. ns-1 is forbidden", refused.Message)
	testza.AssertEqual(t, Warn, refused.Tone)
}

// The connection goes and the list loads again from nothing: the rows and the
// selection stay where they are until it is complete.
func TestAReconnect(t *testing.T) {
	r := newRig(t, 100)
	r.table.ScrollTo(300)
	r.table.Frame(300, 100)
	r.table.Select(33)
	want := r.shown()
	all := r.recs

	r.view.SetStatus(realtime.Status{State: realtime.StateDisconnected})
	r.poll()
	testza.AssertFalse(t, r.table.Status().Stale) // too soon to say
	r.now = r.now.Add(settle)
	r.poll()
	testza.AssertTrue(t, r.table.Status().Stale)

	r.view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	for _, n := range []int{0, 7, 20} {
		r.set(all[:n])
		testza.AssertEqual(t, want, r.shown())
	}
	r.view.SetStatus(realtime.Status{State: realtime.StateLive})
	r.set(all[1:])
	testza.AssertEqual(t, want, r.shown())
	testza.AssertEqual(t, "p033", r.selected())
	testza.AssertEqual(t, "Live", r.table.Status().Label)

	// All gone and complete is what it says.
	r.set(nil)
	testza.AssertEqual(t, BodyEmpty, r.table.Body())
}

func TestTheWheelEases(t *testing.T) {
	r := newRig(t, 1000)
	r.table.ScrollBy(60, true)
	r.table.ScrollBy(60, true)
	last, frames := 0.0, 0
	for r.table.Frame(300, 100) {
		testza.AssertGreater(t, r.table.Top(), last)
		last = r.table.Top()
		r.now = r.now.Add(16 * time.Millisecond)
		frames++
	}
	testza.AssertEqual(t, 120.0, r.table.Top())
	testza.AssertLess(t, frames, 25)

	// Rows that come in above while it eases do not change where it ends.
	r.table.ScrollBy(100, true)
	r.table.Frame(300, 100)
	first := r.shown()[len(r.shown())-1]
	r.insert(0, "a", "b", "c")
	for r.table.Frame(300, 100) {
		r.now = r.now.Add(16 * time.Millisecond)
	}
	testza.AssertEqual(t, 250.0, r.table.Top())
	testza.AssertGreaterOrEqual(t, r.place(first), 0)

	r.table.ScrollBy(-1e6, false)
	testza.AssertEqual(t, 0.0, r.table.Top())
	r.table.ScrollBy(-60, true)
	testza.AssertFalse(t, r.table.Frame(300, 100))
}

func TestAnotherRowHeightKeepsTheFirstRow(t *testing.T) {
	r := newRig(t, 1000)
	r.table.ScrollTo(5000)
	r.table.SetRowHeight(20)
	r.table.Frame(300, 100)
	testza.AssertEqual(t, names(500, 505), r.shown())
}

// Under any churn the held row stays put, the selection is the same object,
// and what is shown is what the source has.
func TestChurn(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	r := newRig(t, 300)
	next := 1000
	for step := range 3000 {
		switch rnd.IntN(12) {
		case 0:
			r.table.ScrollTo(float64(rnd.IntN(3000)))
			r.table.Frame(300, 100)
		case 1:
			r.table.Point(float32(rnd.IntN(100)))
		case 2:
			r.table.Point(-1)
		case 3:
			r.table.Move(Move(rnd.IntN(6)))
			r.table.Frame(300, 100)
		}
		hold := r.table.hold(0)
		var held string
		place := -1
		if len(hold) > 0 {
			held, place = hold[0].UID, r.place(hold[0].UID)
		}
		selected := r.selected()

		recs := slices.Clone(r.recs)
		for range rnd.IntN(8) {
			i := rnd.IntN(len(recs))
			switch rnd.IntN(3) {
			case 0:
				recs = slices.Insert(recs, i, r.rec(name(next), 0))
				next++
			case 1:
				if recs[i].UID != held && len(recs) > 200 {
					recs = slices.Delete(recs, i, i+1)
				}
			case 2: // moves
				rec := r.rec(recs[i].UID, rnd.Int64N(100))
				recs = slices.Insert(slices.Delete(recs, i, i+1), rnd.IntN(len(recs)), rec)
			}
		}
		r.set(recs)

		at := slices.IndexFunc(recs, func(rec *realtime.Record) bool { return rec.UID == held })
		if place >= 0 && at >= 11 && at < len(recs)-11 { // not where the list ends
			testza.AssertEqual(t, place, r.place(held), fmt.Sprint("step ", step))
		}
		testza.AssertEqual(t, selected, r.selected())
		first, _ := r.table.window()
		for i, uid := range r.shown() {
			testza.AssertEqual(t, recs[first+i].UID, uid)
		}
		if t.Failed() {
			return
		}
	}
}

// A frame that comes before the Poll that Wake asked for takes note of the
// placeholders that are due.
func TestBodies_ThatTimeAloneChanges(t *testing.T) {
	r := &rig{T: t, view: realtimetest.NewView(), now: noon}
	r.table = New(Options{RowHeight: 10, Now: func() time.Time { return r.now }})
	r.view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	r.table.SetSource(r.view)
	r.table.Poll()
	r.table.Frame(300, 100)
	blank := r.table.Version()
	r.now = r.now.Add(2 * quiet)
	r.table.Frame(300, 100)
	testza.AssertEqual(t, BodyLoading, r.table.Body())
	testza.AssertNotEqual(t, blank, r.table.Version())
}

// A list begins where the last run left it, once it has so many rows.
func TestBeginsScrolled(t *testing.T) {
	r := newRig(t, 100)
	at := func(top float64) *Table {
		table := New(Options{RowHeight: 10, Now: func() time.Time { return r.now }, Top: top})
		table.Frame(800, 50)
		testza.AssertEqual(t, 0.0, table.Top())
		testza.AssertEqual(t, top, table.Place())
		r.view.SetStatus(realtime.Status{State: realtime.StatePartial})
		table.SetSource(r.view)
		table.Frame(800, 50)
		testza.AssertEqual(t, 0.0, table.Top(), "more rows may come above")
		r.view.SetStatus(realtime.Status{State: realtime.StateLive})
		table.Changed()
		r.now = r.now.Add(time.Second)
		table.Poll()
		r.now = r.now.Add(time.Second)
		table.Frame(800, 50)
		return table
	}
	testza.AssertEqual(t, 300.0, at(300).Top())
	table := at(5000)
	testza.AssertEqual(t, table.MaxTop(), table.Top(), "there are fewer rows now")
	table.ScrollTo(0)
	table.Frame(800, 50)
	testza.AssertEqual(t, 0.0, table.Place())
}
