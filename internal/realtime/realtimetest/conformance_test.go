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
