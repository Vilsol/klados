package engine_test

import (
	"testing"
	"time"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// S1. A plugin reloads while a list with its template cell is open. Rows the
// client gets between the unload and the load carry the cell as unavailable;
// the set then returns to the earlier one, the Records are current again
// without a new version, and the Session never sends those rows again.
func TestReviewRowsSentDuringAPluginReloadRecover(t *testing.T) {
	reg, _ := builtins(t)
	pl := &fakePlugin{reg: reg}
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 200, synthetic.GVRNodes: 3}, Namespaces: 1, History: 1024})
	s := newStackWith(t, c.Connector(), stackOptions{descriptor: pl.descriptor})
	s.cluster = c
	pl.load("p#1", imageTag)
	s.eng.Projector.Invalidate(synthetic.GVRPods)

	cl := s.dial(true, 0)
	q := podsQuery()
	q.ColumnIds = []string{"Name", realtime.CELCellID(imageTag)}
	cl.open(1, q, 10)
	value := func(r *kladosv1.Row) bool { return r != nil && r.GetCells()[1].GetS() != "" }
	all := func(v *view) bool {
		for _, id := range v.ids {
			if !value(v.rows[id]) {
				return false
			}
		}
		return len(v.ids) == 10
	}
	cl.wait(1, "first window with the cell", func(v *view) bool { return live(v) && all(v) })

	pl.load("p#2") // unload
	s.eng.Projector.Invalidate(synthetic.GVRPods)
	cl.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 1, Window: &kladosv1.Window{Offset: 50, Limit: 10}}}})
	cl.wait(1, "scrolled", func(v *view) bool { return v.offset == 50 && len(v.ids) == 10 })
	pl.load("p#3", imageTag) // the same templates again
	s.eng.Projector.Invalidate(synthetic.GVRPods)

	deadline := time.Now().Add(5 * time.Second)
	for {
		cl.mu.Lock()
		v := cl.views[1]
		ok, bad := all(v), 0
		var cell *kladosv1.Cell
		for _, id := range v.ids {
			if !value(v.rows[id]) {
				bad++
				cell = v.rows[id].GetCells()[1]
			}
		}
		state := v.state
		cl.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("5 s after the reload %d of 10 visible rows still show the cell as %v, view state %v", bad, cell, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var _ = resource.Column{}
