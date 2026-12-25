package view

import (
	"cmp"
	"container/heap"
	"context"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// maxTallies bounds the tallies a family, and each of its members, keeps:
// one per requested facet or sum, least recently requested evicted first.
const maxTallies = 32

// A tally nobody has read for tallyIdle, through tallyMissed changes of the
// View, is dropped: a reader that follows the View reads it far more often.
// It then costs its first scan again.
var (
	tallyIdle         = time.Minute
	tallyMissed int32 = 100
)

// tallySum is a tally's kind for View.Sums, beside the FacetKinds.
const tallySum realtime.FacetKind = -2

type tallyKey struct {
	kind realtime.FacetKind
	key  string
	by   string // of a sum for each value of another cell, its id
}

func (k tallyKey) ofCell() bool {
	return k.kind == realtime.FacetCell || k.kind == realtime.FacetItems || k.kind == tallySum
}

// tally counts one facet, or sums one cell. It is built by one scan on the
// first request and kept current by every change after, so a request (one per
// keystroke in a search box) costs O(distinct values), not O(rows).
type tally struct {
	k      tallyKey
	counts map[string]*facetCount
	sum    exactSum
	groups map[string]*group
	// Of a cell: the rows, those in counts or groups, those without a value,
	// and the set that says which cells are out of date.
	rows    int
	valued  int
	rest    realtime.FacetRest
	cols    *realtime.ColumnSet
	tooMany bool

	lastRead atomic.Int64
	missed   atomic.Int32
}

type facetCount struct {
	n     int
	lower string
}

// group is the sum of n rows.
type group struct {
	n   int
	sum exactSum
}

func newTally(k tallyKey, cols *realtime.ColumnSet) *tally {
	return &tally{k: k, counts: map[string]*facetCount{}, groups: map[string]*group{}, cols: cols}
}

// add counts r (d is 1) or takes it back (-1).
func (t *tally) add(r *realtime.Record, d int) {
	switch t.k.kind {
	case realtime.FacetNamespace:
		t.count(r.Namespace, d)
	case realtime.FacetLabelKey:
		for key := range r.Labels {
			t.count(key, d)
		}
	case realtime.FacetLabelValue:
		if v, ok := r.Labels[t.k.key]; ok {
			t.count(v, d)
		}
	case realtime.FacetAnnotationKey:
		for key := range r.Annotations {
			t.count(key, d)
		}
	case realtime.FacetAnnotationValue:
		if v, ok := r.Annotations[t.k.key]; ok {
			t.count(v, d)
		}
	case realtime.FacetCell, realtime.FacetItems, tallySum:
		t.addCell(r, d)
	}
}

// replace counts nw instead of old; nil is none.
func (t *tally) replace(old, nw *realtime.Record) {
	if old != nil && nw != nil && t.k.ofCell() {
		same := func(id string) bool {
			a, hasA := old.CellIn(t.cols, id)
			b, hasB := nw.CellIn(t.cols, id)
			return a == b && hasA == hasB
		}
		if same(t.k.key) && (t.k.by == "" || same(t.k.by)) {
			return
		}
	}
	if old != nil {
		t.add(old, -1)
	}
	if nw != nil {
		t.add(nw, 1)
	}
}

func (t *tally) addCell(r *realtime.Record, d int) {
	t.rows += d
	c, ok := r.CellIn(t.cols, t.k.key)
	if t.left(c, ok, d) {
		return
	}
	switch t.k.kind {
	case tallySum:
		if t.k.by != "" {
			t.addGroup(r, c, d)
		} else if !t.sum.add(c, d) {
			t.rest.Other += d
		}
		return
	case realtime.FacetItems:
		vs, ok := c.FacetItems()
		switch {
		case ok && len(vs) == 0:
			return
		case !ok || t.tooMany:
			t.rest.Other += d
			return
		}
		for _, v := range vs {
			t.count(v, d)
		}
	default:
		v, ok := c.FacetValue()
		if !ok || t.tooMany {
			t.rest.Other += d
			return
		}
		t.count(v, d)
	}
	t.valued += d
	t.bound()
}

// left counts c, if it has no value, among those left out.
func (t *tally) left(c realtime.Cell, ok bool, d int) bool {
	switch {
	case !ok || c.Kind() == realtime.CellUnavailable:
		t.rest.Unavailable += d
	case c.Kind() == realtime.CellPending:
		t.rest.Pending += d
	case c.Kind() == realtime.CellError:
		t.rest.Error += d
	default:
		return false
	}
	return true
}

// addGroup adds c to the sum of those rows that r is with.
func (t *tally) addGroup(r *realtime.Record, c realtime.Cell, d int) {
	by, ok := r.CellIn(t.cols, t.k.by)
	if t.left(by, ok, d) {
		return
	}
	v, ok := by.FacetValue()
	if !ok || t.tooMany {
		t.rest.Other += d
		return
	}
	g := t.groups[v]
	if g == nil {
		g = &group{}
	}
	if !g.sum.add(c, d) {
		t.rest.Other += d
		return
	}
	t.groups[v] = g
	if g.n += d; g.n <= 0 {
		delete(t.groups, v)
	}
	t.valued += d
	t.bound()
}

// bound gives up the values of a cell that has too many. They are not counted
// again before the tally is built anew.
func (t *tally) bound() {
	if max(len(t.counts), len(t.groups)) > realtime.MaxFacetValues {
		t.giveUp()
	}
}

func (t *tally) giveUp() {
	t.rest.Other += t.valued
	t.valued, t.counts, t.groups, t.tooMany = 0, nil, nil, true
}

func (t *tally) count(v string, d int) {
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
}

// merge adds what o counted of other rows.
func (t *tally) merge(o *tally) {
	t.rows += o.rows
	t.rest.Pending += o.rest.Pending
	t.rest.Unavailable += o.rest.Unavailable
	t.rest.Error += o.rest.Error
	t.rest.Other += o.rest.Other
	t.sum.merge(&o.sum)
	t.valued += o.valued
	if t.tooMany || o.tooMany {
		t.giveUp()
		return
	}
	for v, c := range o.counts {
		if have := t.counts[v]; have != nil {
			have.n += c.n
		} else {
			t.counts[v] = c
		}
	}
	for v, g := range o.groups {
		if have := t.groups[v]; have != nil {
			have.n += g.n
			have.sum.merge(&g.sum)
		} else {
			t.groups[v] = g
		}
	}
	if t.k.ofCell() {
		t.bound()
	}
}

// tallyOf builds the tally for k from the rows of o that in accepts (nil for
// all), counting on every core for many.
func tallyOf(k tallyKey, o *order, cols *realtime.ColumnSet, in func(*realtime.Record) bool) *tally {
	if o == nil {
		return newTally(k, cols)
	}
	parts := make([]*tally, 1)
	if o.Len() >= parallelSortMin {
		parts = make([]*tally, min(runtime.GOMAXPROCS(0), 16))
	}
	per := (len(o.blocks) + len(parts) - 1) / len(parts)
	var wg caught.Group
	for p := range parts {
		t := newTally(k, cols)
		parts[p] = t
		blocks := o.blocks[min(p*per, len(o.blocks)):min((p+1)*per, len(o.blocks))]
		count := func() {
			for _, b := range blocks {
				for i := range b {
					if in == nil || in(b[i].rec) {
						t.add(b[i].rec, 1)
					}
				}
			}
		}
		if len(parts) == 1 {
			count()
		} else {
			wg.Go(context.Background(), "counting the values of a list", count)
		}
	}
	wg.Wait()
	for _, t := range parts[1:] {
		parts[0].merge(t)
	}
	return parts[0]
}

// tallies are those of a family, over its scope, or of a member, over the rows
// it lets through. Guarded by the family lock.
type tallies map[tallyKey]*tally

func (ts *tallies) insert(t *tally) {
	if *ts == nil {
		*ts = tallies{}
	}
	if len(*ts) >= maxTallies {
		var oldest *tally
		for _, o := range *ts {
			if oldest == nil || o.lastRead.Load() < oldest.lastRead.Load() {
				oldest = o
			}
		}
		delete(*ts, oldest.k)
	}
	(*ts)[t.k] = t
}

// insteadOf makes t as wanted as old was.
func (t *tally) insteadOf(old *tally) *tally {
	t.lastRead.Store(old.lastRead.Load())
	t.missed.Store(old.missed.Load())
	return t
}

// expire drops those nobody reads any more; called once per step that changed
// what they count, and so told whoever follows them.
func (ts tallies) expire(now time.Time) {
	for k, t := range ts {
		if t.missed.Add(1) > tallyMissed && now.UnixNano()-t.lastRead.Load() > int64(tallyIdle) {
			delete(ts, k)
		}
	}
}

// recolumn drops those of cells that cols defines otherwise than the set they
// were counted by.
func (ts tallies) recolumn(cols *realtime.ColumnSet) {
	for k, t := range ts {
		if k.ofCell() && (defOf(cols, k.key) != defOf(t.cols, k.key) || defOf(cols, k.by) != defOf(t.cols, k.by)) {
			delete(ts, k)
		}
	}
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

func (t *tally) result(req realtime.FacetRequest) realtime.FacetResult {
	prefix := strings.ToLower(req.Prefix)
	limit := max(req.Limit, 0)
	h := make(worstFirst, 0, min(limit, len(t.counts)))
	matched, counted := 0, 0
	for v, c := range t.counts {
		if !strings.HasPrefix(c.lower, prefix) {
			continue
		}
		matched++
		counted += c.n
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
	return realtime.FacetResult{Kind: req.Kind, Key: req.Key, Values: values, Truncated: t.tooMany || matched > limit, Rows: t.rows, Rest: t.rest, Counted: counted}
}

func (t *tally) sums(req realtime.SumRequest) realtime.SumResult {
	out := realtime.SumResult{Rows: t.rows, Rest: t.rest}
	if req.By == "" {
		out.Value = t.sum.value()
		return out
	}
	all := slices.SortedFunc(maps.Keys(t.groups), func(a, b string) int {
		return cmp.Or(t.groups[b].sum.compare(&t.groups[a].sum), cmp.Compare(a, b))
	})
	out.Truncated = t.tooMany || len(all) > req.Limit
	for _, v := range all[:min(len(all), max(req.Limit, 0))] {
		out.Groups = append(out.Groups, realtime.SumGroup{Value: v, Sum: t.groups[v].sum.value()})
	}
	return out
}

func better(a, b facetValue) bool {
	if a.n != b.n {
		return a.n > b.n
	}
	return a.value < b.value
}
