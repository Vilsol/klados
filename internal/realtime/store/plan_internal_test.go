package store

import (
	"context"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// A relist replaces a step's run; whatever the replaced run's Sink still
// writes is dropped, although the step itself lives on.
func TestAReplacedRunsSinkIsStale(t *testing.T) {
	l := newLifecycle(t, realtime.DefaultPlan(), Config{})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	var old realtime.Sink
	l.push(realtimetest.FullStep, func(s realtime.Sink) {
		old = s
		s.BeginReplace()
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	st.restartSource()
	realtimetest.Eventually(t, "relisted", func() bool { return l.sources.Started(l.key) == 2 })
	old.Upsert(realtimetest.Obj("late", "ns", "late", "2", 1))
	l.push(realtimetest.FullStep, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("fence", "ns", "fence", "3", 1)) })
	realtimetest.Eventually(t, "fence", func() bool { return st.Get("fence") != nil })
	if st.Get("late") != nil {
		t.Fatal("the replaced run's Sink still committed")
	}
}

// Pending reaching 0 is published with the batch that caused it, not
// coalesced until the committer idles.
func TestPendingReachingZeroIsPublishedAtOnce(t *testing.T) {
	l := newLifecycle(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), Config{})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	l.snapshot(realtimetest.FirstStep, "10", [4]string{"a", "ns", "a", "5"})
	realtimetest.Eventually(t, "pending", func() bool { return st.Status().Details.Pending == 1 })
	realtimetest.Eventually(t, "full step", func() bool { return l.sources.Started(l.key) == 1 })
	l.push(realtimetest.FullStep, func(s realtime.Sink) { s.BeginReplace() })
	// One pass by hand, as the committer runs it: the full entry makes
	// Pending 0, and the status must be on its way before the pass ends.
	var dirty bool
	var details realtime.Details
	done := st.barrier(func(t *tx) {
		rec := &realtime.Record{UID: "a", Namespace: "ns", Name: "a", ResourceVersion: "5", Columns: st.parent.cfg.Projector.Columns(st.key.GVR)}
		t.upsert(st.steps[0], rec)
		t.endPass()
		dirty, details = st.statusDirty.Load(), st.status.Details
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("barrier did not run")
	}
	if dirty || details.Pending != 0 {
		t.Fatalf("Pending reaching 0 left for the idle publish (dirty %t, %+v)", dirty, details)
	}
}
