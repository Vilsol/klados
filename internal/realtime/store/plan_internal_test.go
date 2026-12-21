package store

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"testing/synctest"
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
	case <-time.After(30 * time.Second):
		t.Fatal("barrier did not run")
	}
	if dirty || details.Pending != 0 {
		t.Fatalf("Pending reaching 0 left for the idle publish (dirty %t, %+v)", dirty, details)
	}
}

// Retirement frees the first sweep's memory and kicks the budget, so a Store
// the overlap made rows-only gets its objects back when they fit.
func TestRetirementKicksTheBudget(t *testing.T) {
	l := newLifecycle(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), Config{})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	l.snapshot(realtimetest.FirstStep, "10", [4]string{"a", "ns", "a", "5"})
	realtimetest.Eventually(t, "full step", func() bool { return l.sources.Started(l.key) == 1 })
	l.push(realtimetest.FullStep, func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.Obj("a", "ns", "a", "5", 1))
	})
	realtimetest.Eventually(t, "upgraded", func() bool { r := st.Get("a"); return r != nil && !r.MetadataOnly })
	st.wait(st.dropObjects())
	l.push(realtimetest.FullStep, func(s realtime.Sink) {
		s.EndReplace("11")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "objects back after retirement", func() bool { return !st.RowsOnly() })
}

// Once the first sweep retired and a single step is left, the Store returns
// to single mode: no second index of its entries in steady state.
func TestAOneStepPlanReturnsToSingleModeAfterRetirement(t *testing.T) {
	l := newLifecycle(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), Config{})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	l.snapshot(realtimetest.FirstStep, "10", [4]string{"a", "ns", "a", "5"}, [4]string{"b", "ns", "b", "5"})
	realtimetest.Eventually(t, "full step", func() bool { return l.sources.Started(l.key) == 1 })
	l.snapshot(realtimetest.FullStep, "11", [4]string{"a", "ns", "a", "5"}, [4]string{"b", "ns", "b", "5"})
	single := func() bool {
		st.mu.RLock()
		defer st.mu.RUnlock()
		return !st.multi && st.steps[0].entries == nil && st.tombs == nil
	}
	realtimetest.Eventually(t, "single mode", single)
	before := st.Bytes()
	// It goes on as a single-step Store: updates, deletes, relists.
	l.push(realtimetest.FullStep, func(s realtime.Sink) {
		s.Upsert(realtimetest.Obj("a", "ns", "a", "6", 2))
		s.Delete("b", "7")
	})
	realtimetest.Eventually(t, "a updated, b deleted", func() bool {
		r := st.Get("a")
		return r != nil && r.ResourceVersion == "6" && st.Get("b") == nil
	})
	l.snapshot(realtimetest.FullStep, "12", [4]string{"a", "ns", "a", "6"}, [4]string{"c", "ns", "c", "8"})
	realtimetest.Eventually(t, "relisted", func() bool { return st.Get("c") != nil && st.Len() == 2 })
	if b := st.Bytes(); b <= 0 || b > 2*before {
		t.Fatalf("bytes %d after the switch (before %d)", b, before)
	}
}

// A tombstone timer that already fired, its barrier queued, must not drop
// the timer armed after it (a restart re-arming meanwhile).
func TestAFiredTombTimerKeepsItsSuccessor(t *testing.T) {
	l := newLifecycle(t, realtimetest.SecretsPlan(false, realtime.FullSweepAlways), Config{})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	var successor *time.Timer
	done := st.barrier(func(*tx) {
		st.armTombTimer(time.Millisecond)
		// The committer is busy while the timer fires and queues its
		// barrier; then a restart re-arms.
		time.Sleep(50 * time.Millisecond)
		st.tombTimer.Stop()
		st.armTombTimer(time.Hour)
		successor = st.tombTimer
	})
	<-done
	// The fired timer's barrier runs after this one.
	<-st.barrier(func(*tx) {})
	st.mu.RLock()
	defer st.mu.RUnlock()
	if st.tombTimer != successor {
		t.Fatal("the fired timer's barrier dropped the timer armed after it")
	}
	successor.Stop()
}

// A tombstone that is not yet expired when the timer prunes, but is by the
// time it re-arms, must still get a timer (or be pruned): the clock moves
// on between the two, which the injected clock makes certain here.
func TestATombstoneExpiringWhileTheTimerFiresIsNotLost(t *testing.T) {
	l := newLifecycle(t, realtimetest.SecretsPlan(false, realtime.FullSweepAlways), Config{RetireTimeout: time.Hour})
	defer l.closeAndCount()
	acquired, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := acquired.(*Store)
	t0 := time.Now()
	reads := []time.Time{t0.Add(time.Hour - time.Millisecond), t0.Add(time.Hour + time.Millisecond)}
	var armed, left bool
	<-st.barrier(func(t *tx) {
		// One tombstone recorded at t0 that no running step has passed (both
		// steps' watermarks are 0, no list open).
		st.tombs["u"] = tombstone{rv: 10, at: t0}
		st.now = func() time.Time {
			r := reads[0]
			if len(reads) > 1 {
				reads = reads[1:]
			}
			return r
		}
		t.tombTimerFired(st.tombGen)
		armed, left = st.tombTimer != nil, len(st.tombs) > 0
		if st.tombTimer != nil {
			st.tombTimer.Stop()
		}
		st.now = time.Now
	})
	if left && !armed {
		t.Fatal("a tombstone left with no timer to expire it")
	}
}

// With the Secrets plan a quiet Helm step never passes the non-Helm step's
// deletes; their tombstones still go once RetireTimeout has passed, so they
// stay bounded without bookmarks.
func TestTombstonesOfAQuietStepExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLifecycle(t, realtimetest.SecretsPlan(false, realtime.FullSweepAlways), Config{RetireTimeout: 300 * time.Millisecond})
		defer l.closeAndCount()
		acquired, release, err := l.stores.Acquire(context.Background(), l.key)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		st := acquired.(*Store)
		l.snapshot(realtimetest.HelmRef, "100")
		l.snapshot(realtimetest.NonHelmRef, "100")
		l.push(realtimetest.NonHelmRef, func(s realtime.Sink) {
			for i := range 500 {
				uid := fmt.Sprintf("tok-%d", i)
				s.Upsert(realtimetest.TypedObj(uid, "ns", uid, strconv.Itoa(101+2*i), "Opaque", 1, realtime.FidelityFull))
				s.Delete(uid, strconv.Itoa(102+2*i))
			}
		})
		tombs := func() int {
			st.mu.RLock()
			defer st.mu.RUnlock()
			return len(st.tombs)
		}
		realtimetest.Eventually(t, "applied", func() bool {
			st.mu.RLock()
			defer st.mu.RUnlock()
			return st.steps[0].watermark >= 1100
		})
		if n := tombs(); n == 0 {
			t.Fatal("the deletes left no tombstone at all within RetireTimeout")
		}
		realtimetest.Eventually(t, "tombstones expired", func() bool { return tombs() == 0 })
	})
}
