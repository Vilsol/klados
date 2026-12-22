package list

import (
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func TestDiag(t *testing.T) {
	r := newRig(t, 100)
	since := func(do func()) Diag {
		r.table.diag = Diag{}
		do()
		return r.table.Diag()
	}
	testza.AssertEqual(t, 0, r.table.Diag().Disturbed, "the first rows disturb nobody")

	// At the top a new row pushes the ten others down, but for the last.
	first := r.rec("p000a", 0)
	d := since(func() { r.set(slices.Insert(slices.Clone(r.recs), 0, first)) })
	testza.AssertEqual(t, Diag{Updates: 1, Disturbed: 1, Moved: 9, InsertedAbove: 1}, d)

	// Below them, or a new value, moves nothing.
	d = since(func() { r.set(append(slices.Clone(r.recs), r.rec("z", 0))) })
	testza.AssertEqual(t, Diag{Updates: 1}, d)

	// Scrolled, the rows on screen stay, and to scroll is no disturbance.
	d = since(func() {
		r.table.ScrollTo(300)
		r.table.Frame(300, 100)
		r.set(slices.Delete(slices.Clone(r.recs), 2, 5))
		r.table.ScrollTo(700)
		r.table.Frame(300, 100)
	})
	testza.AssertGreater(t, d.Updates, 1)
	testza.AssertEqual(t, 0, d.Disturbed)

	// None is left of what was on screen.
	r.table.ScrollTo(0)
	r.table.Frame(300, 100)
	d = since(func() { r.set(slices.Delete(slices.Clone(r.recs), 0, 20)) })
	testza.AssertEqual(t, Diag{Updates: 1, Disturbed: 1, Replaced: 1}, d)

	// Another query starts again.
	r.table.ToggleSort("n")
	r.table.SetSource(r.view)
	r.poll()
	testza.AssertEqual(t, Diag{Updates: 1, LoadingUpdates: 1}, r.table.Diag())
}

// A load ends with the order asked for, which moves rows once.
func TestDiagOfALoad(t *testing.T) {
	src := &loading{rows: []string{"c", "a"}}
	now := noon
	table := New(Options{Layout: Layout{Shown: []Column{{ID: "name"}}}, RowHeight: 10, Now: func() time.Time { return now }})
	poll := func() {
		now = now.Add(pace)
		table.Changed()
		table.Poll()
	}
	table.SetSource(src)
	table.Frame(300, 100)
	src.rows = []string{"c", "a", "b"}
	poll()
	testza.AssertEqual(t, Diag{Updates: 2, LoadingUpdates: 2}, table.Diag())
	src.rows = []string{"d", "c", "a", "b"}
	poll()
	testza.AssertEqual(t, 1, table.Diag().LoadingDisturbed)
	src.rows, src.done = []string{"a", "b", "c", "d"}, true
	poll()
	want := Diag{Updates: 4, LoadingUpdates: 3, Disturbed: 1, LoadingDisturbed: 1, Moved: 3, InsertedAbove: 1, Resorts: 1, ResortMoved: 4}
	testza.AssertEqual(t, want, table.Diag())

	// The details of a metadata-first load come in: nothing may move.
	src.details = 2
	poll()
	src.rows = []string{"b", "a", "c", "d"}
	poll()
	testza.AssertEqual(t, 1, table.Diag().DetailsUpdates)
	testza.AssertEqual(t, 1, table.Diag().DetailsDisturbed)
}

type loading struct {
	rows    []string
	done    bool
	details int64
}

func (*loading) Keys(int, int) ([]realtime.ObjectKey, int, uint64) { return nil, 0, 1 }

func (l *loading) Window(realtime.WindowRequest) realtime.WindowResult {
	w := realtime.WindowResult{Version: 1, Total: len(l.rows), Provisional: !l.done}
	for _, uid := range l.rows {
		w.Records = append(w.Records, realtimetest.Rec(uid, uid, 0, 1))
	}
	return w
}

func (l *loading) Status() realtime.Status {
	st := realtime.Status{State: realtime.StateSyncing}
	if l.done {
		st.State = realtime.StateLive
	}
	st.Details.Pending = l.details
	return st
}
