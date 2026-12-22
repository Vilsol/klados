package session

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// What a client was sent for a Record while held was the newest set is out of
// date when it differs from what it would be sent now, unless the Store is
// about to replace the Record anyway.
func TestOutdated(t *testing.T) {
	var newest realtime.LatestColumns
	set := func(version uint64, gen uint64, ids ...string) *realtime.ColumnSet {
		gens := make([]uint64, len(ids))
		for i := range gens {
			gens[i] = gen
		}
		return realtime.BuildColumnSet(realtime.ColumnSetSpec{Version: version, IDs: ids, Gens: gens, Latest: &newest})
	}
	with, without, changed := set(1, 1, "x"), set(2, 1), set(3, 2, "x")
	value, failed, pending := realtime.StringCell("v"), realtime.StateCell(realtime.CellError), realtime.StateCell(realtime.CellPending)
	unavailable := realtime.StateCell(realtime.CellUnavailable)

	for name, tc := range map[string]struct {
		cols, held, latest *realtime.ColumnSet
		cell               realtime.Cell
		want               bool
	}{
		"nothing changed":                          {with, with, with, value, false},
		"a value came back":                        {with, without, with, value, true},
		"an error came back":                       {with, without, with, failed, true},
		"details to load came back":                {with, without, with, pending, true},
		"what came back reads the same":            {with, without, with, unavailable, false},
		"pending for a change that was undone":     {with, changed, with, value, true},
		"pending then and now":                     {with, changed, with, pending, false},
		"pending for a column that is gone again":  {without, with, without, value, true},
		"the Store is about to add the column":     {without, without, with, value, false},
		"the Store is about to drop the column":    {with, with, without, value, false},
		"the Store is about to compute the change": {with, with, changed, value, false},
	} {
		rec := &realtime.Record{UID: "u", Columns: tc.cols}
		if len(tc.cols.IDs) > 0 {
			rec.Cells = []realtime.Cell{tc.cell}
		}
		testza.AssertEqual(t, tc.want, outdated(rec, tc.held, tc.latest, []string{"x"}), name)
	}
}

func TestFilterByCellReachesTheView(t *testing.T) {
	q := toQuery(&kladosv1.ViewQuery{Filter: &kladosv1.Filter{Terms: []*kladosv1.FilterTerm{{Field: kladosv1.FilterTerm_FIELD_CELL, Key: "phase", Values: []string{"a", ""}, Negated: true}}}})
	testza.AssertEqual(t, []realtime.FilterTerm{{Field: realtime.FilterCell, Key: "phase", Values: []string{"a", ""}, Negated: true}}, q.Filter.Terms)
}
