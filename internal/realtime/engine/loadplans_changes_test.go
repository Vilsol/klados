package engine_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// deletes counts the deletes a listener of st receives from now on.
func deletes(t *testing.T, st realtime.Store) func() int {
	rec := realtimetest.NewRecorder(t)
	_, cancel := st.Subscribe(rec)
	t.Cleanup(cancel)
	return func() int {
		n := 0
		for _, ch := range rec.Changes() {
			if ch.New == nil {
				n++
			}
		}
		return n
	}
}

func loadDetails(c *client, id uint32) {
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_LoadDetails{LoadDetails: &kladosv1.LoadDetails{ViewId: id}}})
}

// A settings change reaches a warm Store as an Upgrade: the full sweep
// starts beside the metadata watch, no row goes away, nothing relists.
func TestSettingsChangeUpgradesAWarmStore(t *testing.T) {
	s, c := onDemandStack(t)
	deleted := deletes(t, s.podStore())
	s.plans.Refresh(metadataFirst(config.FullSweepAlways))
	c.wait(1, "details after the settings change", func(v *view) bool { return v.total == 60 && detailsDone(v) })
	testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests, "the first sweep listed again")
	testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
	testza.AssertEqual(t, 0, deleted(), "rows went away")
}

// A change of a warm Store's steps restarts it: every row is deleted for
// its listeners and listed again by the new plan (section 22.12, decision
// 19).
func TestDescriptorStepChangeRestartsAWarmStore(t *testing.T) {
	s := newPlanStack(t, pods(60), config.LoadingSettings{}, 0)
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "the full list", func(v *view) bool { return live(v) && v.total == 60 && detailsDone(v) })
	deleted := deletes(t, s.podStore())

	desc := *s.d.get(synthetic.GVRPods)
	desc.LoadPlan = &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
	s.d.set(synthetic.GVRPods, &desc)
	s.plans.Refresh(config.LoadingSettings{})
	c.wait(1, "the rows again, as metadata", func(v *view) bool {
		return live(v) && v.total == 60 && every(v, 60, func(r *kladosv1.Row) bool {
			return r.GetCells()[podStatus].GetState() == kladosv1.CellState_CELL_STATE_UNAVAILABLE && cell(r, 0) == r.GetName()
		})
	})
	testza.AssertEqual(t, 60, deleted(), "a restart deletes every row for listeners")
	testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests)
	testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
}

// A 410 of the metadata sweep's watch while the full sweep loads: its
// relist reconciles a delete no watch saw, the full sweep lists the
// current state, the details complete over the right rows.
func TestRelistOfOneStepDuringTheFullSweep(t *testing.T) {
	s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAlways), 0)
	release := s.g.hold(true)
	defer release()
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "rows, details pending", func(v *view) bool { return live(v) && v.total == 60 && v.last().GetDetailsPending() == 60 })
	realtimetest.Eventually(t, "the full list held", func() bool { return s.g.held.Load() == 1 })

	testza.AssertNoError(t, s.cluster.DeleteUnseen(synthetic.GVRPods, 5))
	s.cluster.Compact()
	testza.AssertNoError(t, s.cluster.Create(synthetic.GVRPods, 60))
	c.wait(1, "the relist", func(v *view) bool {
		r := v.row("pod-0000060")
		return v.total == 60 && v.row("pod-0000005") == nil && r != nil && pending(r, podStatus)
	})
	testza.AssertEqual(t, int64(2), s.g.served("pods list metadata").Requests)
	release()
	c.wait(1, "details over the current rows", func(v *view) bool {
		return v.total == 60 && v.row("pod-0000005") == nil && v.row("pod-0000060") != nil && detailsDone(v)
	})
	realtimetest.Eventually(t, "retired", func() bool { return s.podStore().Status().Details == realtime.Details{} })
	testza.AssertNil(t, s.podStore().Get(s.cluster.UID(synthetic.GVRPods, 5)))
}

// An API server that ignores metadata requests (partial=false): the
// metadata sweep still yields metadata Records, cut down from the full
// objects.
func TestMetadataSweepOfAServerThatIgnoresMetadataRequests(t *testing.T) {
	cfg := pods(60)
	cfg.IgnoreMetadata = true
	s := newPlanStack(t, cfg, metadataFirst(config.FullSweepOnDemand), 0)
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "rows as metadata", func(v *view) bool {
		return live(v) && v.total == 60 && v.last().GetDetailsOnDemand() && every(v, 60, func(r *kladosv1.Row) bool { return pending(r, podStatus) })
	})
	r := s.podStore().Get(s.cluster.UID(synthetic.GVRPods, 2))
	testza.AssertTrue(t, r.MetadataOnly)
	var obj map[string]any
	testza.AssertNoError(t, json.Unmarshal(r.Object.JSON(), &obj))
	testza.AssertNil(t, obj["spec"], "a metadata Record holding the full object")
	testza.AssertNil(t, obj["status"])
	testza.AssertEqual(t, "Pod", obj["kind"])
	testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests)

	loadDetails(c, 1)
	c.wait(1, "details", func(v *view) bool { return v.total == 60 && detailsDone(v) })
}

// A full sweep that keeps failing under a live metadata sweep reaches the
// client as details trouble, and clears when the list succeeds.
func TestFailingFullStepReachesTheClientAsDetailsTrouble(t *testing.T) {
	s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAlways), 0)
	s.g.setFailFull(true)
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "details trouble", func(v *view) bool {
		st := v.last()
		return live(v) && v.total == 60 && st.GetDetailsPending() == 60 && st.GetDetailsState() == kladosv1.SourceState_SOURCE_STATE_ERROR && st.GetDetailsMessage() != ""
	})
	s.g.setFailFull(false)
	c.wait(1, "details", func(v *view) bool {
		return v.total == 60 && detailsDone(v) && v.last().GetDetailsState() == kladosv1.SourceState_SOURCE_STATE_UNSPECIFIED
	})
}

// auto: the full sweep runs at or below the limit, waits for demand above.
func TestAutoFullSweepOnBothSidesOfItsLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    int
		onDemand bool
	}{{"at the limit", 60, false}, {"above", 59, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAuto), tc.limit)
			c := s.dial(true, 0)
			c.open(1, podsQuery(), 500)
			if tc.onDemand {
				c.wait(1, "on demand", func(v *view) bool { return live(v) && v.total == 60 && v.last().GetDetailsOnDemand() })
				realtimetest.Never(t, "a full list", 100*time.Millisecond, func() bool { return s.g.served("pods list full").Requests > 0 })
				loadDetails(c, 1)
			}
			c.wait(1, "details", func(v *view) bool { return v.total == 60 && detailsDone(v) })
			testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
		})
	}
}
