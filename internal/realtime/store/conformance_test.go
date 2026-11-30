package store_test

import (
	"context"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

func newStores(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
	s := store.New(context.Background(), store.Config{
		Info:          deps.Info,
		Projector:     deps.Projector,
		Sources:       deps.Sources,
		Grace:         deps.Grace,
		Plans:         deps.Plans,
		RetireTimeout: deps.RetireTimeout,
		RowsOnly:      deps.RowsOnly,
		AutoLimit:     deps.AutoLimit,
	})
	t.Cleanup(s.Close)
	return s
}

func TestStoresConformance(t *testing.T) {
	realtimetest.RunStoresConformance(t, newStores)
}

func TestObjectsConformance(t *testing.T) {
	realtimetest.RunObjectsConformance(t, newObjects)
}

func TestLoadPlanStoresConformance(t *testing.T) {
	realtimetest.RunLoadPlanStoresConformance(t, newStores)
}

func TestLoadPlanObjectsConformance(t *testing.T) {
	realtimetest.RunLoadPlanObjectsConformanceWithStores(t, newObjects, newStores)
}

func newObjects(_ *testing.T, deps realtimetest.ObjectsDeps) realtime.Objects {
	return store.NewObjects(deps.Stores, deps.Projector)
}
