package engine_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// A sort by a detail column waits in load order for the details and is
// applied once: the rows move in one WindowState, the details end only
// over the sorted order, never over a provisional one.
func TestDeferredDetailSortAppliesOnceBeforeTheDetailsEnd(t *testing.T) {
	for _, sweep := range []string{config.FullSweepAlways, config.FullSweepOnDemand} {
		t.Run(sweep, func(t *testing.T) {
			s := newPlanStack(t, pods(300), metadataFirst(sweep), 0)
			for i, n := range map[int]int{250: 3, 100: 2, 5: 1} {
				for range n {
					testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, i))
				}
			}
			c := s.dial(true, 0)
			q := podsQuery()
			q.Sort = &kladosv1.Sort{ColumnId: "Restarts", Descending: true}
			c.open(1, q, 500)
			c.wait(1, "rows in load order", func(v *view) bool { return live(v) && v.total == 300 && len(v.ids) == 300 && v.provisional })
			c.wait(1, "details", func(v *view) bool { return v.total == 300 && detailsDone(v) && !v.provisional })
			c.mu.Lock()
			defer c.mu.Unlock()
			v := c.views[1]
			testza.AssertEqual(t, 0, v.doneOverPending, "details ended over pending rows")
			testza.AssertEqual(t, 0, v.doneOverProvisional, "details ended over a provisional order")
			testza.AssertEqual(t, 1, v.reorders, "the rows moved other than once")
			testza.AssertEqual(t, []string{"pod-0000250", "pod-0000100", "pod-0000005"}, v.names()[:3])
		})
	}
}
