package engine_test

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// A descriptor plan whose selector the kind cannot select on (a plugin's
// wrong plan): the fake apiserver answers 400 "field label not supported"
// like a real one, the Store falls back to the default plan, and the list
// loads in full. The client never sees the refusal as the list's state.
func TestAPlanTheServerRefusesFallsBackToTheDefaultPlan(t *testing.T) {
	s := newPlanStack(t, pods(40), config.LoadingSettings{}, 0)
	pods := *s.d.get(synthetic.GVRPods)
	pods.LoadPlan = &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{
		{FieldSelector: "type!=gold"},
		{FieldSelector: "type=gold", Fidelity: "metadata"},
	}}
	s.d.set(synthetic.GVRPods, &pods)
	_, err := pods.LoadPlan.Plan()
	testza.AssertNoError(t, err, "a valid plan; only the server can refuse it")

	c := s.dial(true, 0)
	c.open(1, podsQuery(), 100)
	c.wait(1, "every pod, in full", func(v *view) bool {
		return live(v) && every(v, 40, func(r *kladosv1.Row) bool { return !pending(r, podStatus) && cell(r, podStatus) != nil }) &&
			v.last().GetDetailsPending() == 0
	})

	c.mu.Lock()
	states := slices.Clone(c.views[1].states)
	statuses := slices.Clone(c.views[1].statuses)
	c.mu.Unlock()
	for _, st := range states {
		testza.AssertTrue(t, st == kladosv1.SourceState_SOURCE_STATE_SYNCING || st == kladosv1.SourceState_SOURCE_STATE_LIVE,
			"states on the way: %v", states)
	}
	for _, st := range statuses {
		testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_UNSPECIFIED, st.GetDetailsState(), "no details trouble: %v", st)
	}
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_LIVE, states[len(states)-1])

	testza.AssertLen(t, s.plans.Plan(ctxName, synthetic.GVRPods).Steps, 2, "the Store was planned by the refused plan")
	testza.AssertEqual(t, int64(0), s.g.served("pods list metadata").Objects, "no step of the refused plan listed anything")
}
