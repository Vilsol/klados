package realtimetest

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// NewPlanViewsFixture is a Views implementation under test over Stores built
// like NewPlanStoresFixture builds them.
func NewPlanViewsFixture(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views, newStores func(*testing.T, StoresDeps) realtime.Stores) *ViewsFixture {
	sf := NewPlanStoresFixture(t, newStores, PlanStoresOptions{})
	return &ViewsFixture{StoresFixture: sf, Views: newViews(t, ViewsDeps{Stores: sf.Stores, Projector: sf.Proj})}
}

// RunLoadPlanViewsConformance checks the load-plan rules of a realtime.Views
// implementation over the reference Stores (realtime.View, "Load plans" and
// "Demand"; realtime.Settles).
func RunLoadPlanViewsConformance(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views) {
	RunLoadPlanViewsConformanceWithStores(t, newViews, newRefStores)
}

// RunLoadPlanViewsConformanceWithStores runs the load-plan Views suite over
// the Stores newStores builds.
func RunLoadPlanViewsConformanceWithStores(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	key := Key("")
	byName := realtime.Sort{ColumnID: "metadata.name"}
	byN := realtime.Sort{ColumnID: "spec.n", Descending: true}
	const n = 10
	// Names fall while spec.n rises: arrival order is neither sort.
	name := func(i int) string { return fmt.Sprintf("p%02d", n-i) }
	uid := func(i int) string { return fmt.Sprintf("u%02d", i) }
	meta := func(i int) *unstructured.Unstructured { return MetaObj(uid(i), "a", name(i), "5") }
	full := func(i int) *unstructured.Unstructured { return Obj(uid(i), "a", name(i), "5", int64(i)) }
	setup := func(t *testing.T, plan realtime.LoadPlan, q realtime.Query) (*ViewsFixture, realtime.Store, realtime.View) {
		f := NewPlanViewsFixture(t, newViews, newStores)
		f.Plans.Set(key.Context, key.GVR, plan)
		st, _ := f.Acquire(key)
		v, _ := f.View(q)
		return f, st, v
	}
	firstSweep := func(f *ViewsFixture, st realtime.Store, v realtime.View) []string {
		f.T.Helper()
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.BeginReplace() })
		var arrival []string
		for i := range n {
			f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Upsert(meta(i)) })
			Eventually(f.T, "committed", func() bool { return st.Get(uid(i)) != nil })
			arrival = append(arrival, uid(i))
		}
		Eventually(f.T, "arrival order", func() bool { return slices.Equal(window(v), arrival) })
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.EndReplace("10")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		return arrival
	}
	upgrade := func(f *ViewsFixture, st realtime.Store, i int) {
		f.T.Helper()
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(full(i)) })
		Eventually(f.T, "upgraded "+uid(i), func() bool { r := st.Get(uid(i)); return r != nil && !r.MetadataOnly })
	}
	endFull := func(f *ViewsFixture) {
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.EndReplace("11")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
	}
	detailsPending := func(v realtime.View, pending int64) func() bool {
		return func() bool { return v.Status().Details.Pending == pending }
	}
	q := func(s realtime.Sort) realtime.Query { return realtime.Query{Scope: podQuery().Scope, Sort: s} }

	t.Run("plan views: a sort metadata provides settles when the metadata sweep ends; details move nothing", func(t *testing.T) {
		f, st, v := setup(t, MetadataFirstPlan(realtime.FullSweepAlways), q(byName))
		w := watchLoad(t, v, byName)
		firstSweep(f, st, v)
		Eventually(t, "sorted while details load", func() bool {
			return !provisional(v) && v.Status().State == realtime.StateLive && v.Status().Details.Pending == n
		})
		sorted := window(v)
		if want := Expect(st, sorted, q(byName), nil); !slices.Equal(sorted, want) {
			t.Fatalf("window %v, want %v", sorted, want)
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		for i := range n {
			upgrade(f, st, i)
			Eventually(t, "cells filled in place", func() bool {
				r := v.Get(uid(i))
				return r != nil && !r.MetadataOnly && slices.Equal(window(v), sorted) && !provisional(v)
			})
		}
		endFull(f)
		Eventually(t, "details done", detailsPending(v, 0))
		if !slices.Equal(window(v), sorted) {
			t.Fatalf("rows moved after the sort applied: %v, was %v", window(v), sorted)
		}
		w.check(t, "metadata sort")
	})

	t.Run("plan views: a sort on a detail column waits for the details, then applies once", func(t *testing.T) {
		f, st, v := setup(t, MetadataFirstPlan(realtime.FullSweepAlways), q(byN))
		w := watchLoad(t, v, byN)
		arrival := firstSweep(f, st, v)
		Eventually(t, "rows complete", func() bool { return v.Status().State == realtime.StateLive && v.Status().Details.Pending == n })
		if !provisional(v) || !slices.Equal(window(v), arrival) {
			t.Fatalf("the sort applied before the sweep that fills its column: %v (provisional %t)", window(v), provisional(v))
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		// The last upgrade leaves no sort cell pending: the View may settle
		// from then on, before the step's EndReplace.
		for i := range n - 1 {
			upgrade(f, st, i)
			Eventually(t, "upgrade keeps its place", func() bool {
				r := v.Get(uid(i))
				return r != nil && !r.MetadataOnly && slices.Equal(window(v), arrival)
			})
			if !provisional(v) {
				t.Fatalf("sorted with %d rows still pending for details", n-i-1)
			}
			if s := v.Status().State; s != realtime.StateLive {
				t.Fatalf("a sort waiting for details made the View %v", s)
			}
		}
		upgrade(f, st, n-1)
		endFull(f)
		Eventually(t, "sorted once details are done", func() bool {
			return !provisional(v) && slices.Equal(window(v), Expect(st, arrival, q(byN), nil))
		})
		w.check(t, "detail sort")
	})

	t.Run("plan views: a sort change during the details binds in arrival order and settles with them", func(t *testing.T) {
		f, st, first := setup(t, MetadataFirstPlan(realtime.FullSweepAlways), q(byName))
		firstSweep(f, st, first)
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		for i := range n / 2 {
			upgrade(f, st, i)
		}
		v, _ := f.View(q(byN))
		var recs []*realtime.Record
		for i := range n {
			recs = append(recs, st.Get(uid(i)))
		}
		slices.SortFunc(recs, func(a, b *realtime.Record) int { return cmp.Compare(a.Version, b.Version) })
		Eventually(t, "bound in commit order", func() bool { return slices.Equal(window(v), uidsOf(recs)) && provisional(v) })
		w := watchLoad(t, v, byN)
		for i := n / 2; i < n-1; i++ {
			upgrade(f, st, i)
		}
		Eventually(t, "upgrades keep their place", func() bool { return slices.Equal(window(v), uidsOf(recs)) })
		if !provisional(v) {
			t.Fatal("settled while details load")
		}
		upgrade(f, st, n-1)
		endFull(f)
		Eventually(t, "settled", func() bool {
			return !provisional(v) && sortedBy(v.Window(realtime.WindowRequest{Limit: 100}).Records, byN)
		})
		w.check(t, "sort changed during the details")
	})

	t.Run("plan views: a CEL filter on a detail column waits for details and demands them", func(t *testing.T) {
		f := NewPlanViewsFixture(t, newViews, newStores)
		f.Plans.Set(key.Context, key.GVR, MetadataFirstPlan(realtime.FullSweepOnDemand))
		f.Acquire(key)
		f.Proj.DefineCEL("spec.n > 5", func(o *unstructured.Unstructured) realtime.Cell {
			v, _, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "n")
			i, _ := v.(int64)
			return realtime.BoolCell(i > 5)
		})
		fq := q(realtime.Sort{})
		fq.Filter.CEL = "spec.n > 5"
		v, _ := f.View(fq)
		firstSweep2 := func() {
			f.Snapshot(key, FirstStep, "10", func() []*unstructured.Unstructured {
				var out []*unstructured.Unstructured
				for i := range n {
					out = append(out, meta(i))
				}
				return out
			}()...)
		}
		firstSweep2()
		Eventually(t, "filter waits for details", func() bool {
			s := v.Status()
			return s.State == realtime.StateSyncing && s.Message != "" && s.Details.Pending == n && len(window(v)) == 0
		})
		Eventually(t, "the filter demanded the details", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		var objs []*unstructured.Unstructured
		for i := range n {
			objs = append(objs, full(i))
		}
		f.Snapshot(key, FullStep, "11", objs...)
		Eventually(t, "filtered once details are there", func() bool {
			return v.Status().State == realtime.StateLive && len(window(v)) == 4
		})
	})

	t.Run("plan views: on demand, a detail sort demands; a metadata sort waits for Upgrade", func(t *testing.T) {
		f, _, _ := setup(t, MetadataFirstPlan(realtime.FullSweepOnDemand), q(byN))
		var objs []*unstructured.Unstructured
		for i := range n {
			objs = append(objs, meta(i))
		}
		f.Snapshot(key, FirstStep, "10", objs...)
		Eventually(t, "a detail sort demanded the details", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })

		g, _, v := setup(t, MetadataFirstPlan(realtime.FullSweepOnDemand), q(byName))
		g.Snapshot(key, FirstStep, "10", objs...)
		Eventually(t, "settled, details on demand", func() bool {
			s := v.Status()
			return !provisional(v) && s.State == realtime.StateLive && s.Details.OnDemand && s.Details.Pending == n
		})
		Never(t, "a metadata sort demanded details", 50*time.Millisecond, func() bool { return g.Sources.StartedStep(key, FullStep) > 0 })
		v.Upgrade()
		Eventually(t, "Upgrade starts them", func() bool { return g.Sources.StartedStep(key, FullStep) == 1 })
	})

	t.Run("plan views: on demand, a detail sort waits in arrival order for the details it demands", func(t *testing.T) {
		f, st, v := setup(t, MetadataFirstPlan(realtime.FullSweepOnDemand), q(byN))
		w := watchLoad(t, v, byN)
		arrival := firstSweep(f, st, v)
		Eventually(t, "demanded", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		for i := range n - 1 {
			upgrade(f, st, i)
			Eventually(t, "upgrade keeps its place", func() bool {
				r := v.Get(uid(i))
				return r != nil && !r.MetadataOnly && slices.Equal(window(v), arrival)
			})
			if !provisional(v) {
				t.Fatalf("sorted under on demand with %d rows pending for details", n-i-1)
			}
		}
		upgrade(f, st, n-1)
		endFull(f)
		Eventually(t, "sorted once", func() bool {
			return !provisional(v) && slices.Equal(window(v), Expect(st, arrival, q(byN), nil))
		})
		w.check(t, "on demand detail sort")

		// A View made after the metadata sweep, before anything demanded the
		// details: the Store says OnDemand when the View binds, and the View
		// still waits.
		g := NewPlanViewsFixture(t, newViews, newStores)
		g.Plans.Set(key.Context, key.GVR, MetadataFirstPlan(realtime.FullSweepOnDemand))
		gst, _ := g.Acquire(key)
		var objs []*unstructured.Unstructured
		for i := range n {
			objs = append(objs, meta(i))
		}
		g.Snapshot(key, FirstStep, "10", objs...)
		Eventually(t, "on demand", func() bool { return gst.Status().Details.OnDemand && gst.Status().State == realtime.StateLive })
		late, _ := g.View(q(byN))
		Eventually(t, "bound", func() bool { return len(window(late)) == n })
		if !provisional(late) {
			t.Fatal("a detail sort applied while every sort cell waits for on-demand details")
		}
		Eventually(t, "demanded", func() bool { return g.Sources.StartedStep(key, FullStep) == 1 })
	})

	t.Run("plan views: only matching Records hold the sort back", func(t *testing.T) {
		fq := q(byN)
		fq.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: name(n - 1), Negated: true}}
		f, st, v := setup(t, MetadataFirstPlan(realtime.FullSweepAlways), fq)
		firstSweep2 := func() {
			var objs []*unstructured.Unstructured
			for i := range n {
				objs = append(objs, meta(i))
			}
			f.Snapshot(key, FirstStep, "10", objs...)
		}
		firstSweep2()
		Eventually(t, "rows", func() bool { return len(window(v)) == n-1 && v.Status().Details.Pending == n })
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		for i := range n - 1 {
			upgrade(f, st, i)
		}
		// The one Record the filter excludes still waits for details; the
		// View's own rows are all full.
		Eventually(t, "settled without the excluded Record", func() bool { return !provisional(v) && v.Status().Details.Pending == 1 })
	})

	t.Run("plan views: after demand, Stores a later Coverage binds are upgraded too", func(t *testing.T) {
		f := NewPlanViewsFixture(t, newViews, newStores)
		f.Plans.Set(key.Context, key.GVR, MetadataFirstPlan(realtime.FullSweepOnDemand))
		f.Info.SetAccess("c", key.GVR, realtime.ListAccess{Namespaces: []string{"a"}})
		v, _ := f.View(q(byName))
		Eventually(t, "cluster-wide first sweep", func() bool { return f.Sources.StartedStep(key, FirstStep) == 1 })
		v.Upgrade()
		// The cluster-wide list is refused: the Coverage moves to namespace a.
		Eventually(t, "rebound to namespace a", func() bool {
			if src, err := f.Sources.LatestStep(key, FirstStep); err == nil {
				_ = src.Do(func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
			}
			return f.Sources.StartedStep(Key("a"), FirstStep) == 1
		})
		f.Snapshot(Key("a"), FirstStep, "10", MetaObj("a1", "a", "a1", "5"))
		Eventually(t, "the newly bound Store upgraded", func() bool { return f.Sources.StartedStep(Key("a"), FullStep) == 1 })
	})

	t.Run("plan views: a failing full sweep reaches the View's details", func(t *testing.T) {
		f, st, v := setup(t, MetadataFirstPlan(realtime.FullSweepAlways), q(byName))
		firstSweep(f, st, v)
		Eventually(t, "full step", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateError, Message: "boom"}) })
		Eventually(t, "details trouble", func() bool {
			s := v.Status()
			return s.State == realtime.StateLive && s.Details.State == realtime.StateError && s.Details.Message == "boom"
		})
	})

	t.Run("plan views: total and facets are exact from metadata", func(t *testing.T) {
		f := NewPlanViewsFixture(t, newViews, newStores)
		f.Plans.Set(key.Context, key.GVR, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Acquire(key)
		v, _ := f.View(realtime.Query{Scope: podQuery().Scope})
		var objs []*unstructured.Unstructured
		for i := range 7 {
			o := MetaObj(uid(i), []string{"a", "b"}[i%2], name(i), "5")
			o.SetLabels(map[string]string{"app": []string{"web", "db", "web"}[i%3]})
			objs = append(objs, o)
		}
		f.Snapshot(key, FirstStep, "10", objs...)
		Eventually(t, "rows", func() bool {
			return v.Window(realtime.WindowRequest{Limit: 1}).Total == 7 && v.Status().Details.Pending == 7
		})
		res := v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetNamespace, Limit: 10}, {Kind: realtime.FacetLabelValue, Key: "app", Limit: 10}})
		if !slices.Equal(res[0].Values, []realtime.FacetValue{{Value: "a", Count: 4}, {Value: "b", Count: 3}}) ||
			!slices.Equal(res[1].Values, []realtime.FacetValue{{Value: "web", Count: 5}, {Value: "db", Count: 2}}) {
			t.Fatalf("facets %+v", res)
		}
	})

	t.Run("plan views: details progress sums the Stores", func(t *testing.T) {
		f := NewPlanViewsFixture(t, newViews, newStores)
		f.Plans.Set(key.Context, key.GVR, MetadataFirstPlan(realtime.FullSweepAlways))
		v, _ := f.View(realtime.Query{Scope: podQuery("a", "b").Scope})
		f.Acquire(Key("a"))
		f.Acquire(Key("b"))
		f.Snapshot(Key("a"), FirstStep, "10", MetaObj("a1", "a", "a1", "5"), MetaObj("a2", "a", "a2", "5"), MetaObj("a3", "a", "a3", "5"))
		f.Snapshot(Key("b"), FirstStep, "10", MetaObj("b1", "b", "b1", "5"), MetaObj("b2", "b", "b2", "5"))
		Eventually(t, "summed", func() bool { return v.Status().Details == realtime.Details{Pending: 5} })
		f.PushStep(Key("a"), FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("a1", "a", "a1", "5", 1))
			s.Upsert(Obj("a2", "a", "a2", "5", 2))
		})
		Eventually(t, "progress", func() bool { return v.Status().Details == realtime.Details{Pending: 3, Loaded: 2} })
		if d := realtime.DetailsProgress([]realtime.Status{
			{Details: realtime.Details{Pending: 2, Loaded: 1}},
			{Details: realtime.Details{OnDemand: true}},
			{Details: realtime.Details{Pending: 1, OnDemand: true}},
			{Details: realtime.Details{State: realtime.StateError, Message: "e"}},
			{Details: realtime.Details{State: realtime.StateDisconnected, Message: "d"}},
		}); d != (realtime.Details{Pending: 3, Loaded: 1, OnDemand: true, State: realtime.StateDisconnected, Message: "d"}) {
			t.Fatalf("DetailsProgress %+v", d)
		}
		if realtime.DetailsProgress([]realtime.Status{{Details: realtime.Details{OnDemand: true}}}).OnDemand {
			t.Fatal("a Store with nothing pending made details on demand")
		}
	})

	t.Run("plan views: a refused step still lets the View settle", func(t *testing.T) {
		plan := realtime.LoadPlan{
			First: &realtime.LoadStep{Fidelity: realtime.FidelityMetadata},
			Steps: []realtime.LoadStep{{FieldSelector: "type!=x", Fidelity: realtime.FidelityFull}, {FieldSelector: "type=x", Fidelity: realtime.FidelityFull}},
		}
		f, st, v := setup(t, plan, q(byN))
		arrival := firstSweep(f, st, v)
		Eventually(t, "steps started", func() bool {
			return f.Sources.StartedStep(key, StepRef{FieldSelector: "type!=x", Fidelity: realtime.FidelityFull}) == 1
		})
		f.PushStep(key, StepRef{FieldSelector: "type!=x", Fidelity: realtime.FidelityFull}, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateInvalidQuery, Message: "field label not supported: type"})
		})
		Eventually(t, "fallback", func() bool { return f.Sources.Started(key) == 1 })
		var objs []*unstructured.Unstructured
		for i := range n {
			objs = append(objs, full(i))
		}
		f.Snapshot(key, FullStep, "11", objs...)
		Eventually(t, "settled", func() bool {
			return !provisional(v) && slices.Equal(window(v), Expect(st, arrival, q(byN), nil)) && v.Status().State == realtime.StateLive
		})
	})

	t.Run("plan views: Settles", func(t *testing.T) {
		cov := realtime.CoverageState{Stores: []realtime.Store{nil}}
		live := realtime.Status{State: realtime.StateLive}
		loading := realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 3, Loaded: 1}}
		onDemand := realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 3, OnDemand: true}}
		for _, tc := range []struct {
			stores  []realtime.Status
			pending int
			want    bool
		}{
			{[]realtime.Status{live}, 0, true},
			{[]realtime.Status{loading}, 0, true},
			{[]realtime.Status{loading}, 2, false},
			{[]realtime.Status{onDemand}, 2, false},
			{[]realtime.Status{onDemand}, 0, true},
			{[]realtime.Status{live, loading}, 1, false},
			{[]realtime.Status{{State: realtime.StateSyncing}}, 0, false},
		} {
			if got := realtime.Settles(cov, tc.stores, tc.pending); got != tc.want {
				t.Fatalf("Settles(%+v, %d) = %t", tc.stores, tc.pending, got)
			}
		}
	})
}
