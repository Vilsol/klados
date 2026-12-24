package store

import (
	"context"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// A stored object that does not decode must not keep the backfill scanning
// for ever: its entry counts as done with the cells it has.
func TestBackfillEndsOverAnObjectThatDoesNotDecode(t *testing.T) {
	l := newLifecycle(t, realtime.DefaultPlan(), Config{})
	defer l.closeAndCount()
	s, release, err := l.stores.Acquire(context.Background(), l.key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st := s.(*Store)
	l.snapshot(realtimetest.DefaultStep, "1", [4]string{"u1", "", "p1", "1"}, [4]string{"u2", "", "p2", "1"})
	realtimetest.Eventually(t, "loaded", func() bool { return st.Len() == 2 })
	st.wait(st.barrier(func(*tx) {
		cp := *st.byUID["u1"]
		cp.Object = realtime.Plain([]byte("{"))
		st.byUID["u1"], st.byName[nsName{"", "p1"}] = &cp, &cp
	}))
	st.requestBackfill(true, nil)
	realtimetest.Eventually(t, "the loop ended", func() bool {
		st.bfMu.Lock()
		defer st.bfMu.Unlock()
		return !st.bfRunning
	})
	for _, uid := range []string{"u1", "u2"} {
		if got := st.Get(uid).Epoch; got != 1 {
			t.Fatalf("%s is at epoch %d, want 1", uid, got)
		}
	}
}
