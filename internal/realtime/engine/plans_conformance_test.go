package engine_test

import (
	"context"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	rview "github.com/Vilsol/klados/internal/realtime/view"
	"github.com/Vilsol/klados/internal/resource"
)

// The load-plan suites each real piece passed alone, run on the real pairs.

// planStores is store.New with every StoresDeps knob the load-plan suites
// set.
func planStores(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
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

// planStoresWithRealProjector is planStores with the cel-go Projector in
// place of the scripted one: each column id of the scripted Projector
// becomes a descriptor column of that id whose expression is the id (the
// scripted columns are dot paths), and a column-set change of the scripted
// one invalidates the real one, so the suite's SetColumns reaches it.
func planStoresWithRealProjector(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
	scripted := deps.Projector
	_, enr := builtins(t)
	real := projection.New(context.Background(), projection.Options{
		Descriptor: func(gvr string) *resource.Descriptor {
			var cols []resource.Column
			for _, id := range scripted.Columns(gvr).IDs {
				if id == "gen" || id == "context" {
					continue
				}
				cols = append(cols, resource.Column{ID: id, Name: id, Expr: id})
			}
			return &resource.Descriptor{Columns: cols}
		},
		Enrichers: enr,
	})
	t.Cleanup(scripted.OnColumnsChanged(func(gvr string) { real.Invalidate(gvr) }))
	deps.Projector = real
	return planStores(t, deps)
}

func TestLoadPlanStoresWithRealProjector(t *testing.T) {
	realtimetest.RunLoadPlanStoresConformance(t, planStoresWithRealProjector)
}

func TestLoadPlanViewsOverRealStores(t *testing.T) {
	realtimetest.RunLoadPlanViewsConformanceWithStores(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		v := rview.New(context.Background(), deps.Stores, deps.Projector)
		t.Cleanup(v.Close)
		return v
	}, planStores)
}

func TestLoadPlanObjectsOverRealStores(t *testing.T) {
	realtimetest.RunLoadPlanObjectsConformanceWithStores(t, func(_ *testing.T, deps realtimetest.ObjectsDeps) realtime.Objects {
		return store.NewObjects(deps.Stores, deps.Projector)
	}, planStores)
}
