package engine_test

import (
	"testing"
	"time"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// R7 (section 22.12, decision 19) as built for the drawer: while a
// restarted covering Store lists again, the watch is served by a
// single-object Store; until it answers, the watch says the object is
// loading (exists false under a loading state, which ObjectStore shows as
// syncing over the last known object), never deleted. (List listeners and
// plugin object streams do see the deletes.)
func TestObjectWatchFromTheCoveringStoreSurvivesARestart(t *testing.T) {
	s := newPlanStack(t, pods(60), config.LoadingSettings{}, 0)
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "the full list", func(v *view) bool { return live(v) && v.total == 60 && detailsDone(v) })
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 3, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: s.cluster.Namespace(synthetic.GVRPods, 4), Name: "pod-0000004", IncludeObject: true,
	}}})
	c.waitObject(3, "the pod", func(o *kladosv1.ObjectState) bool { return o.GetExists() })
	c.mu.Lock()
	before := len(c.objectLog[3])
	c.mu.Unlock()
	desc := *s.d.get(synthetic.GVRPods)
	desc.LoadPlan = &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
	s.d.set(synthetic.GVRPods, &desc)
	release := s.g.hold(false)
	s.plans.Refresh(config.LoadingSettings{})
	realtimetest.Eventually(t, "held", func() bool { return s.g.held.Load() == 1 })
	time.Sleep(100 * time.Millisecond)
	release()
	c.wait(1, "the rows by the new plan", func(v *view) bool {
		return live(v) && v.total == 60 && every(v, 60, func(r *kladosv1.Row) bool {
			return r.GetCells()[podStatus].GetState() == kladosv1.CellState_CELL_STATE_UNAVAILABLE
		})
	})
	c.waitObject(3, "the pod again", func(o *kladosv1.ObjectState) bool { return o.GetExists() && o.GetFidelity() == fullFidelity })
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, o := range c.objectLog[3][before:] {
		loading := o.GetState() == kladosv1.SourceState_SOURCE_STATE_SYNCING || o.GetState() == kladosv1.SourceState_SOURCE_STATE_RELISTING ||
			o.GetState() == kladosv1.SourceState_SOURCE_STATE_UNSPECIFIED
		if o.GetExists() && o.GetFidelity() != fullFidelity || !o.GetExists() && !loading {
			t.Fatalf("the drawer showed exists %t, fidelity %v, state %v during the restart", o.GetExists(), o.GetFidelity(), o.GetState())
		}
	}
}
