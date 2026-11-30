package view

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func propertyQueries() []realtime.Query {
	pods := func(ns ...string) realtime.Scope {
		return realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: ns}
	}
	name := func(v string, neg bool) realtime.FilterTerm {
		return realtime.FilterTerm{Field: realtime.FilterName, Value: v, Negated: neg}
	}
	label := func(v string) realtime.FilterTerm { return realtime.FilterTerm{Field: realtime.FilterLabel, Value: v} }
	n := realtime.Sort{ColumnID: "spec.n"}
	nDesc := realtime.Sort{ColumnID: "spec.n", Descending: true}
	byName := realtime.Sort{ColumnID: "metadata.name"}
	return []realtime.Query{
		{Scope: pods()},
		{Scope: pods(), Sort: n},
		{Scope: pods(), Sort: nDesc},
		{Scope: pods("a", "c"), Sort: byName},
		{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{name("w", false)}}},
		{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{name("we", false)}}},
		{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{name("web-1", false)}}},
		{Scope: pods(), Sort: n, Filter: realtime.Filter{Terms: []realtime.FilterTerm{name("web", false), label("app=x")}}},
		{Scope: pods(), Sort: n, Filter: realtime.Filter{Terms: []realtime.FilterTerm{name("db", true)}}},
		{Scope: pods("b"), Filter: realtime.Filter{Terms: []realtime.FilterTerm{label("tier")}, CEL: "spec.n > 1"}},
		{Scope: pods(), Sort: nDesc, Filter: realtime.Filter{CEL: "spec.n > 1"}},
		{Scope: pods(), Sort: realtime.Sort{ColumnID: "unknown"}},
	}
}

var celGT1 = func(o *unstructured.Unstructured) realtime.Cell {
	n, _, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "n")
	i, _ := n.(int64)
	return realtime.BoolCell(i > 1)
}

func celMatch(q realtime.Query) func(*realtime.Record) bool {
	if q.Filter.CEL == "" {
		return nil
	}
	id := realtime.CELCellID(q.Filter.CEL)
	return func(r *realtime.Record) bool {
		c, _ := r.Cell(id)
		return c.Kind() == realtime.CellBool && c.Bool()
	}
}

type liveView struct {
	q       realtime.Query
	v       realtime.View
	release func()
	prev    []string
}

// The incremental indexes always equal a full filter and re-sort of the
// Store, across random inserts, updates, deletes, bursts past the bulk and
// overflow thresholds, and queries opened and closed while data churns.
func TestViewsMatchFullResort(t *testing.T) {
	bulk, pend := bulkFloor, pendingFloor
	bulkFloor, pendingFloor = 48, 96
	t.Cleanup(func() { bulkFloor, pendingFloor = bulk, pend })

	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			f := realtimetest.NewViewsFixture(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
				v := New(context.Background(), deps.Stores, deps.Projector)
				// Families must stop before the thresholds are restored.
				t.Cleanup(v.Close)
				return v
			})
			f.Proj.DefineCEL("spec.n > 1", celGT1)
			cluster, _ := f.Acquire(realtimetest.Key(""))
			f.Live(realtimetest.Key(""))
			rng := rand.New(rand.NewPCG(seed, 99))
			var all []string
			for i := range 400 {
				all = append(all, fmt.Sprintf("u%03d", i))
			}
			names := []string{"web-1", "web-10", "web-2", "db", "Web-3", "we", "w"}
			queries := propertyQueries()
			var live []*liveView
			for step := range 60 {
				size := 1 + rng.IntN(20)
				if rng.IntN(6) == 0 {
					size = 150 + rng.IntN(300)
				}
				f.Push(realtimetest.Key(""), func(s realtime.Sink) {
					for range size {
						u := all[rng.IntN(len(all))]
						if rng.IntN(5) == 0 {
							s.Delete(u, "")
							continue
						}
						o := realtimetest.Obj(u, []string{"a", "b", "c", "d"}[rng.IntN(4)], names[rng.IntN(len(names))]+u[1:], fmt.Sprint(step*1000+rng.IntN(1000)), int64(rng.IntN(4)))
						labels := map[string]string{"app": []string{"x", "y", "z"}[rng.IntN(3)]}
						if rng.IntN(2) == 0 {
							labels["tier"] = []string{"front", "back"}[rng.IntN(2)]
						}
						o.SetLabels(labels)
						o.SetAnnotations(map[string]string{"owner": fmt.Sprint("team-", rng.IntN(3))})
						if rng.IntN(4) == 0 {
							unstructured.RemoveNestedField(o.Object, "spec", "n")
						}
						s.Upsert(o)
					}
				})
				for rng.IntN(3) == 0 && len(live) > 0 {
					i := rng.IntN(len(live))
					live[i].release()
					live = slices.Delete(live, i, i+1)
				}
				for len(live) < 6 || rng.IntN(3) == 0 {
					q := queries[rng.IntN(len(queries))]
					v, release, err := f.Views.Acquire(context.Background(), q)
					if err != nil {
						t.Fatal(err)
					}
					live = append(live, &liveView{q: q, v: v, release: release})
					if len(live) > 10 {
						break
					}
				}
				for i, lv := range live {
					realtimetest.Eventually(t, fmt.Sprintf("seed %d step %d view %d %+v", seed, step, i, lv.q), func() bool {
						return viewMatches(lv, cluster, all)
					})
					lv.prev = realtimetest.Expect(cluster, all, lv.q, celMatch(lv.q))
				}
			}
			for _, lv := range live {
				lv.release()
			}
		})
	}
}

func viewMatches(lv *liveView, st realtime.Store, all []string) bool {
	want := realtimetest.Expect(st, all, lv.q, celMatch(lv.q))
	res := lv.v.Window(realtime.WindowRequest{Limit: 10_000})
	got := make([]string, len(res.Records))
	for i, r := range res.Records {
		got[i] = r.UID
	}
	if !slices.Equal(got, want) || res.Total != len(want) {
		return false
	}
	for _, u := range all {
		r := lv.v.Get(u)
		if slices.Contains(want, u) != (r != nil) || (r != nil && r != st.Get(u)) {
			return false
		}
	}
	if len(lv.prev) >= 4 {
		var anchors []realtime.Anchor
		for j, u := range lv.prev[1:] {
			anchors = append(anchors, realtime.Anchor{UID: u, Pos: j})
		}
		req := realtime.WindowRequest{Offset: 2, Limit: 5, Anchors: anchors}
		order := make([]*realtime.Record, len(want))
		index := map[string]int{}
		for i, u := range want {
			order[i], index[u] = st.Get(u), i
		}
		exp := realtimetest.WindowOf(order, index, 0, req)
		got := lv.v.Window(req)
		if got.Offset != exp.Offset || got.AnchorUID != exp.AnchorUID || !slices.Equal(uidsOf(got.Records), uidsOf(exp.Records)) {
			return false
		}
	}
	if keys, total, _ := lv.v.Keys(3, 4); total != len(want) || len(keys) != max(0, min(4, len(want)-3)) || (len(keys) > 0 && keys[0].UID != want[3]) {
		return false
	}
	var scoped []*realtime.Record
	for _, u := range all {
		if r := st.Get(u); r != nil && (len(lv.q.Namespaces) == 0 || slices.Contains(lv.q.Namespaces, r.Namespace)) {
			scoped = append(scoped, r)
		}
	}
	reqs := []realtime.FacetRequest{
		{Kind: realtime.FacetNamespace, Limit: 2},
		{Kind: realtime.FacetLabelKey, Limit: 5},
		{Kind: realtime.FacetLabelValue, Key: "app", Prefix: "X", Limit: 5},
		{Kind: realtime.FacetLabelValue, Key: "tier", Limit: 1},
		{Kind: realtime.FacetAnnotationKey, Limit: 5},
		{Kind: realtime.FacetAnnotationValue, Key: "owner", Prefix: "team-", Limit: 2},
	}
	return facetsEqual(lv.v.Facets(reqs), realtimetest.FacetsOf(scoped, reqs))
}

func facetsEqual(a, b []realtime.FacetResult) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Kind != b[i].Kind || a[i].Key != b[i].Key || a[i].Truncated != b[i].Truncated {
			return false
		}
		if len(a[i].Values) != len(b[i].Values) || (len(a[i].Values) > 0 && !reflect.DeepEqual(a[i].Values, b[i].Values)) {
			return false
		}
	}
	return true
}

func uidsOf(recs []*realtime.Record) []string {
	out := make([]string, len(recs))
	for i, r := range recs {
		out[i] = r.UID
	}
	return out
}
