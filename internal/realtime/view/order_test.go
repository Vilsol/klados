package view

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
)

var testCols = realtime.NewAliasedColumnSet(1, []string{"n"}, map[string]string{"sort:n": "n"})

func testRec(uid string, n int64) *realtime.Record {
	return &realtime.Record{UID: uid, Namespace: "ns", Name: "name-" + uid, Columns: testCols, Cells: []realtime.Cell{realtime.IntCell(n)}}
}

func checkOrder(t *testing.T, o *order, want []entry) {
	t.Helper()
	if o.Len() != len(want) {
		t.Fatalf("len %d, want %d", o.Len(), len(want))
	}
	var got []*realtime.Record
	o.each(func(e *entry) { got = append(got, e.rec) })
	for i := range want {
		if got[i] != want[i].rec {
			t.Fatalf("position %d: %s, want %s", i, got[i].UID, want[i].rec.UID)
		}
	}
	for _, i := range []int{0, len(want) / 3, len(want) - 1} {
		if i < 0 || i >= len(want) {
			continue
		}
		if r, ok := o.rank(&want[i]); !ok || r != i {
			t.Fatalf("rank of %d: %d %v", i, r, ok)
		}
		window := o.appendRange(nil, i, 7)
		for k, r := range window {
			if r != want[i+k].rec {
				t.Fatalf("window at %d, row %d", i, k)
			}
		}
		if len(window) != min(7, len(want)-i) {
			t.Fatalf("window at %d has %d rows", i, len(window))
		}
	}
	sum := 0
	for _, b := range o.blocks {
		if len(b) == 0 || len(b) > blockMax {
			t.Fatalf("block of %d entries", len(b))
		}
		sum += len(b)
	}
	if sum != o.n {
		t.Fatalf("blocks hold %d, n is %d", sum, o.n)
	}
}

// The incremental order always equals a full sort of the same entries.
func TestOrderMatchesFullSort(t *testing.T) {
	for _, s := range []sorter{newSorter(realtime.Sort{}), newSorter(realtime.Sort{ColumnID: "n"}), newSorter(realtime.Sort{ColumnID: "n", Descending: true})} {
		rng := rand.New(rand.NewPCG(1, uint64(len(s.id))))
		o := newOrder(s)
		live := map[string]entry{}
		for step := range 40_000 {
			uid := fmt.Sprintf("u%04d", rng.IntN(3000))
			cur, present := live[uid]
			switch op := rng.IntN(10); {
			case op < 5:
				e := s.entry(testRec(uid, int64(rng.IntN(50))))
				if present {
					if s.sameKey(&cur, &e) {
						o.replace(&cur, e.rec)
					} else {
						o.remove(&cur)
						o.insert(e)
					}
				} else {
					o.insert(e)
				}
				live[uid] = e
			default:
				if present {
					if !o.remove(&cur) {
						t.Fatalf("remove of a present entry failed")
					}
					delete(live, uid)
				}
			}
			if step%997 == 0 || step == 39_999 {
				want := slices.Collect(func(yield func(entry) bool) {
					for _, e := range live {
						if !yield(e) {
							return
						}
					}
				})
				slices.SortFunc(want, func(a, b entry) int { return s.cmp(&a, &b) })
				checkOrder(t, o, want)
			}
		}
		// Drain to empty and refill through build.
		for _, e := range live {
			o.remove(&e)
		}
		checkOrder(t, o, nil)
	}
}

func TestSortEntriesParallel(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	s := newSorter(realtime.Sort{ColumnID: "n"})
	es := make([]entry, 3*parallelSortMin+17)
	for i := range es {
		es[i] = s.entry(testRec(fmt.Sprintf("u%d", i), int64(rng.IntN(1000))))
	}
	want := slices.Clone(es)
	slices.SortFunc(want, func(a, b entry) int { return s.cmp(&a, &b) })
	sortEntries(es, s)
	for i := range es {
		if es[i].rec != want[i].rec {
			t.Fatalf("position %d differs", i)
		}
	}
	o := newOrder(s)
	o.build(es)
	checkOrder(t, o, want)
}
