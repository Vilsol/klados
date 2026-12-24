package panel

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// fieldsOf is what the overview of a panel's only block says.
func fieldsOf(t *testing.T, s realtime.PanelState) map[string]string {
	t.Helper()
	var m struct {
		Blocks []struct {
			Items []struct {
				Label, Plugin string
				Value         struct{ T, Text, At, State string }
			}
		}
	}
	testza.AssertNoError(t, json.Unmarshal(s.Model, &m), string(s.Model)+s.Message)
	out := map[string]string{}
	for _, i := range m.Blocks[0].Items {
		out[i.Label+i.Plugin] = i.Value.T + " " + i.Value.Text + i.Value.At + i.Value.State
	}
	return out
}

// The overview fields are cells of the object's Record: they change without the
// object, and with what plugins add to the kind.
func TestOverviewFields(t *testing.T) {
	scene(t, map[string]string{"t": "blocks: [{overview: {}}]\n"}, func(t *testing.T, w *world) {
		w.fields = []resource.OverviewField{{Label: "Status", Expr: "status.statusDisplay", RenderType: resource.RenderBadge}, {Label: "Restarts", Expr: "status.restartCount", Plugin: "slow"}}
		var set *realtime.ColumnSet
		put := func(cells ...realtime.Cell) {
			set = realtime.NewColumnSet(realtime.NextVersion(), fieldCells(w.overview()))
			rec := &realtime.Record{UID: "u1", Namespace: "shop", Name: "web", Version: realtime.NextVersion(), Columns: set, Cells: cells,
				Object: realtime.Plain([]byte(`{"metadata": {"name": "web", "namespace": "shop", "uid": "u1"}}`))}
			w.set(pod("web"), rec, realtime.StateLive, "")
		}
		put(realtime.StringCell("Running"), realtime.IntCell(1234))
		win := w.open(tab("t", "web"))
		synctest.Wait()
		testza.AssertEqual(t, map[string]string{"Status": "badge Running", "Restartsslow": "text 1,234"}, fieldsOf(t, win.Current()))

		time.Sleep(Interval)
		put(realtime.StringCell("Error"), realtime.StateCell(realtime.CellPending))
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, map[string]string{"Status": "badge Error", "Restartsslow": "text pending"}, fieldsOf(t, win.Current()))

		// klados' own come with the object, so nothing is drawn without them.
		was := win.Current().Model
		put(realtime.StateCell(realtime.CellPending), realtime.IntCell(1))
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, realtime.PanelLoading, win.Current().Status)
		testza.AssertEqual(t, was, win.Current().Model)

		w.locked(func() { w.fields = []resource.OverviewField{{Label: "Team", Plugin: "teams"}} })
		put(realtime.StringCell("shop"))
		w.columnSubs.tell()
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, map[string]string{"Teamteams": "text shop"}, fieldsOf(t, win.Current()))
		win.Close()
	})
}
