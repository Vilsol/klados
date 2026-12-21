package engine_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	rview "github.com/Vilsol/klados/internal/realtime/view"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	// go-deadlock keeps one timer for the whole process, which the
	// conformance subtests that run in synctest bubbles may not share with
	// the other tests. Its lock-order checks stay on.
	deadlock.Opts.DeadlockTimeout = 0
	testenv.Main(m)
}

// The suites each real piece passed alone, run on the real pairs.

func realStores(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
	s := store.New(context.Background(), store.Config{Info: deps.Info, Projector: deps.Projector, Sources: deps.Sources, Grace: deps.Grace})
	t.Cleanup(s.Close)
	return s
}

func builtins(t testing.TB) (*resource.Registry, *resource.EnricherRegistry) {
	t.Helper()
	reg, err := resource.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	enr := resource.NewEnricherRegistry()
	if err := resource.RegisterBuiltin(reg, enr, nil); err != nil {
		t.Fatal(err)
	}
	return reg, enr
}

func descriptorsOf(reg *resource.Registry) func(string) *resource.Descriptor {
	return func(gvr string) *resource.Descriptor {
		d, _ := reg.Get(gvr)
		return d
	}
}

// expensive costs about 10^4 comprehension steps, past the default limit.
const expensive = "[0,1,2,3,4,5,6,7,8,9].all(a, [0,1,2,3,4,5,6,7,8,9].all(b, [0,1,2,3,4,5,6,7,8,9].all(c, [0,1,2,3,4,5,6,7,8,9].all(d, a + b + c + d + spec.n >= 0))))"

func realProjector(t *testing.T) realtimetest.ProjectorHarness {
	reg, enr := builtins(t)
	var user atomic.Bool
	p := projection.New(context.Background(), projection.Options{
		Descriptor: descriptorsOf(reg),
		UserColumns: func(string) []resource.Column {
			if user.Load() {
				return []resource.Column{{Name: "UID", Expr: "metadata.uid"}}
			}
			return nil
		},
		Enrichers: enr,
	})
	return realtimetest.ProjectorHarness{
		Projector: p,
		ChangeColumns: func() {
			user.Store(!user.Load())
			p.Invalidate(realtimetest.ProjectorGVR)
		},
		Reproject:    func(contextName string) { p.Reproject(contextName, realtimetest.ProjectorGVR, nil) },
		ValidCEL:     "spec.n > 1",
		InvalidCEL:   "does not compile",
		ExpensiveCEL: expensive,
		OnDemand:     "overview:Node",
	}
}

func TestRealStoresWithRealProjector(t *testing.T) {
	realtimetest.RunStoresConformanceWithProjector(t, realStores, realProjector)
}

func TestRealViewsOverRealStores(t *testing.T) {
	realtimetest.RunViewsConformanceWithStores(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return rview.New(context.Background(), deps.Stores, deps.Projector)
	}, realStores)
}

func TestRealViewsWithGraceOverRealStores(t *testing.T) {
	realtimetest.RunViewsConformanceWithStores(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		v := rview.NewWithOptions(context.Background(), deps.Stores, deps.Projector, rview.Options{Grace: 20 * time.Millisecond})
		t.Cleanup(v.Close)
		return v
	}, realStores)
}

func TestRealObjectsOverRealStores(t *testing.T) {
	realtimetest.RunObjectsConformanceWithStores(t, func(_ *testing.T, deps realtimetest.ObjectsDeps) realtime.Objects {
		return store.NewObjects(deps.Stores, deps.Projector)
	}, realStores)
}
