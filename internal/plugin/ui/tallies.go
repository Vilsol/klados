package ui

import (
	"maps"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
)

// Tallies are the facets and sums of a declared view that a template's
// expressions read, by name: the ids of the cells to count or add up.
type Tallies struct {
	Facets map[string]string
	Sums   map[string]SumCells
}

// SumCells are the cell that a sum adds up, and the one for whose values there
// is a sum each, "" for one sum of all.
type SumCells struct{ Of, By string }

// Cells are the ids of all cells that t reads.
func (t Tallies) Cells() []string {
	ids := slices.Collect(maps.Values(t.Facets))
	for _, s := range t.Sums {
		if ids = append(ids, s.Of); s.By != "" {
			ids = append(ids, s.By)
		}
	}
	return ids
}

// Tallies are those of the declared views that t reads, by view.
func (t *Template) Tallies() map[string]Tallies {
	var reads []string
	for _, e := range t.Exprs {
		reads = append(reads, e.Tallies...)
	}
	out := map[string]Tallies{}
	for ptr, e := range t.Exprs {
		segs := strings.Split(ptr, "/")
		if len(segs) < 5 || segs[1] != nViews || (segs[3] != "facets" && segs[3] != "sums") {
			continue
		}
		view, kind, name := segs[2], segs[3], segs[4]
		if !slices.ContainsFunc(reads, func(r string) bool { return tallyReads(r, view+"."+kind+"."+name) }) {
			continue
		}
		v, ok := out[view]
		if !ok {
			v = Tallies{Facets: map[string]string{}, Sums: map[string]SumCells{}}
			out[view] = v
		}
		id, sum := realtime.CELCellID(e.Source), v.Sums[name]
		switch {
		case kind == "facets":
			v.Facets[name] = id
			continue
		case len(segs) > 5 && segs[5] == "by":
			sum.By = id
		default:
			sum.Of = id
		}
		v.Sums[name] = sum
	}
	return out
}

// tallyReads reports whether an expression that reads r (Expr.Tallies) reads
// the facet or sum tally ("nodes.facets.ready").
func tallyReads(r, tally string) bool {
	rs, ts := strings.SplitN(r, ".", 3), strings.SplitN(tally, ".", 3)
	for i := range rs {
		if rs[i] != "" && rs[i] != ts[i] {
			return false
		}
	}
	return true
}
