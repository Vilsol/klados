package engine_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// The drawer of a metadata row while demand upgrades its covering Store:
// once whole, it stays whole and present.
func TestObjectWatchOnAMetadataRecordWhileItsStoreUpgrades(t *testing.T) {
	s, c := onDemandStack(t)
	ns := s.cluster.Namespace(synthetic.GVRPods, 4)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 3, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: ns, Name: "pod-0000004", IncludeObject: true, CellIds: []string{"Restarts"},
	}}})
	c.waitObject(3, "the whole pod", func(o *kladosv1.ObjectState) bool {
		return o.GetExists() && o.GetFidelity() == kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL
	})
	c.mu.Lock()
	before := len(c.objectLog[3])
	c.mu.Unlock()
	loadDetails(c, 1)
	c.wait(1, "details", func(v *view) bool { return v.total == 60 && detailsDone(v) })
	realtimetest.Eventually(t, "only the covering Store", func() bool { return s.eng.Cache.Stats().Stores == 1 })
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 4))
	c.waitObject(3, "the change", func(o *kladosv1.ObjectState) bool { return o.GetCells()[0].GetI() == 1 })
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, o := range c.objectLog[3][before:] {
		if !o.GetExists() || o.GetFidelity() != kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL {
			t.Fatalf("the drawer showed exists %t, fidelity %v during the upgrade", o.GetExists(), o.GetFidelity())
		}
	}
}

// A budget the single sweep fits but the two sweeps' overlap does not: the
// Store gives up its objects rather than its rows, and loads its details.
func TestBudgetWithTwoSweepsOverlapping(t *testing.T) {
	plain := newPlanStack(t, pods(300), config.LoadingSettings{}, 0)
	pc := plain.dial(true, 0)
	pc.open(1, podsQuery(), 500)
	pc.wait(1, "one full sweep", func(v *view) bool { return live(v) && v.total == 300 && detailsDone(v) })
	single := plain.eng.Cache.Stats().Bytes

	s := newPlanStackWith(t, pods(300), metadataFirst(config.FullSweepAlways), stackOptions{budget: single + single/4})
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "details within the budget", func(v *view) bool { return v.total == 300 && detailsDone(v) })
	st := s.eng.Cache.Stats()
	testza.AssertEqual(t, 0, st.TooLarge, "%+v", st)
	t.Logf("single sweep %d bytes; with metadata first: %+v", single, st)

	// A budget only the metadata sweep fits whole: the two sweeps hold no
	// more than one, so the Store is not left loading and not refused for the
	// overlap. It ends as it does without a plan (rows-only at this budget), or
	// with its objects, if the second sweep packs them small enough: how small
	// depends on which worker gets which.
	plainSmall := newPlanStackWith(t, pods(300), config.LoadingSettings{}, stackOptions{budget: single * 5 / 6})
	pp := plainSmall.dial(true, 0)
	pp.open(1, podsQuery(), 500)
	pp.wait(1, "rows-only without a plan", func(v *view) bool { return live(v) && v.total == 300 && plainSmall.eng.Cache.Stats().RowsOnly == 1 })
	small := newPlanStackWith(t, pods(300), metadataFirst(config.FullSweepAlways), stackOptions{budget: single * 5 / 6})
	sc := small.dial(true, 0)
	sc.open(1, podsQuery(), 500)
	sc.wait(1, "details within the small budget with metadata first", func(v *view) bool {
		st := small.eng.Cache.Stats()
		return live(v) && v.total == 300 && detailsDone(v) && st.Bytes <= st.Budget
	})
	testza.AssertEqual(t, 0, small.eng.Cache.Stats().TooLarge)
	t.Logf("budget %d: without a plan %+v, metadata first %+v", single*5/6, plainSmall.eng.Cache.Stats(), small.eng.Cache.Stats())
}
