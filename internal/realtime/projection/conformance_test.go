package projection_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// expensive compiles against pods and costs about 10^4 comprehension steps
// on any object, past DefaultCostLimit.
const expensive = "[0,1,2,3,4,5,6,7,8,9].all(a, [0,1,2,3,4,5,6,7,8,9].all(b, [0,1,2,3,4,5,6,7,8,9].all(c, [0,1,2,3,4,5,6,7,8,9].all(d, a + b + c + d + spec.n >= 0))))"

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

func harness(t *testing.T) realtimetest.ProjectorHarness {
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

func TestProjectorConformance(t *testing.T) {
	realtimetest.RunProjectorConformance(t, harness)
}

// pluginColumn is a plugin list column as plugin.Registry.MergeDescriptor
// appends it.
var pluginColumn = resource.Column{ID: "plugin:p:x", Name: "X", Expr: "plugins.p.x", RenderType: "plugin"}

// partialHarness is the pods descriptor with a user column reading the
// top-level field type and a plugin column.
func partialHarness(t *testing.T) realtimetest.PartialHarness {
	reg, enr := builtins(t)
	p := projection.New(context.Background(), projection.Options{
		Descriptor: func(gvr string) *resource.Descriptor {
			d, _ := reg.Get(gvr)
			if d == nil {
				return nil
			}
			c := *d
			c.Columns = append(slices.Clone(d.Columns), pluginColumn)
			return &c
		},
		UserColumns: func(string) []resource.Column { return []resource.Column{{Name: "T", Expr: "type"}} },
		Enrichers:   enr,
	})
	return realtimetest.PartialHarness{
		ProjectorHarness: realtimetest.ProjectorHarness{
			Projector:    p,
			ValidCEL:     "spec.n > 1",
			InvalidCEL:   "does not compile",
			ExpensiveCEL: expensive,
			OnDemand:     "overview:Node",
		},
		Metadata:    []string{"Name", "Namespace", "Age", "Controlled By", realtime.SortCellID("Controlled By")},
		Detail:      []string{"Containers", realtime.SortCellID("Containers"), "Ready", "Status", "Restarts", "Node"},
		Filled:      "T",
		FilledField: "type",
		BoundCEL:    `metadata.labels.exists(spec, spec == "app")`,
		Plugin:      pluginColumn.ID,
	}
}

func TestPartialProjectorConformance(t *testing.T) {
	realtimetest.RunPartialProjectorConformance(t, partialHarness)
}

func TestStoresConformanceWithProjector(t *testing.T) {
	realtimetest.RunStoresConformanceWithProjector(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		s := realtimetest.NewRefStores(deps)
		t.Cleanup(s.Close)
		return s
	}, harness)
}
