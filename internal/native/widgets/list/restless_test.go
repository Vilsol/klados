package list

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	core "github.com/Vilsol/klados/internal/ui/list"
)

// Whoever minimizes a window that is sorted by CPU has klados ask no more: the
// question waits until somebody read what the last one brought.
func TestRestless_ReadsNothingUnseen(t *testing.T) {
	layout := core.Layout{Shown: []core.Column{{ID: core.NameID, Title: "Name"}, {ID: "n", Title: "CPU", Restless: true}}, Sort: realtime.Sort{ColumnID: "n", Descending: true}}
	r := newRig(t, 600, 400, core.Options{Layout: layout})
	view := realtimetest.NewView()
	news := func(uid string) int64 {
		view.Set(realtimetest.Rec(uid, uid, 1, 1))
		r.l.Changed(r.w)
		return view.WindowCalls()
	}
	r.l.T.SetSource(view)
	news("a")
	r.until("the row", func() bool { return len(r.names()) == 1 })
	gui.DispatchWindowOccluded(r.w, true)
	before := view.WindowCalls()
	testza.AssertEqual(t, before, news("b"))
	gui.DispatchWindowOccluded(r.w, false)
	news("c")
	r.until("the last news", func() bool { return view.WindowCalls() > before && r.l.T.Row("c") != nil })
}
