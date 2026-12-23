package realtimetest

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// ViewsFixture is a Views implementation under test over the reference
// Stores, or over the Stores of NewViewsFixtureWith.
type ViewsFixture struct {
	*StoresFixture
	Views realtime.Views
}

func NewViewsFixture(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views) *ViewsFixture {
	return NewViewsFixtureWith(t, newViews, newRefStores)
}

// NewViewsFixtureWith builds the Views under test over the Stores newStores
// builds, so a real pair can be checked together.
func NewViewsFixtureWith(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views, newStores func(*testing.T, StoresDeps) realtime.Stores) *ViewsFixture {
	sf := NewStoresFixture(t, newStores)
	return &ViewsFixture{StoresFixture: sf, Views: newViews(t, ViewsDeps{Stores: sf.Stores, Projector: sf.Proj})}
}

func newRefStores(t *testing.T, deps StoresDeps) realtime.Stores {
	s := NewRefStores(deps)
	t.Cleanup(s.Close)
	return s
}

// View acquires q and releases it at cleanup.
func (f *ViewsFixture) View(q realtime.Query) (realtime.View, func()) {
	f.T.Helper()
	v, release, err := f.Views.Acquire(context.Background(), q)
	must(f.T, err)
	f.T.Cleanup(release)
	return v, release
}

func uidsOf(recs []*realtime.Record) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.UID
	}
	return out
}

// Expect computes the order a View over st must show for q, from the Store's
// current Records.
func Expect(st realtime.Store, all []string, q realtime.Query, match func(*realtime.Record) bool) []string {
	var recs []*realtime.Record
	for _, u := range all {
		r := st.Get(u)
		if r == nil {
			continue
		}
		if len(q.Namespaces) > 0 && !slices.Contains(q.Namespaces, r.Namespace) {
			continue
		}
		ok := true
		for _, term := range q.Filter.Terms {
			ok = ok && term.Matches(r)
		}
		if ok && (match == nil || match(r)) {
			recs = append(recs, r)
		}
	}
	slices.SortFunc(recs, func(a, b *realtime.Record) int { return realtime.CompareRecords(a, b, q.Sort) })
	return uidsOf(recs)
}

func podQuery(ns ...string) realtime.Query {
	return realtime.Query{Scope: realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: ns}}
}

// anchoredMatches checks an anchored Window against WindowOf over want, with
// the anchors a Session would pass: a row of the previous order and its
// neighbours.
func anchoredMatches(v realtime.View, st realtime.Store, want, prev []string) bool {
	if len(prev) < 4 {
		return true
	}
	var anchors []realtime.Anchor
	for j, u := range prev[2:] {
		anchors = append(anchors, realtime.Anchor{UID: u, Pos: 1 + j})
	}
	req := realtime.WindowRequest{Offset: 0, Limit: 3, Anchors: anchors}
	order := make([]*realtime.Record, len(want))
	index := make(map[string]int, len(want))
	for i, u := range want {
		// A Store that commits asynchronously may have moved on since want
		// was computed; the caller retries.
		if order[i], index[u] = st.Get(u), i; order[i] == nil {
			return false
		}
	}
	exp := WindowOf(order, index, 0, req)
	got := v.Window(req)
	return got.Offset == exp.Offset && got.AnchorUID == exp.AnchorUID && slices.Equal(uidsOf(got.Records), uidsOf(exp.Records))
}

// getMatches checks Get for every UID: the Store's Record when it matches,
// nil otherwise.
func getMatches(v realtime.View, st realtime.Store, all, want []string) bool {
	for _, u := range all {
		got := v.Get(u)
		if slices.Contains(want, u) {
			if got != st.Get(u) {
				return false
			}
		} else if got != nil {
			return false
		}
	}
	return true
}

func window(v realtime.View) []string {
	return uidsOf(v.Window(realtime.WindowRequest{Limit: 1000}).Records)
}

// RunViewsConformance checks a realtime.Views implementation against the
// contract: order, filter, sort and window equal to the rules in
// realtime.CompareRecords, FilterTerm.Matches and WindowRequest under random
// churn; failures as status; version and callback rules; sharing; derived
// cells. newViews builds one from deps (the reference Stores and the fake
// Projector); it is called once per subtest.
func RunViewsConformance(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views) {
	RunViewsConformanceWithStores(t, newViews, newRefStores)
}

// RunViewsConformanceWithStores runs the Views suite over the Stores
// newStores builds instead of the reference Stores.
func RunViewsConformanceWithStores(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	runProvisionalOrderConformance(t, newViews, newStores)

	t.Run("order and window match the rules under random churn", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		f.Live(Key(""))
		queries := []realtime.Query{
			podQuery(),
			podQuery("a", "c"),
			{Scope: podQuery().Scope, Sort: realtime.Sort{ColumnID: "spec.n"}},
			{Scope: podQuery("b").Scope, Sort: realtime.Sort{ColumnID: "spec.n", Descending: true}},
			{Scope: podQuery().Scope, Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "web-1"}}}},
			{Scope: podQuery().Scope, Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "db", Negated: true}}}},
		}
		views := make([]realtime.View, len(queries))
		for i, q := range queries {
			views[i], _ = f.View(q)
		}
		rng := rand.New(rand.NewPCG(1, 2))
		var all []string
		for i := range 40 {
			all = append(all, fmt.Sprintf("u%02d", i))
		}
		names := []string{"web-1", "web-10", "web-2", "db", "Web-3"}
		prev := make([][]string, len(queries))
		for step := range 25 {
			f.Push(Key(""), func(s realtime.Sink) {
				for range 8 {
					u := all[rng.IntN(len(all))]
					if rng.IntN(5) == 0 {
						s.Delete(u, "")
						continue
					}
					o := Obj(u, []string{"a", "b", "c"}[rng.IntN(3)], names[rng.IntN(len(names))]+u[1:], fmt.Sprint(step*100+rng.IntN(100)), int64(rng.IntN(4)))
					if rng.IntN(4) == 0 {
						unstructured.RemoveNestedField(o.Object, "spec", "n")
					}
					s.Upsert(o)
				}
			})
			for i, q := range queries {
				Eventually(t, fmt.Sprintf("step %d query %d", step, i), func() bool {
					want := Expect(cluster, all, q, nil)
					return slices.Equal(window(views[i]), want) && anchoredMatches(views[i], cluster, want, prev[i]) && getMatches(views[i], cluster, all, want)
				})
				prev[i] = Expect(cluster, all, q, nil)
			}
		}
		// The steps above may each have matched a state the Store passed
		// through while the last push was still committing. A status set
		// after it is reported only once everything before it is committed
		// (realtime.Sink.SetStatus), so from here on the Store holds still
		// and every View must reach it exactly.
		f.Push(Key(""), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "settled"}) })
		Eventually(t, "the Store committed every push", func() bool { return cluster.Status().Message == "settled" })
		for i, v := range views {
			Eventually(t, fmt.Sprintf("query %d settled", i), func() bool {
				want := Expect(cluster, all, queries[i], nil)
				return slices.Equal(window(v), want) && getMatches(v, cluster, all, want)
			})
			want := Expect(cluster, all, queries[i], nil)
			if total := v.Window(realtime.WindowRequest{Limit: 1}).Total; total != len(want) {
				t.Fatalf("query %d: total %d, want %d", i, total, len(want))
			}
			keys, total, _ := v.Keys(1, 3)
			if total != len(want) || len(keys) != min(3, max(0, len(want)-1)) || (len(keys) > 0 && keys[0].UID != want[1]) {
				t.Fatalf("query %d: Keys(1,3) = %v of %d", i, keys, total)
			}
			if len(want) > 0 && (v.Get(want[0]) == nil || v.Get("absent") != nil) {
				t.Fatalf("query %d: Get", i)
			}
		}
	})

	t.Run("a blocked View subscriber never blocks its Store", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		f.Live(Key(""))
		v, _ := f.View(podQuery())
		Eventually(t, "settled", func() bool { return v.Status().State == realtime.StateLive })
		gate := make(chan struct{})
		defer close(gate)
		var armed atomic.Bool
		armed.Store(true)
		cancel := v.Subscribe(func() {
			if armed.Load() {
				<-gate
			}
		})
		defer func() {
			armed.Store(false)
			cancel()
		}()
		rec := NewRecorder(t)
		_, cancelRec := cluster.Subscribe(rec)
		defer cancelRec()
		pushed := make(chan struct{})
		go func() {
			f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("x", "a", "x", "1", 0)) })
			f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("y", "a", "y", "1", 0)) })
			close(pushed)
		}()
		select {
		case <-pushed:
		case <-time.After(3 * time.Second):
			t.Fatal("the Store waited for a View subscriber")
		}
		// Both changes, in however many batches the Store committed them.
		Eventually(t, "another listener got both changes", func() bool {
			m := rec.Apply(nil)
			return m["x"] != nil && m["y"] != nil
		})
	})

	t.Run("a View does its work on its own goroutine", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		f.Live(Key(""))
		v, _ := f.View(realtime.Query{Scope: podQuery().Scope, Sort: realtime.Sort{ColumnID: "spec.n"}})
		Eventually(t, "settled", func() bool { return v.Status().State == realtime.StateLive })
		var committer atomic.Int64
		var called, onCommitter atomic.Bool
		cancel := v.Subscribe(func() {
			called.Store(true)
			if goroutineID() == committer.Load() {
				onCommitter.Store(true)
			}
		})
		defer cancel()
		f.Push(Key(""), func(s realtime.Sink) {
			committer.Store(goroutineID())
			s.Upsert(Obj("x", "a", "x", "1", 0))
		})
		Eventually(t, "callback", called.Load)
		if onCommitter.Load() {
			t.Fatal("the View applied the batch and notified on the Store's committer goroutine")
		}
	})

	t.Run("anchors position the window", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		var objs [][4]string
		for i := range 20 {
			objs = append(objs, [4]string{fmt.Sprintf("u%02d", i), "a", fmt.Sprintf("p%02d", i), "1"})
		}
		f.Live(Key(""), objs...)
		v, _ := f.View(podQuery())
		Eventually(t, "rows", func() bool { return v.Window(realtime.WindowRequest{}).Total == 20 })
		res := v.Window(realtime.WindowRequest{Offset: 0, Limit: 5, Anchors: []realtime.Anchor{{UID: "gone", Pos: 0}, {UID: "u12", Pos: 2}}})
		if res.Offset != 10 || res.AnchorUID != "u12" || len(res.Records) != 5 || res.Records[2].UID != "u12" {
			t.Fatalf("anchored window: offset %d anchor %q rows %v", res.Offset, res.AnchorUID, uidsOf(res.Records))
		}
		res = v.Window(realtime.WindowRequest{Offset: 18, Limit: 5})
		if res.Offset != 18 || len(res.Records) != 2 || res.AnchorUID != "" {
			t.Fatalf("window past the end: offset %d rows %d", res.Offset, len(res.Records))
		}
		res = v.Window(realtime.WindowRequest{Offset: 0, Limit: 5, Anchors: []realtime.Anchor{{UID: "u01", Pos: 4}}})
		if res.Offset != 0 {
			t.Fatalf("anchor offset not clamped at 0: %d", res.Offset)
		}
	})

	t.Run("failures are statuses; only malformed queries are errors", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		if _, _, err := f.Views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: "c", GVR: "pods"}}); codeOf(err) != realtime.CodeInvalidArgument {
			t.Fatalf("malformed GVR: %v", err)
		}
		bad := podQuery()
		bad.Filter.CEL = "does not compile"
		v, _ := f.View(bad)
		Eventually(t, "invalid query status", func() bool { return v.Status().State == realtime.StateInvalidQuery && v.Status().Message != "" })
		if v.Window(realtime.WindowRequest{Limit: 10}).Total != 0 {
			t.Fatal("an invalid query shows rows")
		}
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true})
		denied, _ := f.View(podQuery("x"))
		Eventually(t, "forbidden status", func() bool { return denied.Status().State == realtime.StateForbidden })
		unknown, _ := f.View(realtime.Query{Scope: realtime.Scope{Context: "c", GVR: "unknown.v1.things"}})
		Eventually(t, "unsupported status", func() bool { return unknown.Status().State == realtime.StateUnsupported })
	})

	t.Run("status is the worst of the Stores, PARTIAL from the Coverage", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		f.Live(Key(""))
		v, _ := f.View(podQuery())
		Eventually(t, "live", func() bool { return v.Status().State == realtime.StateLive })
		f.Push(Key(""), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateRelisting}) })
		Eventually(t, "relisting", func() bool { return v.Status().State == realtime.StateRelisting })

		g := NewViewsFixtureWith(t, newViews, newStores)
		g.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true, Namespaces: []string{"a", "b"}})
		p, _ := g.View(podQuery())
		g.Live(Key("a"))
		g.Live(Key("b"))
		Eventually(t, "partial", func() bool { return p.Status().State == realtime.StatePartial && p.Status().Message != "" })
	})

	t.Run("version and callbacks only on result changes", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"a1", "a", "a1", "1"}, [4]string{"b1", "b", "b1", "1"})
		v, _ := f.View(podQuery("a"))
		Eventually(t, "a1", func() bool { return slices.Equal(window(v), []string{"a1"}) })
		before := v.Version()
		calls := make(chan struct{}, 100)
		cancel := v.Subscribe(func() {
			_ = v.Version()
			_ = v.Status()
			calls <- struct{}{}
		})
		defer cancel()
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("b1", "b", "b1", "2", 5)) })
		Never(t, "version bump for another namespace", 50*time.Millisecond, func() bool { return v.Version() != before || len(calls) > 0 })
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("a1", "a", "a1", "2", 5)) })
		Eventually(t, "version bump for a matching change", func() bool { return v.Version() > before && len(calls) > 0 })
		cancel()
		drained := len(calls)
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("a1", "a", "a1", "3", 6)) })
		Never(t, "callback after cancel", 50*time.Millisecond, func() bool { return len(calls) > drained })
	})

	t.Run("a callback may cancel itself", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		f.Live(Key(""))
		v, _ := f.View(podQuery())
		Eventually(t, "settled", func() bool { return v.Status().State == realtime.StateLive })
		var mu sync.Mutex
		count := 0
		var cancel func()
		done := make(chan struct{})
		mu.Lock()
		cancel = v.Subscribe(func() {
			mu.Lock()
			defer mu.Unlock()
			count++
			if count == 1 {
				cancel()
				close(done)
			}
		})
		mu.Unlock()
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("x", "a", "x", "1", 0)) })
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("no callback, or cancel from inside it deadlocked")
		}
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("y", "a", "y", "1", 0)) })
		Never(t, "a second call after self-cancel", 50*time.Millisecond, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return count > 1
		})
	})

	t.Run("CEL filters are derived cells", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		var objs [][4]string
		var all []string
		for i := range 10 {
			u := fmt.Sprintf("u%d", i)
			all = append(all, u)
			objs = append(objs, [4]string{u, "a", u, "1"})
		}
		f.Live(Key(""), objs...)
		f.Proj.DefineCEL("spec.n > 5", func(o *unstructured.Unstructured) realtime.Cell {
			n, _, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "n")
			i, _ := n.(int64)
			return realtime.BoolCell(i > 5)
		})
		q := podQuery()
		q.Filter.CEL = "spec.n > 5"
		v, release := f.View(q)
		if f.Proj.Required("core.v1.pods", realtime.CELCellID(q.Filter.CEL)) != 1 {
			t.Fatal("the View did not require its CEL cell")
		}
		Eventually(t, "filtered", func() bool {
			return slices.Equal(window(v), Expect(cluster, all, q, func(r *realtime.Record) bool {
				c, _ := r.OwnCell(realtime.CELCellID(q.Filter.CEL))
				return c.Bool()
			})) && len(window(v)) == 4
		})
		release()
		Eventually(t, "requirement released", func() bool { return f.Proj.Required("core.v1.pods", realtime.CELCellID(q.Filter.CEL)) == 0 })
	})

	t.Run("views are shared by normalised query", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		q := podQuery("b", "a")
		q.Sort.ColumnID = "spec.n"
		a, _ := f.View(q)
		b, _ := f.View(podQuery("a", "b", "a"))
		c, _ := f.View(realtime.Query{Scope: podQuery("a", "b").Scope, Sort: realtime.Sort{ColumnID: "spec.n"}})
		if a != c || a == b {
			t.Fatal("equal normalised queries did not share a View, or different ones did")
		}
		if f.Proj.Required("core.v1.pods", realtime.SortCellID("spec.n")) != 1 {
			t.Fatal("a shared View required its sort cell more than once")
		}
	})

	t.Run("a Coverage change rebinds the View", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Namespaces: []string{"a"}})
		v, _ := f.View(podQuery())
		// The API keeps refusing: Stores may apply the access change after the
		// 403, forget it and retry the cluster-wide list (a permissions
		// refresh clears 403 marks), which a real API server refuses again.
		Eventually(t, "rows from the namespaced Store", func() bool {
			if src, err := f.Sources.Latest(Key("")); err == nil {
				_ = src.Do(func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
			}
			if src, err := f.Sources.Latest(Key("a")); err == nil {
				_ = src.Do(func(s realtime.Sink) {
					s.BeginReplace()
					s.Upsert(Obj("x", "a", "x", "1", 0))
					s.EndReplace("1")
					s.SetStatus(realtime.Status{State: realtime.StateLive})
				})
			}
			return slices.Equal(window(v), []string{"x"})
		})
	})

	t.Run("a cell is counted under the other filters, and added up over the rows", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		st, _ := f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"1", "a", "x1", "1"}, [4]string{"2", "a", "y1", "1"}, [4]string{"3", "b", "x2", "1"}, [4]string{"4", "b", "x3", "1"})
		q := podQuery()
		q.Filter.Terms = []realtime.FilterTerm{
			{Field: realtime.FilterName, Value: "x"}, {Field: realtime.FilterCell, Key: "metadata.name", Values: []string{"x1", "x3"}},
		}
		v, _ := f.View(q)
		check := func(names []string, sum int64, rows int) {
			t.Helper()
			Eventually(t, fmt.Sprint(names, sum), func() bool {
				var got []string
				for _, val := range v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "metadata.name", Limit: 10}})[0].Values {
					got = append(got, val.Value)
				}
				return slices.Equal(got, names) && reflect.DeepEqual(v.Sums([]realtime.SumRequest{{Key: "spec.n"}})[0], realtime.SumResult{Value: realtime.IntCell(sum), Rows: rows})
			})
		}
		n := func(uid string) int64 { c, _ := st.Get(uid).Cell("spec.n"); return c.Int() }
		check([]string{"x1", "x2", "x3"}, n("1")+n("4"), 2)
		f.Push(Key(""), func(s realtime.Sink) {
			s.Upsert(Obj("2", "a", "x9", "2", 40))
			s.Upsert(Obj("1", "a", "x1", "2", 2))
			s.Delete("4", "")
		})
		check([]string{"x1", "x2", "x9"}, 2, 1)
	})

	t.Run("facets count the scope, not the filter", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"1", "a", "x1", "1"}, [4]string{"2", "a", "y1", "1"}, [4]string{"3", "b", "x2", "1"})
		q := podQuery()
		q.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: "x"}}
		v, _ := f.View(q)
		Eventually(t, "rows", func() bool { return len(window(v)) == 2 })
		res := v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetNamespace, Limit: 1}})
		if len(res) != 1 || len(res[0].Values) != 1 || res[0].Values[0] != (realtime.FacetValue{Value: "a", Count: 2}) || !res[0].Truncated {
			t.Fatalf("facets %+v", res)
		}
	})
}

// pushOne upserts obj into key's Source and waits until st, the Store of
// key, has committed it, so the order of commits is the order of pushes
// whatever the Store's ingest does in parallel.
func (f *ViewsFixture) pushOne(st realtime.Store, key realtime.SourceKey, obj *unstructured.Unstructured) {
	f.T.Helper()
	// Read first: once upserted, the object belongs to the Store.
	uid, rv := string(obj.GetUID()), obj.GetResourceVersion()
	f.Push(key, func(s realtime.Sink) { s.Upsert(obj) })
	Eventually(f.T, "committed "+uid, func() bool { r := st.Get(uid); return r != nil && r.ResourceVersion == rv })
}

func sortedBy(recs []*realtime.Record, s realtime.Sort) bool {
	return slices.IsSortedFunc(recs, func(a, b *realtime.Record) int { return realtime.CompareRecords(a, b, s) })
}

// appendOnly reports whether next keeps the rows of prev that remain in
// their order and adds new rows only after all of them.
func appendOnly(prev, next []string) bool {
	at := make(map[string]int, len(prev))
	for i, u := range prev {
		at[u] = i
	}
	last, added := -1, false
	for _, u := range next {
		i, old := at[u]
		switch {
		case !old:
			added = true
		case added || i < last:
			return false
		default:
			last = i
		}
	}
	return true
}

// loadWatch reads one View as fast as it can while a test drives a load,
// and records every state that breaks the provisional-order rules: a
// provisional window that is not append-only after the previous one, a
// non-provisional window out of Sort order, a return to provisional order
// after Sort was applied, and a Live status whose window fails live (when
// set).
type loadWatch struct {
	v    realtime.View
	sort realtime.Sort
	stop chan struct{}
	done chan struct{}

	mu        sync.Mutex
	live      func([]string) bool
	errs      []string
	settled   bool
	sawProvis bool
	prev      []string
}

func watchLoad(t *testing.T, v realtime.View, sort realtime.Sort) *loadWatch {
	w := &loadWatch{v: v, sort: sort, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for {
			select {
			case <-w.stop:
				return
			default:
			}
			w.observe()
			time.Sleep(100 * time.Microsecond)
		}
	}()
	t.Cleanup(w.finish)
	return w
}

func (w *loadWatch) observe() {
	st := w.v.Status()
	res := w.v.Window(realtime.WindowRequest{Limit: 1000})
	ids := uidsOf(res.Records)
	w.mu.Lock()
	defer w.mu.Unlock()
	fail := func(format string, args ...any) {
		if len(w.errs) < 5 {
			w.errs = append(w.errs, fmt.Sprintf(format, args...))
		}
	}
	switch {
	case res.Provisional && w.settled:
		fail("provisional order %v after Sort was applied", ids)
	case res.Provisional:
		w.sawProvis = true
		if !appendOnly(w.prev, ids) {
			fail("provisional window %v after %v: rows moved or landed above shown rows", ids, w.prev)
		}
	case !sortedBy(res.Records, w.sort):
		fail("window %v is neither provisional nor in Sort order", ids)
	case len(ids) > 0:
		w.settled = w.settled || w.sawProvis
	}
	if st.State == realtime.StateLive && w.live != nil && !w.live(ids) {
		fail("status Live with window %v", ids)
	}
	w.prev = ids
}

// expectLive makes every later Live status require cond of the window read
// after it.
func (w *loadWatch) expectLive(cond func([]string) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.live = cond
}

func (w *loadWatch) finish() {
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
	<-w.done
}

// check stops the watch and fails t with what it recorded.
func (w *loadWatch) check(t *testing.T, what string) {
	t.Helper()
	w.finish()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.errs) > 0 {
		t.Fatalf("%s: %v", what, w.errs)
	}
}

func provisional(v realtime.View) bool { return v.Window(realtime.WindowRequest{Limit: 1}).Provisional }

// runProvisionalOrderConformance checks the provisional-order and
// status-after-rows rules of realtime.View.
func runProvisionalOrderConformance(t *testing.T, newViews func(*testing.T, ViewsDeps) realtime.Views, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	byN := realtime.Sort{ColumnID: "spec.n", Descending: true}

	t.Run("a first load shows rows in arrival order, then applies Sort once", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		q := realtime.Query{Scope: podQuery().Scope, Sort: byN}
		v, _ := f.View(q)
		w := watchLoad(t, v, byN)
		f.Push(Key(""), func(s realtime.Sink) { s.BeginReplace() })
		var arrival []string
		for i := range 10 {
			u := fmt.Sprintf("u%02d", i)
			// Namespace, then name, as an API server lists; spec.n rises, so
			// the requested sort reverses every pair.
			f.pushOne(cluster, Key(""), Obj(u, []string{"a", "b"}[i/5], fmt.Sprintf("p%02d", i), "1", int64(i)))
			arrival = append(arrival, u)
			Eventually(t, "arrived "+u, func() bool { return slices.Equal(window(v), arrival) })
		}
		if !provisional(v) || v.Status().State != realtime.StateSyncing {
			t.Fatalf("while loading: provisional %t, state %v", provisional(v), v.Status().State)
		}
		// A changed row keeps its place, a deleted one closes its gap.
		f.pushOne(cluster, Key(""), Obj("u03", "a", "p03", "2", 100))
		f.Push(Key(""), func(s realtime.Sink) { s.Delete("u05", "") })
		arrival = slices.DeleteFunc(arrival, func(u string) bool { return u == "u05" })
		Eventually(t, "change and delete in place", func() bool {
			r := v.Get("u03")
			return slices.Equal(window(v), arrival) && r != nil && r.ResourceVersion == "2"
		})

		// The last row and Live in one push: a View that says Live has it.
		w.expectLive(func(ids []string) bool { return slices.Contains(ids, "u10") })
		f.Push(Key(""), func(s realtime.Sink) {
			s.Upsert(Obj("u10", "b", "p10", "1", 10))
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "live", func() bool { return v.Status().State == realtime.StateLive })
		all := append(slices.Clone(arrival), "u10")
		if want := Expect(cluster, all, q, nil); !slices.Equal(window(v), want) || provisional(v) {
			t.Fatalf("after the load: %v (provisional %t), want %v", window(v), provisional(v), want)
		}

		// A relist later on keeps Sort order throughout.
		f.Push(Key(""), func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateRelisting})
			s.BeginReplace()
			for i := 10; i >= 0; i-- {
				s.Upsert(Obj(fmt.Sprintf("u%02d", i), []string{"a", "b"}[min(i/5, 1)], fmt.Sprintf("p%02d", i), "3", int64(20-i)))
			}
			s.EndReplace("2")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		all = append(all, "u05")
		Eventually(t, "relisted", func() bool { return slices.Equal(window(v), Expect(cluster, all, q, nil)) && len(all) == 11 })
		w.check(t, "the load")
		if !w.sawProvis {
			t.Fatal("the load was never provisional")
		}

		// A second View, sorted otherwise, over the warm Store: Sort at once.
		other, _ := f.View(realtime.Query{Scope: podQuery().Scope, Sort: realtime.Sort{ColumnID: "spec.n"}})
		ow := watchLoad(t, other, realtime.Sort{ColumnID: "spec.n"})
		Eventually(t, "warm view", func() bool { return len(window(other)) == 11 })
		ow.check(t, "a View over warm Stores")
		if ow.sawProvis {
			t.Fatal("a View over warm Stores was provisional")
		}
	})

	t.Run("several Stores interleave, each View settles with its own Stores", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		q := realtime.Query{Scope: podQuery("a", "b").Scope, Sort: byN}
		v, _ := f.View(q)
		onlyA, _ := f.View(realtime.Query{Scope: podQuery("a").Scope, Sort: byN})
		w := watchLoad(t, v, byN)
		wa := watchLoad(t, onlyA, byN)
		a, _ := f.Acquire(Key("a"))
		b, _ := f.Acquire(Key("b"))
		f.Push(Key("a"), func(s realtime.Sink) { s.BeginReplace() })
		f.Push(Key("b"), func(s realtime.Sink) { s.BeginReplace() })
		var arrival, arrivalA []string
		for i := range 8 {
			ns, st := "a", a
			if i%2 == 1 {
				ns, st = "b", b
			}
			u := fmt.Sprintf("%s%d", ns, i)
			f.pushOne(st, Key(ns), Obj(u, ns, fmt.Sprintf("p%d", i), "1", int64(i)))
			arrival = append(arrival, u)
			if ns == "a" {
				arrivalA = append(arrivalA, u)
			}
			Eventually(t, "arrived "+u, func() bool { return slices.Equal(window(v), arrival) && slices.Equal(window(onlyA), arrivalA) })
		}
		f.Push(Key("a"), func(s realtime.Sink) {
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "the namespace View settles with its Store", func() bool {
			want := Expect(a, arrivalA, realtime.Query{Scope: podQuery("a").Scope, Sort: byN}, nil)
			return onlyA.Status().State == realtime.StateLive && !provisional(onlyA) && slices.Equal(window(onlyA), want)
		})
		if !provisional(v) || !slices.Equal(window(v), arrival) {
			t.Fatalf("the View over both Stores settled while one still loads: %v", window(v))
		}
		w.expectLive(func(ids []string) bool { return len(ids) == 9 })
		f.Push(Key("b"), func(s realtime.Sink) {
			s.Upsert(Obj("b9", "b", "p9", "1", 9))
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "both loaded", func() bool { return v.Status().State == realtime.StateLive && len(window(v)) == 9 })
		if provisional(v) || !sortedBy(v.Window(realtime.WindowRequest{Limit: 100}).Records, byN) {
			t.Fatalf("after both Stores loaded: %v", window(v))
		}
		w.check(t, "two Stores")
		wa.check(t, "one namespace")
	})

	t.Run("arrivals already in Sort order are never provisional nor re-sorted", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		v, _ := f.View(podQuery())
		w := watchLoad(t, v, realtime.Sort{})
		f.Push(Key(""), func(s realtime.Sink) { s.BeginReplace() })
		var arrival []string
		for i := range 6 {
			u := fmt.Sprintf("u%d", i)
			f.pushOne(cluster, Key(""), Obj(u, []string{"a", "b"}[i/3], fmt.Sprintf("p%d", i), "1", int64(i)))
			arrival = append(arrival, u)
			Eventually(t, "arrived "+u, func() bool { return slices.Equal(window(v), arrival) })
		}
		// The window can show a step's rows a moment before its Version.
		before := v.Version()
		for prev := uint64(0); prev != before; {
			prev = before
			time.Sleep(5 * time.Millisecond)
			before = v.Version()
		}
		f.Push(Key(""), func(s realtime.Sink) {
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "live", func() bool { return v.Status().State == realtime.StateLive })
		w.check(t, "in-order load")
		if w.sawProvis || v.Version() != before || !slices.Equal(window(v), arrival) {
			t.Fatalf("provisional %t, version %d -> %d, window %v", w.sawProvis, before, v.Version(), window(v))
		}
	})

	t.Run("a sort or filter change during the load stays append-only until it completes", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		cluster, _ := f.Acquire(Key(""))
		first, _ := f.View(realtime.Query{Scope: podQuery().Scope, Sort: byN})
		f.Push(Key(""), func(s realtime.Sink) { s.BeginReplace() })
		push := func(i int) {
			// Names fall while spec.n rises: neither sort matches arrival.
			f.pushOne(cluster, Key(""), Obj(fmt.Sprintf("u%02d", i), "a", fmt.Sprintf("p%02d", 20-i), "1", int64(i)))
		}
		for i := range 4 {
			push(i)
		}
		Eventually(t, "first rows", func() bool { return len(window(first)) == 4 })
		// By name: arrival (spec.n rising) is not that order.
		bySort := realtime.Sort{ColumnID: "metadata.name"}
		resorted, _ := f.View(realtime.Query{Scope: podQuery().Scope, Sort: bySort})
		filtered, _ := f.View(realtime.Query{Scope: podQuery().Scope, Sort: byN, Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "p1"}}}})
		ws := watchLoad(t, resorted, bySort)
		wf := watchLoad(t, filtered, byN)
		// p20 does not match the filter.
		Eventually(t, "both built", func() bool { return len(window(resorted)) == 4 && len(window(filtered)) == 3 })
		for i := 4; i < 9; i++ {
			push(i)
		}
		Eventually(t, "all rows", func() bool {
			return len(window(first)) == 9 && len(window(resorted)) == 9 && len(window(filtered)) == 8
		})
		// Rows present before a View existed are in commit order: what the
		// first View showed.
		if !slices.Equal(window(resorted), window(first)) || !slices.Equal(window(filtered), window(first)[1:]) {
			t.Fatalf("arrival orders differ: %v, %v, %v", window(first), window(resorted), window(filtered))
		}
		if !provisional(resorted) || !provisional(filtered) {
			t.Fatal("Views made during the load are not provisional")
		}
		f.Push(Key(""), func(s realtime.Sink) {
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "settled", func() bool {
			return !provisional(resorted) && !provisional(filtered) && resorted.Status().State == realtime.StateLive
		})
		ws.check(t, "sort changed during the load")
		wf.check(t, "filter changed during the load")
	})

	t.Run("progress sums the Stores, a loaded Store at its size", func(t *testing.T) {
		f := NewViewsFixtureWith(t, newViews, newStores)
		v, _ := f.View(podQuery("a", "b"))
		a, _ := f.Acquire(Key("a"))
		b, _ := f.Acquire(Key("b"))
		progress := func(state realtime.SourceState, loaded, expected int64) func() bool {
			return func() bool {
				st := v.Status()
				return st.State == state && st.Loaded == loaded && st.Expected == expected
			}
		}
		// Sources announce Expected; Stores count Loaded (realtime.Status).
		open := func(key realtime.SourceKey, st realtime.Store, prefix string, n int, expected int64) {
			f.Push(key, func(s realtime.Sink) { s.BeginReplace() })
			for i := range n {
				f.pushOne(st, key, Obj(fmt.Sprintf("%s%d", prefix, i), key.Namespace, fmt.Sprintf("p%d", i), "1", int64(i)))
			}
			f.Push(key, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateSyncing, Expected: expected}) })
		}
		open(Key("a"), a, "a", 3, 10)
		open(Key("b"), b, "b", 2, 0)
		Eventually(t, "one Store does not know its size", progress(realtime.StateSyncing, 5, 0))
		f.Push(Key("b"), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateSyncing, Expected: 4}) })
		Eventually(t, "both known", progress(realtime.StateSyncing, 5, 14))
		f.Push(Key("a"), func(s realtime.Sink) {
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "a loaded counts at its size", progress(realtime.StateSyncing, 5, 7))
		if loaded, expected := realtime.LoadProgress([]realtime.Status{
			{State: realtime.StateLive}, {State: realtime.StateSyncing, Loaded: 4, Expected: 4},
		}, []realtime.Status{{Loaded: 3}, {}}); loaded != 7 || expected != 7 {
			t.Fatalf("LoadProgress %d of %d", loaded, expected)
		}
	})
}

func goroutineID() int64 {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	buf = bytes.TrimPrefix(buf, []byte("goroutine "))
	id, _ := strconv.ParseInt(string(buf[:bytes.IndexByte(buf, ' ')]), 10, 64)
	return id
}

