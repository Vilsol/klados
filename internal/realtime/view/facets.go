package view

import (
	"container/heap"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/klados/internal/realtime"
)

// maxFacetTables bounds the facet tables a family keeps: a table per
// requested (kind, key), least recently requested evicted first.
const maxFacetTables = 32

type facetKey struct {
	kind realtime.FacetKind
	key  string
}

// facetTable counts one facet over a family's scope. It is built by one scan
// on the first request and kept current by every change after, so a request
// (one per keystroke in a search box) costs O(distinct values), not O(rows).
type facetTable struct {
	counts   map[string]*facetCount
	lastUsed atomic.Int64
}

type facetCount struct {
	n     int
	lower string
}

func (k facetKey) each(r *realtime.Record, fn func(string)) {
	switch k.kind {
	case realtime.FacetNamespace:
		fn(r.Namespace)
	case realtime.FacetLabelKey:
		for key := range r.Labels {
			fn(key)
		}
	case realtime.FacetLabelValue:
		if v, ok := r.Labels[k.key]; ok {
			fn(v)
		}
	case realtime.FacetAnnotationKey:
		for key := range r.Annotations {
			fn(key)
		}
	case realtime.FacetAnnotationValue:
		if v, ok := r.Annotations[k.key]; ok {
			fn(v)
		}
	}
}

func (t *facetTable) add(k facetKey, r *realtime.Record, d int) {
	k.each(r, func(v string) {
		c := t.counts[v]
		if c == nil {
			if d < 0 {
				return
			}
			c = &facetCount{lower: strings.ToLower(v)}
			t.counts[v] = c
		}
		if c.n += d; c.n <= 0 {
			delete(t.counts, v)
		}
	})
}

// countFacet builds the table for k from an order holding the scope,
// counting on every core for large scopes.
func countFacet(k facetKey, o *order) *facetTable {
	procs := min(runtime.GOMAXPROCS(0), 16)
	if o.Len() < parallelSortMin || procs < 2 {
		t := &facetTable{counts: map[string]*facetCount{}}
		o.each(func(e *entry) { t.add(k, e.rec, 1) })
		return t
	}
	parts := make([]map[string]int, procs)
	per := (len(o.blocks) + procs - 1) / procs
	var wg sync.WaitGroup
	for p := range parts {
		lo, hi := min(p*per, len(o.blocks)), min((p+1)*per, len(o.blocks))
		wg.Go(func() {
			counts := map[string]int{}
			for _, b := range o.blocks[lo:hi] {
				for i := range b {
					k.each(b[i].rec, func(v string) { counts[v]++ })
				}
			}
			parts[p] = counts
		})
	}
	wg.Wait()
	t := &facetTable{counts: make(map[string]*facetCount, len(parts[0]))}
	for _, part := range parts {
		for v, n := range part {
			c := t.counts[v]
			if c == nil {
				c = &facetCount{lower: strings.ToLower(v)}
				t.counts[v] = c
			}
			c.n += n
		}
	}
	return t
}

// facets is a family's set of tables. Guarded by the family lock.
type facets struct {
	tables map[facetKey]*facetTable
	clock  atomic.Int64
}

func (f *facets) update(old, nw *realtime.Record) {
	for k, t := range f.tables {
		if old != nil {
			t.add(k, old, -1)
		}
		if nw != nil {
			t.add(k, nw, 1)
		}
	}
}

func (f *facets) insert(k facetKey, t *facetTable) {
	if f.tables == nil {
		f.tables = map[facetKey]*facetTable{}
	}
	if len(f.tables) >= maxFacetTables {
		var oldest facetKey
		first := true
		for key, tb := range f.tables {
			if first || tb.lastUsed.Load() < f.tables[oldest].lastUsed.Load() {
				oldest, first = key, false
			}
		}
		delete(f.tables, oldest)
	}
	f.tables[k] = t
}

type facetValue struct {
	value string
	n     int
}

// worse orders facet values the other way round from klados.v1.FacetResult
// (count descending, then value ascending), so a heap keeps the best limit.
type worstFirst []facetValue

func (h worstFirst) Len() int { return len(h) }
func (h worstFirst) Less(i, j int) bool {
	if h[i].n != h[j].n {
		return h[i].n < h[j].n
	}
	return h[i].value > h[j].value
}
func (h worstFirst) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *worstFirst) Push(x any)   { *h = append(*h, x.(facetValue)) }
func (h *worstFirst) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

func (t *facetTable) result(req realtime.FacetRequest) realtime.FacetResult {
	prefix := strings.ToLower(req.Prefix)
	limit := max(req.Limit, 0)
	h := make(worstFirst, 0, min(limit, len(t.counts)))
	matched := 0
	for v, c := range t.counts {
		if !strings.HasPrefix(c.lower, prefix) {
			continue
		}
		matched++
		fv := facetValue{value: v, n: c.n}
		switch {
		case len(h) < limit:
			heap.Push(&h, fv)
		case limit > 0 && better(fv, h[0]):
			h[0] = fv
			heap.Fix(&h, 0)
		}
	}
	values := make([]realtime.FacetValue, len(h))
	for i := len(h) - 1; i >= 0; i-- {
		fv := heap.Pop(&h).(facetValue)
		values[i] = realtime.FacetValue{Value: fv.value, Count: fv.n}
	}
	return realtime.FacetResult{Kind: req.Kind, Key: req.Key, Values: values, Truncated: matched > limit}
}

func better(a, b facetValue) bool {
	if a.n != b.n {
		return a.n > b.n
	}
	return a.value < b.value
}
