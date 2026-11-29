package realtimetest

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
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
						s.Delete(u)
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
		case <-time.After(5 * time.Second):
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
				c, _ := r.Cell(realtime.CELCellID(q.Filter.CEL))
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

func goroutineID() int64 {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	buf = bytes.TrimPrefix(buf, []byte("goroutine "))
	id, _ := strconv.ParseInt(string(buf[:bytes.IndexByte(buf, ' ')]), 10, 64)
	return id
}

