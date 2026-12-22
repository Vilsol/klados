package list

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// fixedSource has the same Records at every read, whatever is newest.
type fixedSource []*realtime.Record

func (s fixedSource) Window(realtime.WindowRequest) realtime.WindowResult {
	return realtime.WindowResult{Version: 1, Total: len(s), Records: s}
}

func (fixedSource) Keys(int, int) ([]realtime.ObjectKey, int, uint64) { return nil, 0, 1 }

func (fixedSource) Status() realtime.Status { return realtime.Status{State: realtime.StateLive} }

func pluginColumn(rows int) (src fixedSource, latest *realtime.LatestColumns, with *realtime.ColumnSet) {
	latest = &realtime.LatestColumns{}
	with = realtime.BuildColumnSet(realtime.ColumnSetSpec{Version: 1, IDs: []string{"Name", "p/x"}, Gens: []uint64{1, 2}, Latest: latest})
	latest.Store(with)
	for i := range rows {
		src = append(src, &realtime.Record{
			UID: name(i), Name: name(i), Version: uint64(i + 1), Columns: with,
			Cells: []realtime.Cell{realtime.StringCell(name(i)), realtime.StringCell("value")},
		})
	}
	return src, latest, with
}

// While a plugin reloads its column leaves the newest set, and comes back with
// the same Records.
func TestTable_ColumnThatComesBackShowsInRowsReadWithoutIt(t *testing.T) {
	src, latest, with := pluginColumn(1)
	without := realtime.BuildColumnSet(realtime.ColumnSetSpec{Version: 2, IDs: []string{"Name"}, Gens: []uint64{1}, Latest: latest})

	now := noon
	table := New(Options{Layout: Layout{Shown: []Column{{ID: "Name"}, {ID: "p/x"}}}, Now: func() time.Time { return now }})
	cell := func() Cell {
		now = now.Add(pace)
		table.Changed()
		table.Poll()
		return table.rows[0].Cells[1]
	}
	table.SetSource(src)
	table.Frame(400, 400)
	testza.AssertEqual(t, "value", cell().Text)

	latest.Store(without)
	testza.AssertNotEqual(t, "value", cell().Text)

	latest.Store(with)
	testza.AssertEqual(t, "value", cell().Text)

	row := table.rows[0]
	cell()
	testza.AssertTrue(t, row == table.rows[0], "nothing changed: the row is not formatted again")
}

func BenchmarkTableReadUnchanged(b *testing.B) {
	src, _, _ := pluginColumn(100)
	table := New(Options{Layout: Layout{Shown: []Column{{ID: "Name"}, {ID: "p/x"}}}, RowHeight: 10})
	table.SetSource(src)
	table.Frame(400, 1000)
	b.ReportAllocs()
	for b.Loop() {
		table.read()
	}
}
