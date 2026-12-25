package engine_test

import (
	"context"
	"runtime"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

func memory() (live, allocated int64) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.HeapAlloc), int64(ms.TotalAlloc)
}

// What a pod of 8 KB costs from the API server's bytes to its Record: what it
// leaves behind while it is loaded, and what stays. That was 116 KB and 6.9 KB
// before objects were packed and read without their managedFields
// (docs/REALTIME_REDESIGN.md, section 3.4). When the Store goes, so does its
// memory, with nobody here asking for a collection.
func TestFootprintOfAPod(t *testing.T) {
	const pods = 10_000
	s := newStack(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: pods}, Namespaces: 40})
	runtime.GC()
	runtime.GC()
	liveBefore, allocatedBefore := memory()
	st, release, err := s.eng.Stores.Acquire(context.Background(), realtime.SourceKey{Context: "fake", GVR: synthetic.GVRPods})
	testza.AssertNoError(t, err)
	// However long it takes on a busy machine: only a load that stands still has failed.
	live, records := func() bool { return st.Status().State == realtime.StateLive }, func() int { return s.eng.Cache.Stats().Records }
	for !live() {
		seen := records()
		testenv.Eventually(t, "the load to go on", func() bool { return live() || records() > seen })
	}
	_, allocated := memory()
	testza.AssertEqual(t, pods, records())
	runtime.GC()
	runtime.GC()
	liveAfter, _ := memory()
	perPod, garbage := (liveAfter-liveBefore)/pods, (allocated-allocatedBefore)/pods
	t.Logf("%d bytes a pod, %d allocated", perPod, garbage)
	testza.AssertTrue(t, perPod < 3000, "%d bytes a pod", perPod)
	testza.AssertTrue(t, garbage < 70_000, "%d bytes allocated for a pod", garbage)

	release()
	st = nil
	s.eng.Cache.SetBudget(1)
	testenv.Eventually(t, "memory is back", func() bool { now, _ := memory(); return now-liveBefore < (liveAfter-liveBefore)/4 })
}
