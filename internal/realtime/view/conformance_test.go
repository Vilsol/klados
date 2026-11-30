package view_test

import (
	"context"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/view"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestViewsConformance(t *testing.T) {
	realtimetest.RunViewsConformance(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return view.New(context.Background(), deps.Stores, deps.Projector)
	})
}

func TestLoadPlanViewsConformance(t *testing.T) {
	realtimetest.RunLoadPlanViewsConformance(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		v := view.New(context.Background(), deps.Stores, deps.Projector)
		t.Cleanup(v.Close)
		return v
	})
}

func TestViewsConformanceWithGrace(t *testing.T) {
	realtimetest.RunViewsConformance(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		v := view.NewWithOptions(context.Background(), deps.Stores, deps.Projector, view.Options{Grace: 20 * time.Millisecond})
		t.Cleanup(v.Close)
		return v
	})
}
