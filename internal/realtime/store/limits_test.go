package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// Review wave 7: one view naming 5,000 namespaces, for a user without a
// cluster-wide list (what cluster.RealtimeInfo reports), started 5,000 API
// watches.
func TestOneScopeStartsABoundedNumberOfSources(t *testing.T) {
	info := realtimetest.NewClusterInfo()
	info.SetAccess("c", "core.v1.pods", realtime.ListAccess{ClusterWideDenied: true, Namespaces: []string{"zz-default"}})
	srcs := realtimetest.NewSources()
	stores := store.New(context.Background(), store.Config{Info: info, Projector: realtimetest.NewProjector(), Sources: srcs.Factory, Budget: -1})
	t.Cleanup(stores.Close)
	ns := make([]string, 5000)
	for i := range ns {
		ns[i] = fmt.Sprintf("n%04d", i)
	}
	ns = append(ns, "zz-default")
	cov, release, err := stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: ns})
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	time.Sleep(100 * time.Millisecond)
	testza.AssertEqual(t, realtime.MaxNamespacedStores, len(srcs.Keys()))
	cs := cov.Current()
	testza.AssertEqual(t, realtime.MaxNamespacedStores, len(cs.Stores))
	testza.AssertNotEqual(t, "", cs.Partial, "the namespaces left out are not reported")
	testza.AssertTrue(t, slices.Contains(srcs.Keys(), realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: "zz-default"}),
		"a namespace the permissions name was left out for one they do not")
}

// Review wave 7: 5,000 watch-then-release cycles, never holding more than one
// watch, left 5,000 live Stores and API watches for the 2-minute grace. A
// single-object Store now stops with its last watch, so none stays warm.
func TestChurnKeepsAtMostMaxIdleWarmStores(t *testing.T) {
	srcs := realtimetest.NewSources()
	stores := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(), Sources: srcs.Factory, Budget: -1})
	t.Cleanup(stores.Close)
	objs := store.NewObjects(stores, realtimetest.NewProjector())
	for i := range 5000 {
		_, release, err := objs.Watch(context.Background(), realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "ns", Name: fmt.Sprintf("p%d", i)}, realtime.FidelityFull, nil)
		testza.AssertNoError(t, err)
		release()
	}
	testza.AssertEqual(t, 0, stores.Stats().Stores)
	realtimetest.Eventually(t, "released Sources stopped", func() bool { return srcs.Running() == 0 })
}

// Idle Stores go least recently used first, and only idle ones: a client
// churning at the bound neither stops a Store someone holds nor keeps
// another window from getting a new one.
func TestIdleStoresAreEvictedLeastRecentlyUsedFirst(t *testing.T) {
	f, s := fixture(t, store.Config{MaxIdle: 2})
	f.Acquire(realtimetest.Key("held"))
	f.Live(realtimetest.Key("held"))
	held, err := f.Sources.Latest(realtimetest.Key("held"))
	testza.AssertNoError(t, err)
	for _, ns := range []string{"a", "b", "c"} {
		_, release := f.Acquire(realtimetest.Key(ns))
		time.Sleep(time.Millisecond)
		release()
	}
	srcA, _ := f.Sources.Latest(realtimetest.Key("a"))
	srcB, _ := f.Sources.Latest(realtimetest.Key("b"))
	realtimetest.Eventually(t, "a evicted", srcA.Stopped)
	testza.AssertFalse(t, srcB.Stopped(), "a newer idle Store was evicted before the oldest")
	testza.AssertEqual(t, 3, s.Stats().Stores)

	for i := range 200 {
		_, release := f.Acquire(realtimetest.Key(fmt.Sprintf("x%d", i)))
		release()
	}
	testza.AssertTrue(t, s.Stats().Stores <= 3, s.Stats().Stores)
	testza.AssertFalse(t, held.Stopped(), "churn stopped a referenced Store")
	_, release := f.Acquire(realtimetest.Key("other-window"))
	f.Live(realtimetest.Key("other-window"))
	release()
}
