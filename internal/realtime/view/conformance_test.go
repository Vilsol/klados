package view_test

import (
	"context"
	"testing"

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
