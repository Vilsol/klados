package engine_test

import (
	"testing"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// A plugin reloads while a list and a drawer with its template cell are
// open. What the client gets between the unload and the load has no such
// cell; the set then is the earlier one again, so the Records are current
// with no new version, and the client must still get the rows and the object
// again.
func TestRowsAndObjectsSentDuringAPluginReloadRecover(t *testing.T) {
	reg, _ := builtins(t)
	pl := &fakePlugin{reg: reg}
	const column = "p/image"
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 200, synthetic.GVRNodes: 3}, Namespaces: 1, History: 1024})
	s := newStackWith(t, c.Connector(), stackOptions{descriptor: pl.descriptor})
	s.cluster = c
	load := func(name string, exprs ...string) {
		pl.load(name, exprs...)
		if len(exprs) > 0 {
			// A column of the plugin: unlike a cel: cell, the watch below
			// cannot bring it back by requiring it.
			pl.mu.Lock()
			pl.cells = append(pl.cells, resource.Column{ID: column, Name: "Image", Expr: "spec.containers[0].image"})
			pl.mu.Unlock()
		}
		s.eng.Projector.Invalidate(synthetic.GVRPods)
	}
	load("p#1", imageTag)

	cl := s.dial(true, 0)
	q := podsQuery()
	q.ColumnIds = []string{"Name", realtime.CELCellID(imageTag)}
	cl.open(1, q, 10)
	hasValue := func(c *kladosv1.Cell) bool { return c.GetS() != "" }
	count := func(v *view) (with int) {
		for _, id := range v.ids {
			if r := v.rows[id]; r != nil && hasValue(r.GetCells()[1]) {
				with++
			}
		}
		return with
	}
	cl.wait(1, "first window with the cell", func(v *view) bool { return live(v) && len(v.ids) == 10 && count(v) == 10 })

	load("p#2")
	cl.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 1, Window: &kladosv1.Window{Offset: 5, Limit: 10}}}})
	// Rows held from before keep what they show; the others lack the cell.
	cl.wait(1, "scrolled", func(v *view) bool { return v.offset == 5 && len(v.ids) == 10 && count(v) == 5 })
	cl.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 2, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: c.Namespace(synthetic.GVRPods, 4), Name: "pod-0000004", CellIds: []string{column},
	}}})
	var version uint64
	cl.waitObject(2, "the object without the cell", func(o *kladosv1.ObjectState) bool {
		version = o.GetVersion()
		return o.GetExists() && !hasValue(o.GetCells()[0])
	})

	load("p#3", imageTag)
	cl.wait(1, "every row with the cell again", func(v *view) bool { return len(v.ids) == 10 && count(v) == 10 })
	cl.waitObject(2, "the object with the cell again", func(o *kladosv1.ObjectState) bool { return hasValue(o.GetCells()[0]) })
	realtimetest.Eventually(t, "live", func() bool { cl.mu.Lock(); defer cl.mu.Unlock(); return live(cl.views[1]) })
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if v := cl.objects[2].GetVersion(); v != version {
		t.Fatalf("version %d after %d: the reload computed something, so the case was not tested", v, version)
	}
}

// The same for a cell whose settled content is a state: an expression that
// fails for the object.
func TestRowsWithAnErrorCellRecoverAfterAPluginReload(t *testing.T) {
	const failing = `int(self.metadata.name) > 0 ? "a" : "b"`
	reg, _ := builtins(t)
	pl := &fakePlugin{reg: reg}
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 200, synthetic.GVRNodes: 3}, Namespaces: 1, History: 1024})
	s := newStackWith(t, c.Connector(), stackOptions{descriptor: pl.descriptor})
	s.cluster = c
	load := func(name string, exprs ...string) {
		pl.load(name, exprs...)
		s.eng.Projector.Invalidate(synthetic.GVRPods)
	}
	cells := func(v *view, state kladosv1.CellState) (n int) {
		for _, id := range v.ids {
			if r := v.rows[id]; r != nil && r.GetCells()[1].GetState() == state {
				n++
			}
		}
		return n
	}
	load("p#1", failing)
	cl := s.dial(true, 0)
	q := podsQuery()
	q.ColumnIds = []string{"Name", realtime.CELCellID(failing)}
	cl.open(1, q, 10)
	cl.wait(1, "first window, every cell an error", func(v *view) bool {
		return live(v) && len(v.ids) == 10 && cells(v, kladosv1.CellState_CELL_STATE_ERROR) == 10
	})
	load("p#2")
	cl.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 1, Window: &kladosv1.Window{Offset: 5, Limit: 10}}}})
	cl.wait(1, "scrolled", func(v *view) bool {
		return v.offset == 5 && len(v.ids) == 10 && cells(v, kladosv1.CellState_CELL_STATE_UNAVAILABLE) == 5
	})
	load("p#3", failing)
	cl.wait(1, "every cell an error again", func(v *view) bool { return cells(v, kladosv1.CellState_CELL_STATE_ERROR) == 10 })
}
