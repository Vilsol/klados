package realtimetest_test

import (
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func newRefStores(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
	s := realtimetest.NewRefStores(deps)
	t.Cleanup(s.Close)
	return s
}

// The reference implementations pass their own suites, which is what makes
// them usable as fakes by the other side.
func TestRefStoresConformance(t *testing.T) {
	realtimetest.RunStoresConformance(t, newRefStores)
}

func TestRefViewsConformance(t *testing.T) {
	realtimetest.RunViewsConformance(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return realtimetest.NewRefViews(deps)
	})
}

func TestRefObjectsConformance(t *testing.T) {
	realtimetest.RunObjectsConformance(t, func(_ *testing.T, deps realtimetest.ObjectsDeps) realtime.Objects {
		return realtimetest.NewRefObjects(deps)
	})
}

func TestRefStoresLoadPlanConformance(t *testing.T) {
	realtimetest.RunLoadPlanStoresConformance(t, newRefStores)
}

func TestRefViewsLoadPlanConformance(t *testing.T) {
	realtimetest.RunLoadPlanViewsConformance(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return realtimetest.NewRefViews(deps)
	})
}

func TestRefObjectsLoadPlanConformance(t *testing.T) {
	realtimetest.RunLoadPlanObjectsConformance(t, func(_ *testing.T, deps realtimetest.ObjectsDeps) realtime.Objects {
		return realtimetest.NewRefObjects(deps)
	})
}

func TestFakePartialProjectorConformance(t *testing.T) {
	realtimetest.RunPartialProjectorConformance(t, realtimetest.FakePartialHarness)
}

func TestFakeProjectorConformance(t *testing.T) {
	realtimetest.RunProjectorConformance(t, realtimetest.FakeProjectorHarness)
}

// opaque hides the scripted Projector's type, so the Stores suite runs the
// way it does for a real Projector.
type opaque struct{ realtime.Projector }

func TestRefStoresConformanceWithOpaqueProjector(t *testing.T) {
	realtimetest.RunStoresConformanceWithProjector(t, newRefStores, func(t *testing.T) realtimetest.ProjectorHarness {
		h := realtimetest.FakeProjectorHarness(t)
		h.Projector = opaque{h.Projector}
		return h
	})
}
