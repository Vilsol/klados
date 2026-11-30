package engine_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// Faults no single load-plan task could see: where Session, View, Store,
// Objects, export and settings meet.

func doneOverPending(c *client, id uint32) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.views[id].doneOverPending
}

// The end of details reaches the client only after the rows it vouches
// for, whatever ends them: the full sweep, retirement, a demand.
func TestDetailsEndNeverAheadOfTheirRows(t *testing.T) {
	for _, sweep := range []string{config.FullSweepAlways, config.FullSweepOnDemand} {
		t.Run(sweep, func(t *testing.T) {
			s := newPlanStack(t, pods(300), metadataFirst(sweep), 0)
			c := s.dial(true, 0)
			c.open(1, podsQuery(), 500)
			if sweep == config.FullSweepOnDemand {
				c.wait(1, "on demand", func(v *view) bool { return live(v) && v.last().GetDetailsOnDemand() })
				loadDetails(c, 1)
			}
			c.wait(1, "details", func(v *view) bool { return v.total == 300 && detailsDone(v) })
			testza.AssertEqual(t, 0, doneOverPending(c, 1), "rows still pending when the details ended")
		})
	}
}

// A client that reconnects while details load gets the details' progress
// and their end on the View it finds warm.
func TestReconnectWhileDetailsLoad(t *testing.T) {
	s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAlways), 0)
	release := s.g.hold(true)
	defer release()
	first := s.dial(true, 0)
	q := podsQuery()
	q.Sort = &kladosv1.Sort{ColumnId: "Status"}
	first.open(1, q, 500)
	first.wait(1, "rows, details pending", func(v *view) bool { return live(v) && v.total == 60 && v.last().GetDetailsPending() == 60 })
	first.close()

	again := s.dial(true, 0)
	again.open(1, q, 500)
	again.wait(1, "rows, details pending, in load order", func(v *view) bool {
		st := v.last()
		return live(v) && v.total == 60 && st.GetDetailsPending() == 60 && every(v, 60, func(r *kladosv1.Row) bool { return pending(r, podStatus) })
	})
	release()
	again.wait(1, "details", func(v *view) bool { return v.total == 60 && detailsDone(v) })
	testza.AssertEqual(t, 0, doneOverPending(again, 1))
}

// Settings changed while the metadata sweep is still loading: a change to
// always is an upgrade the Store remembers; a change to on demand applies
// only to Stores started afterwards.
func TestSettingsChangeDuringTheFirstLoad(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{config.FullSweepOnDemand, config.FullSweepAlways},
		{config.FullSweepAlways, config.FullSweepOnDemand},
	} {
		t.Run(tc.from+" to "+tc.to, func(t *testing.T) {
			s := newPlanStack(t, pods(60), metadataFirst(tc.from), 0)
			release := s.g.hold(false)
			defer release()
			c := s.dial(true, 0)
			c.open(1, podsQuery(), 500)
			realtimetest.Eventually(t, "the metadata list held", func() bool { return s.g.held.Load() == 1 })
			s.plans.Refresh(metadataFirst(tc.to))
			release()
			c.wait(1, "details without demand", func(v *view) bool { return v.total == 60 && detailsDone(v) })
			testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests)
			testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
		})
	}
	t.Run("a step change", func(t *testing.T) {
		s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAlways), 0)
		release := s.g.hold(false)
		defer release()
		c := s.dial(true, 0)
		c.open(1, podsQuery(), 500)
		realtimetest.Eventually(t, "the metadata list held", func() bool { return s.g.held.Load() == 1 })
		desc := *s.d.get(synthetic.GVRPods)
		desc.LoadPlan = &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
		s.d.set(synthetic.GVRPods, &desc)
		s.plans.Refresh(metadataFirst(config.FullSweepAlways))
		release()
		c.wait(1, "the rows by the new plan", func(v *view) bool {
			return live(v) && v.total == 60 && every(v, 60, func(r *kladosv1.Row) bool {
				return r.GetCells()[podStatus].GetState() == kladosv1.CellState_CELL_STATE_UNAVAILABLE
			}) && v.last().GetDetailsPending() == 0
		})
		testza.AssertEqual(t, int64(0), s.g.served("pods list full").Requests)
	})
}

// An export waits for the details it demands, not for details that will
// never come, and not past them.
func TestExportWaitsForDetails(t *testing.T) {
	t.Run("Helm release Secrets are final metadata", func(t *testing.T) {
		cfg := synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 30}, Namespaces: 2, HelmSecrets: 20, HelmPayloadBytes: 1024}
		s := newPlanStack(t, cfg, metadataFirst(config.FullSweepAlways), 0)
		done := make(chan [2]string, 1)
		go func() {
			code, partial := export(t, s.stack, &kladosv1.ViewQuery{Context: ctxName, Gvr: synthetic.GVRSecrets})
			done <- [2]string{http.StatusText(code), partial}
		}()
		select {
		case got := <-done:
			testza.AssertEqual(t, [2]string{"OK", "20"}, got)
		case <-time.After(10 * time.Second):
			t.Fatal("the export never finished")
		}
		var payload int64
		for _, st := range s.g.Stats() {
			payload += st.PayloadBytes
		}
		testza.AssertEqual(t, int64(0), payload, "an export downloaded Helm payloads")
	})
	t.Run("the full sweep", func(t *testing.T) {
		s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepAlways), 0)
		release := s.g.hold(true)
		defer release()
		done := make(chan [2]string, 1)
		go func() {
			code, partial := export(t, s.stack, podsQuery(s.cluster.Namespace(synthetic.GVRPods, 0)))
			done <- [2]string{http.StatusText(code), partial}
		}()
		realtimetest.Eventually(t, "the full list held", func() bool { return s.g.held.Load() >= 1 })
		select {
		case got := <-done:
			t.Fatalf("the export finished before the details: %v", got)
		case <-time.After(200 * time.Millisecond):
		}
		release()
		select {
		case got := <-done:
			testza.AssertEqual(t, [2]string{"OK", "0"}, got)
		case <-time.After(10 * time.Second):
			t.Fatal("the export never finished")
		}
	})
}

// The drawer of a metadata row is served by a single-object Store; a
// restart of the covering Store must not show the object as deleted.
func TestObjectWatchOnAMetadataRecordWhileItsStoreRestarts(t *testing.T) {
	s, c := onDemandStack(t)
	ns := s.cluster.Namespace(synthetic.GVRPods, 4)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 3, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: ns, Name: "pod-0000004", IncludeObject: true, CellIds: []string{"Status"},
	}}})
	c.waitObject(3, "the whole pod", func(o *kladosv1.ObjectState) bool {
		return o.GetExists() && o.GetFidelity() == kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL
	})
	c.mu.Lock()
	before := len(c.objectLog[3])
	c.mu.Unlock()
	desc := *s.d.get(synthetic.GVRPods)
	desc.LoadPlan = &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
	s.d.set(synthetic.GVRPods, &desc)
	s.plans.Refresh(metadataFirst(config.FullSweepOnDemand))
	c.wait(1, "the rows by the new plan", func(v *view) bool {
		return live(v) && v.total == 60 && every(v, 60, func(r *kladosv1.Row) bool {
			return r.GetCells()[podStatus].GetState() == kladosv1.CellState_CELL_STATE_UNAVAILABLE
		})
	})
	time.Sleep(100 * time.Millisecond)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, o := range c.objectLog[3][before:] {
		if !o.GetExists() || o.GetFidelity() != kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL {
			t.Fatalf("the drawer showed exists %t, fidelity %v during the restart", o.GetExists(), o.GetFidelity())
		}
	}
}
