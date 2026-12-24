package view

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
)

var benchCols = realtime.NewAliasedColumnSet(1, []string{"name", "n"}, map[string]string{"sort:name": "name", "sort:n": "n"})

func benchRecord(rng *rand.Rand, i int) *realtime.Record {
	ns := fmt.Sprintf("team-%02d", rng.IntN(40))
	name := fmt.Sprintf("web-%d-%05x", rng.IntN(5000), rng.IntN(1<<20))
	return &realtime.Record{
		UID: fmt.Sprintf("%08x-%08x", i, rng.Uint32()), Namespace: ns, Name: name,
		Labels:      map[string]string{"app": fmt.Sprintf("app-%d", rng.IntN(100)), "pod-template-hash": fmt.Sprintf("%06x", rng.IntN(1<<24))},
		Annotations: map[string]string{"owner": fmt.Sprintf("team-%d", rng.IntN(20))},
		Columns:     benchCols,
		Cells:       []realtime.Cell{realtime.StringCell(name), realtime.IntCell(int64(rng.IntN(20)))},
	}
}

func benchRecords(n int) []*realtime.Record {
	rng := rand.New(rand.NewPCG(uint64(n), 1))
	out := make([]*realtime.Record, n)
	for i := range out {
		out[i] = benchRecord(rng, i)
	}
	return out
}

var benchSorts = []struct {
	name string
	sort realtime.Sort
}{{"default", realtime.Sort{}}, {"int", realtime.Sort{ColumnID: "n"}}, {"string", realtime.Sort{ColumnID: "name"}}}

var benchSizes = []int{100_000, 1_000_000}

// benchFamily is a family built from recs without Stores or a goroutine.
func benchFamily(recs []*realtime.Record, s realtime.Sort) *family {
	f := &family{sorter: newSorter(s), cur: newSorter(s), settled: true, sortID: newSorter(s).id, lastCols: benchCols, scoped: make(map[string]*realtime.Record, len(recs))}
	for _, r := range recs {
		f.scoped[r.UID] = r
	}
	f.rebuild(f.scoped, f.sorter, nil, "bench")
	return f
}

func benchMember(f *family, filter realtime.Filter) *member {
	m := &member{fam: f, filter: filter}
	m.lower()
	m.conditions()
	return m
}

// BenchmarkIndexBuild is a full sort and index build: what a sort change or
// a new scope costs.
func BenchmarkIndexBuild(b *testing.B) {
	for _, n := range benchSizes {
		recs := benchRecords(n)
		for _, bs := range benchSorts {
			b.Run(fmt.Sprintf("%d/%s", n, bs.name), func(b *testing.B) {
				s := newSorter(bs.sort)
				es := make([]entry, n)
				for b.Loop() {
					for i, r := range recs {
						es[i] = s.entry(r)
					}
					sortEntries(es, s)
					newOrder(s).build(es)
				}
			})
		}
	}
}

// BenchmarkReposition moves one changed Record to its new place: what a
// single-object change costs, in the base order and one filtered member.
func BenchmarkReposition(b *testing.B) {
	for _, n := range benchSizes {
		recs := benchRecords(n)
		for _, bs := range benchSorts {
			b.Run(fmt.Sprintf("%d/%s", n, bs.name), func(b *testing.B) {
				f := benchFamily(recs, bs.sort)
				m := benchMember(f, realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "web-1"}}})
				f.buildNew([]*member{m})
				members := []*member{m}
				rng := rand.New(rand.NewPCG(9, 9))
				for b.Loop() {
					old := recs[rng.IntN(n)]
					cur := f.scoped[old.UID]
					nw := *cur
					nw.Name = fmt.Sprintf("web-%d-%05x", rng.IntN(5000), rng.IntN(1<<20))
					nw.Cells = []realtime.Cell{realtime.StringCell(nw.Name), realtime.IntCell(int64(rng.IntN(20)))}
					f.move(cur, &nw, members)
				}
			})
		}
	}
}

// BenchmarkWindow reads 100 rows at an arbitrary offset, plain and anchored.
func BenchmarkWindow(b *testing.B) {
	for _, n := range benchSizes {
		recs := benchRecords(n)
		f := benchFamily(recs, realtime.Sort{ColumnID: "name"})
		m := &member{fam: f, all: true, built: true}
		rng := rand.New(rand.NewPCG(3, 3))
		b.Run(fmt.Sprintf("%d/offset", n), func(b *testing.B) {
			for b.Loop() {
				m.Window(realtime.WindowRequest{Offset: rng.IntN(n), Limit: 100})
			}
		})
		b.Run(fmt.Sprintf("%d/anchored", n), func(b *testing.B) {
			for b.Loop() {
				m.Window(realtime.WindowRequest{Offset: rng.IntN(n), Limit: 100, Anchors: []realtime.Anchor{{UID: "gone"}, {UID: recs[rng.IntN(n)].UID, Pos: 3}}})
			}
		})
	}
}

// BenchmarkFilterChange is one keystroke in the name box: a new member built
// by an ordered scan of the base ("w"), or of the member it narrows ("web-1"
// after "web-").
func BenchmarkFilterChange(b *testing.B) {
	name := func(v string) realtime.Filter {
		return realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: v}}}
	}
	for _, n := range benchSizes {
		recs := benchRecords(n)
		f := benchFamily(recs, realtime.Sort{ColumnID: "n"})
		parent := benchMember(f, name("web-1"))
		f.buildNew([]*member{parent})
		b.Run(fmt.Sprintf("%d/from-base", n), func(b *testing.B) {
			for b.Loop() {
				f.buildNew([]*member{benchMember(f, name("b-9"))})
			}
		})
		b.Run(fmt.Sprintf("%d/narrowing", n), func(b *testing.B) {
			for b.Loop() {
				f.buildNew([]*member{parent, benchMember(f, name("web-12"))})
			}
		})
	}
}

// BenchmarkFacets answers the search box's autocomplete: the first request
// of a facet scans the scope once, later ones read the maintained table.
func BenchmarkFacets(b *testing.B) {
	for _, n := range benchSizes {
		recs := benchRecords(n)
		f := benchFamily(recs, realtime.Sort{})
		m := &member{fam: f, all: true, built: true}
		reqs := []realtime.FacetRequest{{Kind: realtime.FacetNamespace, Limit: 50}, {Kind: realtime.FacetLabelValue, Key: "app", Prefix: "app-1", Limit: 50}}
		unique := []realtime.FacetRequest{{Kind: realtime.FacetLabelValue, Key: "pod-template-hash", Prefix: "a", Limit: 50}}
		b.Run(fmt.Sprintf("%d/first", n), func(b *testing.B) {
			for b.Loop() {
				f.tallies = nil
				m.Facets(reqs)
			}
		})
		m.Facets(reqs)
		b.Run(fmt.Sprintf("%d/maintained", n), func(b *testing.B) {
			for b.Loop() {
				m.Facets(reqs)
			}
		})
		m.Facets(unique)
		b.Run(fmt.Sprintf("%d/maintained-unique-values", n), func(b *testing.B) {
			for b.Loop() {
				m.Facets(unique)
			}
		})
		b.Run(fmt.Sprintf("%d/update", n), func(b *testing.B) {
			rng := rand.New(rand.NewPCG(1, 1))
			for b.Loop() {
				r := recs[rng.IntN(n)]
				for _, t := range f.tallies {
					t.replace(r, r)
				}
			}
		})
	}
}

// BenchmarkCellTallies counts and adds up cells: the first request scans the
// rows, a later one reads the tally, and a change of a counted cell costs the
// same whatever the number of rows.
func BenchmarkCellTallies(b *testing.B) {
	n := benchSizes[0]
	recs := benchRecords(n)
	cpu := realtime.NewColumnSet(2, []string{"name", "n", "cpu", "list"})
	for i, r := range recs {
		r.Columns = cpu
		r.Cells = append(r.Cells, realtime.StringCell(fmt.Sprintf("%dm", 50*(i%40))), realtime.JSONCell(fmt.Appendf(nil, `["p%d","p%d"]`, i%7, i%11)))
	}
	f := benchFamily(recs, realtime.Sort{})
	f.lastCols = cpu
	m := &member{fam: f, all: true, built: true}
	members := []*member{m}
	facet := []realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "n", Limit: 50}}
	reads := []struct {
		name string
		read func()
	}{
		{"facet", func() { m.Facets(facet) }},
		{"sum-ints", func() { m.Sums([]realtime.SumRequest{{Key: "n"}}) }},
		{"sum-quantities", func() { m.Sums([]realtime.SumRequest{{Key: "cpu"}}) }},
		{"sum-by", func() { m.Sums([]realtime.SumRequest{{Key: "cpu", By: "n", Limit: 50}}) }},
		{"facet-items", func() { m.Facets([]realtime.FacetRequest{{Kind: realtime.FacetItems, Key: "list", Limit: 50}}) }},
	}
	change := func(b *testing.B) {
		rng := rand.New(rand.NewPCG(9, 9))
		for b.Loop() {
			cur := f.scoped[recs[rng.IntN(n)].UID]
			nw := *cur
			nw.Cells = []realtime.Cell{cur.Cells[0], realtime.IntCell(int64(rng.IntN(20))), realtime.StringCell("250m"), realtime.JSONCell(fmt.Appendf(nil, `["p%d"]`, rng.IntN(20)))}
			f.move(cur, &nw, members)
		}
	}
	b.Run("change/unasked", change)
	for _, r := range reads {
		b.Run(r.name+"/first", func(b *testing.B) {
			for b.Loop() {
				f.tallies = nil
				r.read()
			}
		})
		b.Run(r.name+"/read", func(b *testing.B) {
			for b.Loop() {
				r.read()
			}
		})
		b.Run(r.name+"/change", change)
	}
}
