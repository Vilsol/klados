package view

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func fixture(t *testing.T) *realtimetest.ViewsFixture {
	return realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return New(context.Background(), deps.Stores, deps.Projector)
	})
}

func pods() realtime.Scope { return realtime.Scope{Context: "c", GVR: "core.v1.pods"} }

func TestImplies(t *testing.T) {
	name := func(v string, neg bool) realtime.FilterTerm {
		return realtime.FilterTerm{Field: realtime.FilterName, Value: v, Negated: neg}
	}
	ns := realtime.FilterTerm{Field: realtime.FilterNamespace, Value: "a"}
	f := func(terms ...realtime.FilterTerm) realtime.Filter { return realtime.Filter{Terms: terms} }
	testza.AssertTrue(t, implies(f(name("web", false)), f()))
	testza.AssertTrue(t, implies(f(name("Web-1", false)), f(name("web", false))))
	testza.AssertTrue(t, implies(f(name("web", false), ns), f(ns)))
	testza.AssertFalse(t, implies(f(name("we", false)), f(name("web", false))))
	testza.AssertFalse(t, implies(f(name("web", true)), f(name("we", true))))
	testza.AssertFalse(t, implies(f(name("web", false)), f(ns)))
}

// A family binds before its first member joins (Acquire publishes the
// member after starting the family): with no member yet, every scoped
// metadata Record whose sort cell is pending holds the sort back.
func TestFamilyWithoutMembersWaitsForDetails(t *testing.T) {
	cols := realtime.NewAliasedColumnSet(1, []string{"n"}, map[string]string{"sort:n": "n"})
	recs := map[string]*realtime.Record{}
	for i := range 3 {
		uid := fmt.Sprint(i)
		recs[uid] = &realtime.Record{UID: uid, Name: uid, MetadataOnly: true, Columns: cols, Cells: []realtime.Cell{realtime.StateCell(realtime.CellPending)}}
	}
	s := newSorter(realtime.Sort{ColumnID: "n"})
	f := &family{sorter: s, sortID: s.id, cur: arrivalSorter(map[string]uint64{}), scoped: map[string]*realtime.Record{}}
	testza.AssertEqual(t, 3, f.detailsWaitIn(recs, nil))
	f.rebuild(recs, f.arrivals(recs), nil, "test")
	testza.AssertEqual(t, 3, f.detailsWait(nil))
	testza.AssertTrue(t, f.provisional, "arrival order waiting for details is provisional")
}

func TestFiltersShareByNormalisedTerms(t *testing.T) {
	f := fixture(t)
	a := realtime.FilterTerm{Field: realtime.FilterName, Value: "web"}
	b := realtime.FilterTerm{Field: realtime.FilterLabel, Value: "app=x"}
	v1, _ := f.View(realtime.Query{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{a, b}}})
	v2, _ := f.View(realtime.Query{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{b, a, b}}})
	v3, _ := f.View(realtime.Query{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{a}}})
	testza.AssertTrue(t, v1 == v2)
	testza.AssertFalse(t, v1 == v3)
}

// A column that appears after the View opened (a plugin loading) is pending
// for every Record until the Stores backfill it, and the View says so.
func TestSortColumnAppearingLaterIsSyncing(t *testing.T) {
	f := fixture(t)
	f.Acquire(realtimetest.Key(""))
	f.Live(realtimetest.Key(""), [4]string{"a", "ns", "a", "1"}, [4]string{"b", "ns", "b", "1"}, [4]string{"c", "ns", "c", "1"})
	v, _ := f.View(realtime.Query{Scope: pods(), Sort: realtime.Sort{ColumnID: "spec.n", Descending: true}})
	realtimetest.Eventually(t, "live", func() bool { return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{}).Total == 3 })

	f.Proj.SetColumns("core.v1.pods", []string{"metadata.name", "gen"})
	realtimetest.Eventually(t, "unsorted without the column", func() bool {
		return slices.Equal(uidsOf(v.Window(realtime.WindowRequest{Limit: 10}).Records), []string{"a", "b", "c"})
	})
	testza.AssertEqual(t, realtime.StateLive, v.Status().State)

	open := f.Proj.Gate("b")
	f.Proj.SetColumns("core.v1.pods", []string{"metadata.name", "spec.n", "gen"})
	realtimetest.Eventually(t, "syncing while b is backfilled", func() bool {
		st := v.Status()
		return st.State == realtime.StateSyncing && strings.HasPrefix(st.Message, "computing")
	})
	open()
	realtimetest.Eventually(t, "sorted and live after the backfill", func() bool {
		return v.Status().State == realtime.StateLive && slices.Equal(uidsOf(v.Window(realtime.WindowRequest{Limit: 10}).Records), []string{"c", "b", "a"})
	})
}

func TestWindowEdges(t *testing.T) {
	f := fixture(t)
	f.Acquire(realtimetest.Key(""))
	var objs [][4]string
	for i := range 30 {
		objs = append(objs, [4]string{fmt.Sprintf("u%02d", i), "a", fmt.Sprintf("p%02d", i), "1"})
	}
	f.Live(realtimetest.Key(""), objs...)
	v, _ := f.View(realtime.Query{Scope: pods()})
	realtimetest.Eventually(t, "rows", func() bool { return v.Window(realtime.WindowRequest{}).Total == 30 })
	testza.AssertLen(t, v.Window(realtime.WindowRequest{Offset: -5, Limit: 3}).Records, 3)
	testza.AssertLen(t, v.Window(realtime.WindowRequest{Offset: 40, Limit: 3}).Records, 0)
	testza.AssertLen(t, v.Window(realtime.WindowRequest{Offset: 3, Limit: 0}).Records, 0)
	keys, total, _ := v.Keys(28, 0)
	testza.AssertEqual(t, 30, total)
	testza.AssertEqual(t, []string{"u28", "u29"}, []string{keys[0].UID, keys[1].UID})
	keys, _, _ = v.Keys(31, 5)
	testza.AssertLen(t, keys, 0)
}

func TestFacetTablesAreBounded(t *testing.T) {
	f := fixture(t)
	f.Acquire(realtimetest.Key(""))
	f.Live(realtimetest.Key(""), [4]string{"a", "ns", "a", "1"})
	v, _ := f.View(realtime.Query{Scope: pods()})
	realtimetest.Eventually(t, "rows", func() bool { return v.Window(realtime.WindowRequest{}).Total == 1 })
	for i := range 3 * maxFacetTables {
		res := v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetLabelValue, Key: fmt.Sprint("k", i), Limit: 3}, {Kind: realtime.FacetNamespace, Limit: 3}})
		testza.AssertEqual(t, []realtime.FacetValue{{Value: "ns", Count: 1}}, res[1].Values)
	}
	fam := v.(*member).fam
	fam.mu.RLock()
	n := len(fam.facets.tables)
	fam.mu.RUnlock()
	testza.AssertTrue(t, n <= maxFacetTables, n)
}

// Each View in its grace holds a family, whose Coverage holds Stores and
// their API watches, so repeated open-and-release (UpdateView to a new
// scope) must not keep one per cycle for the whole grace.
func TestChurnKeepsAtMostMaxIdleViews(t *testing.T) {
	var views *Views
	f := realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		views = NewWithOptions(context.Background(), deps.Stores, deps.Projector, Options{Grace: time.Minute})
		return views
	})
	t.Cleanup(views.Close)
	held, _ := f.View(realtime.Query{Scope: realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: []string{"held"}}})
	for i := range 500 {
		q := realtime.Query{Scope: realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: []string{fmt.Sprintf("n%d", i)}}}
		if i%2 == 1 {
			q.Filter = realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "x"}}}
		}
		_, release := f.View(q)
		release()
	}
	views.mu.Lock()
	idle, families := 0, len(views.families)
	for _, fam := range views.families {
		for _, m := range fam.members {
			if m.refs == 0 {
				idle++
			}
		}
	}
	views.mu.Unlock()
	testza.AssertTrue(t, idle <= DefaultMaxIdle, idle)
	testza.AssertTrue(t, families <= DefaultMaxIdle+1, families)
	realtimetest.Eventually(t, "Stores of dropped Views stopped", func() bool { return f.Sources.Running() <= DefaultMaxIdle+1 })
	src, err := f.Sources.Latest(realtimetest.Key("held"))
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, src.Stopped(), "churn dropped a held View's Store")
	testza.AssertEqual(t, 0, held.Window(realtime.WindowRequest{Limit: 1}).Total)
}

func TestFamilyOutlivesItsLastReferenceByTheGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var views *Views
		f := realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
			views = NewWithOptions(context.Background(), deps.Stores, deps.Projector, Options{Grace: 150 * time.Millisecond})
			return views
		})
		t.Cleanup(views.Close)
		f.Acquire(realtimetest.Key(""))
		f.Live(realtimetest.Key(""), [4]string{"a", "ns", "a", "1"})
		q := realtime.Query{Scope: pods(), Sort: realtime.Sort{ColumnID: "spec.n"}}
		family := func() *family {
			views.mu.Lock()
			defer views.mu.Unlock()
			for _, fam := range views.families {
				return fam
			}
			return nil
		}

		v, release := f.View(q)
		realtimetest.Eventually(t, "live", func() bool { return v.Window(realtime.WindowRequest{Limit: 1}).Total == 1 })
		first := family()
		release()
		time.Sleep(50 * time.Millisecond)
		again, releaseAgain := f.View(q)
		testza.AssertTrue(t, family() == first, "re-acquired within the grace period: same family")
		testza.AssertEqual(t, 1, again.Window(realtime.WindowRequest{Limit: 1}).Total, "no rebuild needed")
		releaseAgain()
		realtimetest.Eventually(t, "family closed after the grace", func() bool { return family() == nil })
	})
}

// A burst past the bulk threshold during the first load is rebuilt in one
// go, and still lands in arrival order below the rows already shown.
func TestBurstDuringTheLoadKeepsArrivalOrder(t *testing.T) {
	old := bulkFloor
	bulkFloor = 1
	t.Cleanup(func() { bulkFloor = old })
	f := fixture(t)
	cluster, _ := f.Acquire(realtimetest.Key(""))
	q := realtime.Query{Scope: pods(), Sort: realtime.Sort{ColumnID: "spec.n", Descending: true}}
	v, _ := f.View(q)
	f.Push(realtimetest.Key(""), func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.Obj("first", "a", "a", "1", 0))
	})
	want := []string{"first"}
	realtimetest.Eventually(t, "first row", func() bool { return v.Get("first") != nil })
	f.Push(realtimetest.Key(""), func(s realtime.Sink) {
		for i := range 40 {
			u := fmt.Sprintf("u%02d", 39-i)
			s.Upsert(realtimetest.Obj(u, "b", u, "1", int64(i)))
			want = append(want, u)
		}
	})
	window := func() []string {
		var out []string
		for _, r := range v.Window(realtime.WindowRequest{Limit: 100}).Records {
			out = append(out, r.UID)
		}
		return out
	}
	realtimetest.Eventually(t, "arrival order", func() bool { return slices.Equal(window(), want) })
	testza.AssertTrue(t, v.Window(realtime.WindowRequest{Limit: 1}).Provisional)
	f.Push(realtimetest.Key(""), func(s realtime.Sink) {
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "sorted", func() bool {
		return slices.Equal(window(), realtimetest.Expect(cluster, want, q, nil)) && !v.Window(realtime.WindowRequest{Limit: 1}).Provisional
	})
}
