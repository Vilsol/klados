package ui

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
)

// Tallies are the facets and sums of a declared view that a template's
// expressions read, by name: the ids of the cells to count or add up.
type Tallies struct {
	Facets, Sums map[string]string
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
		if len(segs) != 5 || segs[1] != nViews || (segs[3] != "facets" && segs[3] != "sums") {
			continue
		}
		view, kind, name := segs[2], segs[3], segs[4]
		if !slices.ContainsFunc(reads, func(r string) bool { return tallyReads(r, view+"."+kind+"."+name) }) {
			continue
		}
		v, ok := out[view]
		if !ok {
			v = Tallies{Facets: map[string]string{}, Sums: map[string]string{}}
			out[view] = v
		}
		if kind == "facets" {
			v.Facets[name] = realtime.CELCellID(e.Source)
		} else {
			v.Sums[name] = realtime.CELCellID(e.Source)
		}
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
