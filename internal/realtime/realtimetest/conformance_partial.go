package realtimetest

import (
	"context"
	"slices"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// PartialHarness is a Projector under test for metadata objects, naming ids
// of ProjectorGVR's column set by what they read.
type PartialHarness struct {
	ProjectorHarness
	// Ids whose expressions read only metadata, apiVersion or kind (or
	// nothing): computed on a metadata object exactly as on the full one.
	Metadata []string
	// Ids reading a top-level field other than those (spec, status, or what
	// an enricher writes): never computed from a metadata object. Detail[0]
	// has a sort expression of its own, so SortCellID(Detail[0]) is an id of
	// the set, not an alias.
	Detail []string
	// Filled is an id reading only the top-level field FilledField (and
	// metadata); the suite sets that field to "x".
	Filled, FilledField string
	// BoundCEL compiles against ProjectorGVR, reads only metadata, and binds
	// a name that is also a top-level field (a macro variable called spec);
	// it is true on an object labelled app=web. ValidCEL reads spec.
	BoundCEL string
	// A plugin column id, "" when the Projector has none.
	Plugin string
}

// FakePartialHarness is the scripted Projector's PartialHarness.
func FakePartialHarness(t *testing.T) PartialHarness {
	h := FakeProjectorHarness(t)
	p := h.Projector.(*Projector)
	p.SetColumns(ProjectorGVR, []string{"metadata.name", "metadata.labels", "spec.n", realtime.SortCellID("spec.n"), "gen", "type", "plugins.p.x"})
	bound := `metadata.labels.exists(spec, spec == "app")`
	p.DefineCELReading(bound, []string{"metadata"}, func(o *unstructured.Unstructured) realtime.Cell {
		_, ok := o.GetLabels()["app"]
		return realtime.BoolCell(ok)
	})
	return PartialHarness{
		ProjectorHarness: h,
		Metadata:         []string{"metadata.name", "metadata.labels", "gen"},
		Detail:           []string{"spec.n"},
		Filled:           "type",
		FilledField:      "type",
		BoundCEL:         bound,
		Plugin:           "plugins.p.x",
	}
}

// metadataOf cuts obj to what a metadata step yields: apiVersion, kind,
// metadata, and fields.
func metadataOf(obj *unstructured.Unstructured, fields ...string) *unstructured.Unstructured {
	out := &unstructured.Unstructured{Object: map[string]any{}}
	for k, v := range obj.DeepCopy().Object {
		if k == "apiVersion" || k == "kind" || k == "metadata" || slices.Contains(fields, k) {
			out.Object[k] = v
		}
	}
	return out
}

// RunPartialProjectorConformance checks the rules realtime.Projector.Project
// states for a Partial: computable ids equal the full object's, the rest
// CellPending or CellUnavailable by Upgrades (never a value, never null),
// filled fields, constant cells, plugin columns and CEL with bound
// identifiers.
func RunPartialProjectorConformance(t *testing.T, newHarness func(*testing.T) PartialHarness) {
	gvr := ProjectorGVR
	object := func(h PartialHarness) *unstructured.Unstructured {
		o := Obj("u", "ns", "web", "1", 3)
		o.SetLabels(map[string]string{"app": "web"})
		if h.FilledField != "" {
			o.Object[h.FilledField] = "x"
		}
		return o
	}
	project := func(h PartialHarness, cols *realtime.ColumnSet, obj *unstructured.Unstructured, p *realtime.Partial) map[string]realtime.Cell {
		cells := h.Projector.Project("c", gvr, cols, obj, p)
		if len(cells) != len(cols.IDs) {
			t.Fatalf("%d cells for %d ids", len(cells), len(cols.IDs))
		}
		out := map[string]realtime.Cell{}
		for i, id := range cols.IDs {
			out[id] = cells[i]
		}
		return out
	}
	need := func(t *testing.T, cols *realtime.ColumnSet, ids ...string) {
		for _, id := range ids {
			if id != "" && !cols.Has(id) {
				t.Fatalf("harness id %q is not in the column set %v", id, cols.IDs)
			}
		}
	}

	t.Run("partial: metadata ids are computed, the rest pending or unavailable", func(t *testing.T) {
		h := newHarness(t)
		cols := h.Projector.Columns(gvr)
		need(t, cols, append(slices.Clone(h.Metadata), h.Detail...)...)
		full := project(h, cols, object(h), nil)
		for _, upgrades := range []bool{true, false} {
			want := realtime.CellUnavailable
			if upgrades {
				want = realtime.CellPending
			}
			got := project(h, cols, metadataOf(object(h)), &realtime.Partial{Upgrades: upgrades})
			for _, id := range h.Metadata {
				if got[id] != full[id] {
					t.Fatalf("%s on metadata: %+v, on the full object %+v", id, got[id], full[id])
				}
			}
			for _, id := range h.Detail {
				if got[id].Kind() != want {
					t.Fatalf("%s on metadata (upgrades %t): kind %d, want %d (a missing field is unknown, not null)", id, upgrades, got[id].Kind(), want)
				}
			}
		}
	})

	t.Run("partial: fields the selector fixes are computed", func(t *testing.T) {
		h := newHarness(t)
		if h.Filled == "" {
			t.Skip("no filled column")
		}
		cols := h.Projector.Columns(gvr)
		need(t, cols, h.Filled)
		full := project(h, cols, object(h), nil)
		with := project(h, cols, metadataOf(object(h), h.FilledField), &realtime.Partial{Fields: []string{h.FilledField}, Upgrades: true})
		if with[h.Filled] != full[h.Filled] {
			t.Fatalf("filled %s: %+v, want %+v", h.Filled, with[h.Filled], full[h.Filled])
		}
		without := project(h, cols, metadataOf(object(h)), &realtime.Partial{Upgrades: true})
		if without[h.Filled].Kind() != realtime.CellPending {
			t.Fatalf("%s without the field filled: kind %d", h.Filled, without[h.Filled].Kind())
		}
	})

	t.Run("partial: constant cells answer their column and its sort cell", func(t *testing.T) {
		h := newHarness(t)
		cols := h.Projector.Columns(gvr)
		id := h.Detail[0]
		if !slices.Contains(cols.IDs, realtime.SortCellID(id)) {
			t.Fatalf("harness: %s has no sort expression of its own (%v)", id, cols.IDs)
		}
		got := project(h, cols, metadataOf(object(h)), &realtime.Partial{Cells: map[string]realtime.Cell{id: realtime.IntCell(1)}})
		for _, cid := range []string{id, realtime.SortCellID(id)} {
			if got[cid] != realtime.IntCell(1) {
				t.Fatalf("constant %s: %+v", cid, got[cid])
			}
		}
	})

	t.Run("partial: plugin columns are never computed from metadata", func(t *testing.T) {
		h := newHarness(t)
		if h.Plugin == "" {
			t.Skip("no plugin column")
		}
		cols := h.Projector.Columns(gvr)
		need(t, cols, h.Plugin)
		obj := metadataOf(object(h))
		obj.Object["plugins"] = map[string]any{"p": map[string]any{"x": "forged"}}
		for _, upgrades := range []bool{true, false} {
			got := project(h, cols, obj, &realtime.Partial{Fields: []string{"plugins"}, Upgrades: upgrades})
			if k := got[h.Plugin].Kind(); k != realtime.CellPending && k != realtime.CellUnavailable {
				t.Fatalf("plugin column on metadata: kind %d", k)
			}
		}
	})

	t.Run("partial: CEL reads its free identifiers, not the ones it binds", func(t *testing.T) {
		h := newHarness(t)
		ids := []string{realtime.CELCellID(h.BoundCEL), realtime.CELCellID(h.ValidCEL)}
		release, err := h.Projector.Require(gvr, ids)
		must(t, err)
		defer release()
		cols := h.Projector.Columns(gvr)
		need(t, cols, ids...)
		full := project(h, cols, object(h), nil)
		got := project(h, cols, metadataOf(object(h)), &realtime.Partial{Upgrades: true})
		if got[ids[0]] != full[ids[0]] || full[ids[0]] != realtime.BoolCell(true) {
			t.Fatalf("bound CEL on metadata %+v, on the full object %+v (want true)", got[ids[0]], full[ids[0]])
		}
		if got[ids[1]].Kind() != realtime.CellPending {
			t.Fatalf("CEL reading spec on metadata: kind %d", got[ids[1]].Kind())
		}
	})
}

// RunLoadPlanObjectsConformance checks a realtime.Objects implementation
// over Stores with plans: a metadata Record in a warm Store is below the
// fidelity a full watch needs, so it is served as metadata until a
// single-object Store has the object (rule (c) on realtime.Objects).
func RunLoadPlanObjectsConformance(t *testing.T, newObjects func(*testing.T, ObjectsDeps) realtime.Objects) {
	RunLoadPlanObjectsConformanceWithStores(t, newObjects, newRefStores)
}

// RunLoadPlanObjectsConformanceWithStores runs it over the Stores newStores
// builds.
func RunLoadPlanObjectsConformanceWithStores(t *testing.T, newObjects func(*testing.T, ObjectsDeps) realtime.Objects, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	ref := realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "a", Name: "web"}
	metadataOnly := realtime.LoadPlan{Steps: []realtime.LoadStep{{Fidelity: realtime.FidelityMetadata}}}

	t.Run("plan objects: a metadata Record is served as metadata until a single-object Store has the object", func(t *testing.T) {
		f := NewPlanStoresFixture(t, newStores, PlanStoresOptions{})
		o := newObjects(t, ObjectsDeps{Stores: f.Stores, Projector: f.Proj})
		f.Plans.Set("c", ref.GVR, metadataOnly)
		f.Acquire(Key(""))
		f.Snapshot(Key(""), FirstStep, "10", MetaObj("u1", "a", "web", "5"))
		Eventually(t, "covering Store live", func() bool { return f.Stores.Lookup(Key("")) != nil })

		cells, releaseCells, err := o.Watch(context.Background(), ref, realtime.FidelityNone, nil)
		must(t, err)
		if r, _ := cells.Current(); r == nil || r.UID != "u1" || f.Sources.Started(ObjectKeyFor(ref)) != 0 {
			t.Fatal("a cells-only watch did not take the metadata Record from the covering Store")
		}
		releaseCells()

		w, release, err := o.Watch(context.Background(), ref, realtime.FidelityFull, nil)
		must(t, err)
		t.Cleanup(release)
		Eventually(t, "single-object Store started", func() bool { return f.Sources.Started(ObjectKeyFor(ref)) == 1 })
		if r, _ := w.Current(); r != nil && r.Fidelity() != realtime.FidelityMetadata {
			t.Fatalf("before the single-object Store answered: fidelity %d, want METADATA or nothing", r.Fidelity())
		}
		f.Live(ObjectKeyFor(ref), [4]string{"u1", "a", "web", "5"})
		Eventually(t, "served in full", func() bool {
			r, st := w.Current()
			return r != nil && r.Fidelity() == realtime.FidelityFull && st.State == realtime.StateLive
		})
		src, err := f.Sources.Latest(ObjectKeyFor(ref))
		must(t, err)
		Never(t, "single-object Store released while the covering one holds only metadata", 50*time.Millisecond, src.Stopped)
	})
}
