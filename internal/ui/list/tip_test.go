package list

import (
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// A cell says more to who points at it, and a row to who hears it.
func TestTip(t *testing.T) {
	cols := []Column{{ID: NameID}, {ID: "Status", Title: "Status", Type: resource.RenderBadge}, {ID: "Containers", Title: "Containers", Type: resource.RenderContainers}, {ID: "Controlled By", Title: "Controlled By", Type: resource.RenderControlledBy}, {ID: "Age", Type: resource.RenderAge}}
	set := realtime.NewColumnSet(1, []string{NameID, NameID + ":health", "Status", "Containers", "Controlled By", "Age"})
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.Local)
	json := func(s string) realtime.Cell { return realtime.JSONCell([]byte(s)) }
	rec := func(name string, metadata bool, cells ...realtime.Cell) *realtime.Record {
		return &realtime.Record{UID: name, Name: name, Columns: set, MetadataOnly: metadata, Cells: append([]realtime.Cell{realtime.StringCell(name)}, cells...)}
	}
	pending, failed, none := realtime.StateCell(realtime.CellPending), realtime.StateCell(realtime.CellError), realtime.StateCell(realtime.CellUnavailable)
	view := realtimetest.NewView()
	view.Set(
		rec("a-long-name", false, json(`{"level":"unhealthy","reason":"app crashes"}`), realtime.StringCell("Running"),
			json(`{"containers":[{"name":"app","state":"crashloop","message":"CrashLoopBackOff (exit 1)\nStarted at: noon","restarts":3},{"name":"side","state":"healthy","restarts":0}]}`),
			json(`{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"web-1"}`), realtime.TimeCell(at)),
		rec("computed", false, realtime.Cell{}, pending, failed, none, realtime.Cell{}),
		rec("metadata", true, realtime.Cell{}, pending, pending, json("null"), realtime.Cell{}),
	)
	table := New(Options{Layout: Layout{Shown: cols}, RowHeight: 20})
	table.SetSource(view)
	table.Frame(400, 200)
	tips := func(row int) []string {
		out := make([]string, len(cols))
		for i := range cols {
			out[i] = table.Tip(row, i)
		}
		return out
	}
	testza.AssertEqual(t, "app crashes", table.Tip(0, 0))
	table.at(0).Cells[0].Fit(5, func(s string) float32 { return float32(len(s)) })
	testza.AssertEqual(t, []string{"a-long-name\napp crashes", "", "app: CrashLoopBackOff (exit 1), restarted ×3\n    Started at: noon\nside: healthy", "ReplicaSet/web-1", at.Format("Mon 2 Jan 2006, 15:04:05 MST")}, tips(0))
	testza.AssertEqual(t, []string{"", "Computing…", "Evaluation failed", "Not available", ""}, tips(1))
	testza.AssertEqual(t, []string{"", "Loading details…", "Loading details…", "", ""}, tips(2))
	testza.AssertEqual(t, "", table.Tip(3, 0))
	testza.AssertEqual(t, "", table.Tip(0, 9))

	testza.AssertEqual(t, "a-long-name, Status Running, Containers app CrashLoopBackOff (exit 1), restarted ×3, side healthy, Controlled By ReplicaSet", table.at(0).Label)
	testza.AssertTrue(t, strings.HasPrefix(table.at(1).Label, "computed, Containers evaluation failed"), table.at(1).Label)

	o, ok := table.Owner("a-long-name")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, Owner{"apps/v1", "ReplicaSet", "web-1"}, o)
	_, ok = table.Owner("metadata")
	testza.AssertFalse(t, ok)
}
