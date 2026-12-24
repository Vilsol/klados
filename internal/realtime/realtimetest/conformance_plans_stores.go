package realtimetest

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/realtime"
)

// The steps the load-plan suites drive, by StepRef.
var (
	FirstStep   = StepRef{Fidelity: realtime.FidelityMetadata}
	FullStep    = DefaultStep
	HelmRef     = StepRef{FieldSelector: HelmStep, Fidelity: realtime.FidelityMetadata}
	NonHelmRef  = StepRef{FieldSelector: NonHelmStep, Fidelity: realtime.FidelityFull}
	planColumns = []string{"metadata.name", "spec.n", "type", "Keys"}
)

// MetaObj is Obj as a metadata step yields it: apiVersion, kind and metadata.
func MetaObj(uid, namespace, name, rv string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Pod"}}
	o.SetUID(types.UID(uid))
	o.SetNamespace(namespace)
	o.SetName(name)
	o.SetResourceVersion(rv)
	return o
}

// TypedObj is Obj with a top-level type, in full or as a metadata step whose
// selector fixes type yields it (type filled, no spec).
func TypedObj(uid, namespace, name, rv, typ string, n int64, fidelity realtime.Fidelity) *unstructured.Unstructured {
	o := Obj(uid, namespace, name, rv, n)
	if fidelity == realtime.FidelityMetadata {
		o = MetaObj(uid, namespace, name, rv)
	}
	o.Object["type"] = typ
	return o
}

// PushStep runs fn on the Source of step for key.
func (f *StoresFixture) PushStep(key realtime.SourceKey, step StepRef, fn func(realtime.Sink)) {
	f.T.Helper()
	src, err := f.Sources.LatestStep(key, step)
	must(f.T, err)
	must(f.T, src.Do(fn))
}

// Snapshot lists objs as one snapshot of step at resourceVersion rv and
// reports the step LIVE.
func (f *StoresFixture) Snapshot(key realtime.SourceKey, step StepRef, rv string, objs ...*unstructured.Unstructured) {
	f.T.Helper()
	f.PushStep(key, step, func(s realtime.Sink) {
		s.BeginReplace()
		for _, o := range objs {
			s.Upsert(o)
		}
		s.EndReplace(rv)
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
}

func fidelityOf(st realtime.Store, uid string) func() (realtime.Fidelity, string, bool) {
	return func() (realtime.Fidelity, string, bool) {
		r := st.Get(uid)
		if r == nil {
			return 0, "", false
		}
		f := realtime.FidelityFull
		if r.MetadataOnly {
			f = realtime.FidelityMetadata
		}
		return f, r.ResourceVersion, true
	}
}

// shows reports whether st shows uid at fidelity and resourceVersion rv.
func shows(st realtime.Store, uid string, fidelity realtime.Fidelity, rv string) func() bool {
	return func() bool {
		f, got, ok := fidelityOf(st, uid)()
		return ok && f == fidelity && got == rv
	}
}

func gone(st realtime.Store, uid string) func() bool {
	return func() bool { return st.Get(uid) == nil }
}

// everGone replays rec's changes and reports whether uid was ever deleted.
func everGone(rec *Recorder, uid string) bool {
	for _, c := range rec.Changes() {
		if c.Old != nil && c.Old.UID == uid && c.New == nil {
			return true
		}
	}
	return false
}

// everShown replays rec's changes and reports whether uid was ever added or
// changed.
func everShown(rec *Recorder, uid string) bool {
	for _, c := range rec.Changes() {
		if c.New != nil && c.New.UID == uid {
			return true
		}
	}
	return false
}

func cellKind(r *realtime.Record, id string) realtime.CellKind {
	c, ok := r.Cell(id)
	if !ok {
		return realtime.CellUnavailable
	}
	return c.Kind()
}

// Fence waits until st has committed every call step's Source made so far:
// it upserts a marker object through the step (commits follow each step's
// call order) and waits for it. The marker stays.
func (f *StoresFixture) Fence(st realtime.Store, key realtime.SourceKey, step StepRef) {
	f.T.Helper()
	uid := fmt.Sprintf("fence-%d", realtime.NextVersion())
	obj := Obj(uid, "fence", uid, "1", 0)
	if step.Fidelity == realtime.FidelityMetadata {
		obj = MetaObj(uid, "fence", uid, "1")
	}
	for field, value := range realtime.SelectorFills(step.FieldSelector) {
		obj.Object[field] = value
	}
	f.PushStep(key, step, func(s realtime.Sink) { s.Upsert(obj) })
	Eventually(f.T, "fence", func() bool { return st.Get(uid) != nil })
}

// PlanStoresOptions tune the Stores the load-plan suite builds.
type PlanStoresOptions struct {
	RowsOnly  bool
	AutoLimit int
}

// NewPlanStoresFixture builds a Stores fixture for the load-plan suites: the
// scripted Projector with planColumns, a short RetireTimeout.
func NewPlanStoresFixture(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores, o PlanStoresOptions) *StoresFixture {
	h := FakeProjectorHarness(t)
	h.Projector.(*Projector).SetColumns(ProjectorGVR, planColumns)
	return newStoresFixture(t, newStores, h, func(d *StoresDeps) {
		d.RetireTimeout = planRetireTimeout
		d.RowsOnly = o.RowsOnly
		d.AutoLimit = o.AutoLimit
	})
}

const planRetireTimeout = 4 * time.Second

// RunLoadPlanStoresConformance checks the load-plan rules of a
// realtime.Stores implementation (the realtime package comment, "Load
// plans"): steps inside one Store, the visible-Record rule, deletes and
// tombstones, names across steps, retirement, status and details, demand,
// re-planning, the 400 fallback, Stores that ignore plans, rows-only mode.
// Every Store is built from StoresDeps with Plans, RetireTimeout, RowsOnly
// and AutoLimit set, so an implementation must honour them.
func RunLoadPlanStoresConformance(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	key := Key("")
	gvr := key.GVR
	fixture := func(t *testing.T, plan realtime.LoadPlan) (*StoresFixture, realtime.Store) {
		f := NewPlanStoresFixture(t, newStores, PlanStoresOptions{})
		f.Plans.Set(key.Context, gvr, plan)
		st, _ := f.Acquire(key)
		return f, st
	}
	secrets := SecretsPlan(false, realtime.FullSweepAlways)
	full := func(uid, name, rv string, n int64) *unstructured.Unstructured {
		return TypedObj(uid, "ns", name, rv, "Opaque", n, realtime.FidelityFull)
	}
	helm := func(uid, name, rv string) *unstructured.Unstructured {
		return TypedObj(uid, "ns", name, rv, HelmType, 0, realtime.FidelityMetadata)
	}

	t.Run("plan: steps start per plan, each with its own Source", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, NonHelmRef, "10", full("n1", "n1", "5", 1))
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		Eventually(t, "both steps' objects", func() bool {
			return shows(st, "n1", realtime.FidelityFull, "5")() && shows(st, "h1", realtime.FidelityMetadata, "6")()
		})
		if f.Sources.Started(key) != 0 || f.Sources.StartedStep(key, NonHelmRef) != 1 || f.Sources.StartedStep(key, HelmRef) != 1 {
			t.Fatalf("Sources %v", f.Sources.All(key))
		}
		h := st.Get("h1")
		if !h.MetadataOnly || h.Fidelity() != realtime.FidelityMetadata {
			t.Fatalf("a metadata step's Record: MetadataOnly %t, fidelity %d", h.MetadataOnly, h.Fidelity())
		}
		if c, _ := h.Cell("type"); c.Str() != HelmType {
			t.Fatalf("type filled from the selector: %v", c)
		}
		if c, _ := h.Cell("Keys"); c.Kind() != realtime.CellInt || c.Int() != 1 {
			t.Fatalf("constant cell Keys: %v", c)
		}
		if k := cellKind(h, "spec.n"); k != realtime.CellUnavailable {
			t.Fatalf("a final metadata step's detail cell is %d, want UNAVAILABLE", k)
		}
		if n := st.Get("n1"); n.MetadataOnly || cellKind(n, "spec.n") != realtime.CellInt {
			t.Fatal("a full step's Record is not full")
		}
		// A status follows the changes before it; it may trail them.
		Eventually(t, "LIVE without details", func() bool {
			s := st.Status()
			return s.State == realtime.StateLive && s.Details == (realtime.Details{})
		})
	})

	t.Run("plan: a step's snapshot reconciles only that step's objects", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, NonHelmRef, "10", full("n1", "n1", "5", 1), full("n2", "n2", "5", 2))
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"), helm("h2", "h2", "6"))
		Eventually(t, "loaded", func() bool { return len(uids(st, "n1", "n2", "h1", "h2")) == 4 })
		f.Snapshot(key, NonHelmRef, "11", full("n1", "n1", "5", 1))
		Eventually(t, "n2 reconciled away", gone(st, "n2"))
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "sync"}) })
		if got := uids(st, "n1", "h1", "h2"); len(got) != 3 {
			t.Fatalf("a step's EndReplace deleted another step's objects: left %v", got)
		}
		f.Snapshot(key, HelmRef, "12")
		Eventually(t, "the helm step's own objects reconciled", func() bool { return st.Get("h1") == nil && st.Get("h2") == nil })
		if st.Get("n1") == nil {
			t.Fatal("the helm step's EndReplace deleted a full step's object")
		}
	})

	t.Run("plan: under a first sweep each sweep's snapshot and deletes keep to its entries", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"), MetaObj("b", "ns", "b", "5"))
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("a", "ns", "a", "5", 1))
		})
		Eventually(t, "a upgraded", shows(st, "a", realtime.FidelityFull, "5"))
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		// The first sweep relists without a: its EndReplace removes only its own
		// entry, the full one stays visible.
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(MetaObj("b", "ns", "b", "5"))
			s.EndReplace("11")
			s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "relisted"})
		})
		Eventually(t, "relisted", func() bool { return st.Status().Message == "relisted" })
		if !shows(st, "a", realtime.FidelityFull, "5")() || everGone(rec, "a") {
			t.Fatal("the first sweep's EndReplace removed a full step's object")
		}
		// The full step deletes a without a resourceVersion: the first sweep no
		// longer holds it either, so it is gone; b, held only by the first
		// sweep, stays.
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Delete("a", "") })
		Eventually(t, "a deleted", gone(st, "a"))
		if !shows(st, "b", realtime.FidelityMetadata, "5")() {
			t.Fatal("a delete in one step removed another step's object")
		}
		// Once a step shows b, the first sweep keeps no entry of it: its later
		// events of b and its deletes of b change nothing, and when the step
		// lets b go (a relist that no longer has it) b is gone, never shown
		// again as the first sweep's older metadata.
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("b", "ns", "b", "5", 2)) })
		Eventually(t, "b upgraded", shows(st, "b", realtime.FidelityFull, "5"))
		up := st.Get("b")
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.Upsert(MetaObj("b", "ns", "b", "6"))
			s.Delete("b", "")
		})
		f.Fence(st, key, FirstStep)
		if st.Get("b") != up || st.Get("a") != nil {
			t.Fatal("the first sweep's events changed what a step shows")
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Delete("b", "") })
		Eventually(t, "b gone with the step's delete", gone(st, "b"))
	})

	t.Run("plan: an entry shown again is republished with a newer Version", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, NonHelmRef, "5", full("u", "web", "5", 1))
		f.Snapshot(key, HelmRef, "5")
		Eventually(t, "loaded", shows(st, "u", realtime.FidelityFull, "5"))
		// The Helm step holds u too (an object on its way between the steps),
		// behind the full entry; then the full entry changes, and goes
		// without a resourceVersion.
		f.PushStep(key, HelmRef, func(s realtime.Sink) { s.Upsert(helm("u", "web", "10")) })
		f.Fence(st, key, HelmRef)
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.Upsert(full("u", "web", "11", 2)) })
		Eventually(t, "full updated", shows(st, "u", realtime.FidelityFull, "11"))
		up := st.Get("u").Version
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.Delete("u", "") })
		Eventually(t, "the Helm step's entry shown again", shows(st, "u", realtime.FidelityMetadata, "10"))
		if v := st.Get("u").Version; v <= up {
			t.Fatalf("an entry visible again kept an old Version %d (after %d)", v, up)
		}
	})

	t.Run("plan: a full object with the resourceVersion of a metadata Record upgrades it", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "7"))
		Eventually(t, "metadata", shows(st, "a", realtime.FidelityMetadata, "7"))
		meta := st.Get("a")
		if meta.Fidelity() != realtime.FidelityMetadata || cellKind(meta, "spec.n") != realtime.CellPending {
			t.Fatalf("a first-sweep Record: fidelity %d, spec.n %d (want METADATA, PENDING)", meta.Fidelity(), cellKind(meta, "spec.n"))
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("a", "ns", "a", "7", 3))
		})
		Eventually(t, "upgraded despite the equal resourceVersion", shows(st, "a", realtime.FidelityFull, "7"))
		r := st.Get("a")
		if r.Version <= meta.Version || r.Fidelity() != realtime.FidelityFull || cellKind(r, "spec.n") != realtime.CellInt {
			t.Fatalf("upgrade: version %d after %d, fidelity %d", r.Version, meta.Version, r.Fidelity())
		}
		// A later metadata event never downgrades the full Record, even newer.
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.Upsert(MetaObj("a", "ns", "a", "9"))
			s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "late"})
		})
		Eventually(t, "late event committed", func() bool { return st.Status().Message == "late" })
		if st.Get("a") != r || everShown(rec, "a") {
			t.Fatal("a newer metadata event replaced the full Record")
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "9", 4)) })
		Eventually(t, "the full step catches up", shows(st, "a", realtime.FidelityFull, "9"))
		// The same step's unchanged resourceVersion is still skipped.
		cur := st.Get("a")
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "9", 4)) })
		f.Fence(st, key, FullStep)
		if st.Get("a") != cur {
			t.Fatal("an unchanged resourceVersion in the same step was recommitted")
		}
	})

	t.Run("plan: an object moving between steps is shown once, in every order", func(t *testing.T) {
		type ev struct {
			step   StepRef
			delete bool
			rv     string
			meta   bool
		}
		// u starts in the full step at rv 5; moves to the metadata step at 10
		// and, in the second half, back at 15.
		add := func(step StepRef, rv string) ev { return ev{step: step, rv: rv, meta: step == HelmRef} }
		del := func(step StepRef, rv string) ev { return ev{step: step, delete: true, rv: rv} }
		run := func(t *testing.T, events []ev, wantFid realtime.Fidelity, wantRV string) {
			f, st := fixture(t, secrets)
			f.Snapshot(key, NonHelmRef, "5", full("u", "web", "5", 1))
			f.Snapshot(key, HelmRef, "5")
			Eventually(t, "loaded", shows(st, "u", realtime.FidelityFull, "5"))
			for _, e := range events {
				f.PushStep(key, e.step, func(s realtime.Sink) {
					switch {
					case e.delete:
						s.Delete("u", e.rv)
					case e.meta:
						s.Upsert(helm("u", "web", e.rv))
					default:
						s.Upsert(full("u", "web", e.rv, 1))
					}
				})
			}
			for _, step := range []StepRef{NonHelmRef, HelmRef} {
				f.PushStep(key, step, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "done"}) })
			}
			Eventually(t, fmt.Sprintf("shown once at %s", wantRV), func() bool {
				r := st.GetByName("ns", "web")
				return shows(st, "u", wantFid, wantRV)() && r != nil && r.UID == "u"
			})
			snap, cancel := st.Subscribe(NewRecorder(t))
			cancel()
			n := 0
			for _, r := range snap {
				if r.Name == "web" {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("%d Records for the object", n)
			}
		}
		orders := map[string][]ev{
			"to metadata, added first":   {add(HelmRef, "10"), del(NonHelmRef, "10")},
			"to metadata, deleted first": {del(NonHelmRef, "10"), add(HelmRef, "10")},
		}
		for name, events := range orders {
			t.Run(name, func(t *testing.T) { run(t, events, realtime.FidelityMetadata, "10") })
		}
		back := map[string][]ev{
			"to full, added first":   {add(NonHelmRef, "15"), del(HelmRef, "15")},
			"to full, deleted first": {del(HelmRef, "15"), add(NonHelmRef, "15")},
		}
		for name, events := range back {
			t.Run(name, func(t *testing.T) {
				run(t, append([]ev{add(HelmRef, "10"), del(NonHelmRef, "10")}, events...), realtime.FidelityFull, "15")
			})
		}
		// There and back, the two watches interleaved every way that keeps
		// each watch's own order: the metadata step's two events at positions
		// i and j of four.
		helmEvents := []ev{add(HelmRef, "10"), del(HelmRef, "15")}
		fullEvents := []ev{del(NonHelmRef, "10"), add(NonHelmRef, "15")}
		for i := range 4 {
			for j := i + 1; j < 4; j++ {
				var order []ev
				hi, fi := 0, 0
				for pos := range 4 {
					if pos == i || pos == j {
						order = append(order, helmEvents[hi])
						hi++
					} else {
						order = append(order, fullEvents[fi])
						fi++
					}
				}
				t.Run(fmt.Sprintf("there and back, metadata events at %d and %d", i, j), func(t *testing.T) { run(t, order, realtime.FidelityFull, "15") })
			}
		}
	})

	t.Run("plan: a delete hides older entries of other steps, only older ones, also later ones", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"), MetaObj("b", "ns", "b", "12"), MetaObj("d", "ns", "d", "8"))
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("a", "ns", "a", "5", 1))
			s.Upsert(Obj("b", "ns", "b", "12", 2))
			s.Upsert(Obj("d", "ns", "d", "8", 3))
		})
		Eventually(t, "upgraded", func() bool {
			return shows(st, "a", realtime.FidelityFull, "5")() && shows(st, "b", realtime.FidelityFull, "12")() && shows(st, "d", realtime.FidelityFull, "8")()
		})
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.Delete("a", "10")
			s.Delete("b", "10")
			s.Delete("d", "8")
		})
		Eventually(t, "a hidden by the delete at 10", gone(st, "a"))
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "deleted"}) })
		Eventually(t, "deletes committed", func() bool { return st.Status().Message == "deleted" })
		if !shows(st, "b", realtime.FidelityFull, "12")() {
			t.Fatal("a delete at 10 hid an entry at 12")
		}
		if !shows(st, "d", realtime.FidelityFull, "8")() {
			t.Fatal("a delete at 8 hid an entry at 8 (only entries below it are older)")
		}
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		// The lagging full step delivers an older state of a, then its delete.
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "7", 9)) })
		f.Fence(st, key, FullStep)
		if st.Get("a") != nil || everShown(rec, "a") {
			t.Fatal("an older state of a deleted object resurfaced")
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Delete("a", "10") })
		Never(t, "a back", 30*time.Millisecond, func() bool { return st.Get("a") != nil })
	})

	t.Run("plan: a delete between the sweeps is not lost", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("u", "ns", "u", "5"), MetaObj("v", "ns", "v", "6"))
		Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Delete("u", "11") })
		Eventually(t, "u deleted", gone(st, "u"))
		// The full step's list comes from a cache a little behind the first
		// sweep's watch: it still has u, and its watch delivers the delete
		// after.
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("u", "ns", "u", "5", 1))
			s.Upsert(Obj("v", "ns", "v", "6", 2))
		})
		Eventually(t, "v upgraded", shows(st, "v", realtime.FidelityFull, "6"))
		if st.Get("u") != nil {
			t.Fatal("a deleted object came back from the next sweep's older list")
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.EndReplace("10")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
			s.Delete("u", "11")
		})
		Eventually(t, "retired", func() bool {
			return st.Status().Details == (realtime.Details{}) && st.Status().State == realtime.StateLive
		})
		var shown []string
		for _, c := range rec.Changes() {
			if c.New != nil && c.New.UID == "u" {
				shown = append(shown, c.New.ResourceVersion)
			}
		}
		if len(shown) > 0 || st.Get("u") != nil {
			t.Fatalf("the deleted object was shown again: %v", shown)
		}
	})

	t.Run("plan: a tombstone no step contradicts expires after RetireTimeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// The Helm step stays quiet (its watermark at 5), so watermarks never
			// pass the non-Helm step's delete at 10; only the timeout ends it.
			setup := func(t *testing.T) (*StoresFixture, realtime.Store) {
				f, st := fixture(t, secrets)
				f.Snapshot(key, HelmRef, "5")
				f.Snapshot(key, NonHelmRef, "5", full("u", "web", "6", 1))
				Eventually(t, "loaded", func() bool { return st.Get("u") != nil })
				f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.Delete("u", "10") })
				Eventually(t, "deleted", gone(st, "u"))
				return f, st
			}
			lagging := func(f *StoresFixture) {
				f.PushStep(key, HelmRef, func(s realtime.Sink) { s.Upsert(helm("u", "web", "8")) })
			}
			f, st := setup(t)
			lagging(f)
			f.Fence(st, key, HelmRef)
			if st.Get("u") != nil {
				t.Fatal("an older state of a deleted object resurfaced within RetireTimeout")
			}
			g, gst := setup(t)
			time.Sleep(planRetireTimeout + 500*time.Millisecond)
			lagging(g)
			Eventually(t, "the tombstone expired: a later state of the UID is shown", func() bool { return gst.Get("u") != nil })
		})
	})

	t.Run("plan: a tombstone outlives RetireTimeout while a step below it still lists", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// The full step's list (a snapshot at 10) runs longer than
			// RetireTimeout; x is deleted at 20 meanwhile, and the list then
			// reaches x as it was at 5.
			f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
			f.Snapshot(key, FirstStep, "10", MetaObj("x", "ns", "x", "5"), MetaObj("y", "ns", "y", "6"))
			Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
			f.PushStep(key, FullStep, func(s realtime.Sink) {
				s.BeginReplace()
				s.Upsert(Obj("y", "ns", "y", "6", 1))
			})
			f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Delete("x", "20") })
			Eventually(t, "x deleted", gone(st, "x"))
			time.Sleep(planRetireTimeout + 500*time.Millisecond)
			rec := NewRecorder(t)
			_, cancel := st.Subscribe(rec)
			defer cancel()
			f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("x", "ns", "x", "5", 1)) })
			f.Fence(st, key, FullStep)
			if st.Get("x") != nil || everShown(rec, "x") {
				t.Fatal("a deleted object came back from a list that ran longer than RetireTimeout")
			}
		})
	})

	t.Run("plan: the first sweep's later states of a UID a step shows are dropped", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("b", "ns", "b", "5"))
		Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("b", "ns", "b", "5", 1))
			s.EndReplace("10")
		})
		Eventually(t, "b in full", shows(st, "b", realtime.FidelityFull, "5"))
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Upsert(MetaObj("b", "ns", "b", "7")) })
		f.Fence(st, key, FirstStep)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		// The step relists without b (deleted; the first sweep's delete is
		// still on its way): b goes, and the first sweep's later state is not
		// shown in its place.
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.EndReplace("11")
		})
		f.Fence(st, key, FullStep)
		if st.Get("b") != nil || everShown(rec, "b") {
			t.Fatal("the first sweep's later state of b came back when the step let b go")
		}
	})

	t.Run("plan: an expired tombstone a list held goes when that list ends", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
			f.Snapshot(key, FirstStep, "10", MetaObj("x", "ns", "x", "5"), MetaObj("y", "ns", "y", "6"))
			Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
			f.PushStep(key, FullStep, func(s realtime.Sink) {
				s.BeginReplace()
				s.Upsert(Obj("y", "ns", "y", "6", 1))
			})
			f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Delete("x", "20") })
			Eventually(t, "x deleted", gone(st, "x"))
			time.Sleep(planRetireTimeout + 500*time.Millisecond)
			// The list ends without moving the step's watermark; nothing else
			// happens to x until a later state of it.
			f.PushStep(key, FullStep, func(s realtime.Sink) {
				s.EndReplace("6")
				s.Upsert(Obj("x", "ns", "x", "5", 1))
			})
			Eventually(t, "the tombstone went with the list's end", func() bool { return st.Get("x") != nil })
		})
	})

	t.Run("plan: a hidden step entry leaves the first sweep's newer one shown", func(t *testing.T) {
		// u moves into the Helm step and back out (A, B, A); the first sweep
		// sees its newest state, and the full step's list, taken before the
		// moves, delivers its oldest, which the Helm step's delete hides.
		f, st := fixture(t, SecretsPlan(true, realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "9", MetaObj("u", "ns", "u", "5"))
		Eventually(t, "steps started", func() bool {
			return f.Sources.StartedStep(key, HelmRef) == 1 && f.Sources.StartedStep(key, NonHelmRef) == 1
		})
		f.Snapshot(key, HelmRef, "12", helm("u", "u", "10"))
		Eventually(t, "u in the Helm step", shows(st, "u", realtime.FidelityMetadata, "10"))
		f.PushStep(key, HelmRef, func(s realtime.Sink) { s.Delete("u", "15") })
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Upsert(MetaObj("u", "ns", "u", "15")) })
		Eventually(t, "the first sweep's newest state", shows(st, "u", realtime.FidelityMetadata, "15"))
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(full("u", "u", "5", 1))
		})
		f.Fence(st, key, NonHelmRef)
		if !shows(st, "u", realtime.FidelityMetadata, "15")() {
			t.Fatal("a step entry the tombstone hides removed the first sweep's newer one")
		}
	})

	t.Run("plan: a list that failed holds no tombstone", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// The Helm step's list fails before it ends (a timeout, a 403) and
			// keeps failing; the tombstone of the non-Helm step's delete still
			// expires: a retry lists again from after the delete.
			f, st := fixture(t, secrets)
			f.PushStep(key, HelmRef, func(s realtime.Sink) {
				s.BeginReplace()
				s.SetStatus(realtime.Status{State: realtime.StateError, Message: "list timed out"})
			})
			f.Snapshot(key, NonHelmRef, "5", full("u", "web", "6", 1))
			Eventually(t, "loaded", func() bool { return st.Get("u") != nil })
			f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.Delete("u", "10") })
			Eventually(t, "deleted", gone(st, "u"))
			time.Sleep(planRetireTimeout + 500*time.Millisecond)
			f.PushStep(key, HelmRef, func(s realtime.Sink) { s.Upsert(helm("u", "web", "8")) })
			Eventually(t, "the tombstone expired although the step's list never ended", func() bool { return st.Get("u") != nil })
		})
	})

	t.Run("plan: with one step a delete hides nothing (as before plans)", func(t *testing.T) {
		f, st := fixture(t, realtime.DefaultPlan())
		f.Live(key, [4]string{"u", "ns", "u", "5"})
		f.Push(key, func(s realtime.Sink) {
			s.Delete("u", "9")
			s.Upsert(Obj("u", "ns", "u", "5", 1))
		})
		Eventually(t, "upserted after its delete", func() bool { return st.Get("u") != nil })
	})

	t.Run("plan: across steps the newer of two UIDs with one name stays", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("old", "ns", "web", "5"))
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("old", "ns", "web", "5", 1))
		})
		Eventually(t, "old upgraded", shows(st, "old", realtime.FidelityFull, "5"))
		// The first sweep relists after web was recreated; its diff removes
		// old without a resourceVersion, and new arrives.
		f.Snapshot(key, FirstStep, "21", MetaObj("new", "ns", "web", "20"))
		Eventually(t, "new replaces old", func() bool {
			r := st.GetByName("ns", "web")
			return r != nil && r.UID == "new" && st.Get("old") == nil
		})
		// The full step still lags: a late state of old stays hidden.
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("old", "ns", "web", "6", 1)) })
		f.Fence(st, key, FullStep)
		if r := st.GetByName("ns", "web"); r == nil || r.UID != "new" || st.Get("old") != nil {
			t.Fatal("an older UID took a name back from a newer one")
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.Delete("old", "19")
			s.Upsert(Obj("new", "ns", "web", "20", 2))
			s.EndReplace("21")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "new in full", shows(st, "new", realtime.FidelityFull, "20"))

		// The full step's list is older than the first sweep's: the deleted UID
		// arrives after the recreated one, without a delete before it.
		g, gst := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		g.Snapshot(key, FirstStep, "21", MetaObj("new", "ns", "web", "20"))
		g.PushStep(key, FullStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("old", "ns", "web", "5", 1))
		})
		g.Fence(gst, key, FullStep)
		if r := gst.GetByName("ns", "web"); r == nil || r.UID != "new" || gst.Get("old") != nil {
			t.Fatal("an older UID from another step took the name of a newer one")
		}
		// The loser keeps its tombstone: once the winner is deleted too, a
		// late state of the loser has no name to lose to and must stay
		// hidden.
		g.PushStep(key, FirstStep, func(s realtime.Sink) { s.Delete("new", "25") })
		Eventually(t, "new deleted", gone(gst, "new"))
		g.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("old", "ns", "web", "6", 1)) })
		g.Fence(gst, key, FullStep)
		if gst.Get("old") != nil {
			t.Fatal("the losing UID of a name came back without its tombstone")
		}
	})

	t.Run("plan: the full steps start once the first sweep is done; then it retires", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
			first, err := f.Sources.LatestStep(key, FirstStep)
			must(t, err)
			if f.Sources.StartedStep(key, FullStep) != 0 {
				t.Fatal("the full step started with the first sweep")
			}
			f.PushStep(key, FirstStep, func(s realtime.Sink) {
				s.BeginReplace()
				s.Upsert(MetaObj("a", "ns", "a", "5"))
				s.Upsert(MetaObj("b", "ns", "b", "6"))
				s.SetStatus(realtime.Status{State: realtime.StateSyncing, Expected: 4})
			})
			Eventually(t, "first sweep progress", func() bool {
				s := st.Status()
				return s.Loaded == 2 && s.Expected == 4 && s.State == realtime.StateSyncing
			})
			Never(t, "full step before the first sweep is done", 30*time.Millisecond, func() bool { return f.Sources.StartedStep(key, FullStep) > 0 })
			f.PushStep(key, FirstStep, func(s realtime.Sink) {
				s.Upsert(MetaObj("c", "ns", "c", "7"))
				s.EndReplace("10")
				s.SetStatus(realtime.Status{State: realtime.StateLive})
				// Created after the first list.
				s.Upsert(MetaObj("d", "ns", "d", "12"))
				s.Upsert(MetaObj("e", "ns", "e", "13"))
				s.Upsert(MetaObj("h", "ns", "h", "15"))
				s.Upsert(MetaObj("g", "ns", "g", "17"))
			})
			Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
			Eventually(t, "LIVE with every row pending", func() bool {
				s := st.Status()
				return s.State == realtime.StateLive && s.Details == realtime.Details{Pending: 7}
			})
			rec := NewRecorder(t)
			_, cancel := st.Subscribe(rec)
			defer cancel()
			// The full step lists at 11: a and c (b was deleted before it, and the
			// first sweep's watch has not said so); d and e came later.
			f.Snapshot(key, FullStep, "11", Obj("a", "ns", "a", "5", 1), Obj("c", "ns", "c", "7", 3))
			Eventually(t, "retired", func() bool { return st.Status().Details == (realtime.Details{}) })
			// Checked at once: RetireTimeout runs from here.
			for u, rv := range map[string]string{"d": "12", "e": "13", "h": "15", "g": "17"} {
				if !shows(st, u, realtime.FidelityMetadata, rv)() {
					t.Fatalf("%s, newer than the step's list, did not survive retirement", u)
				}
			}
			if st.Get("b") != nil {
				t.Fatal("an entry not newer than the step's list survived retirement")
			}
			Eventually(t, "first sweep stopped", first.Stopped)
			// d: delivered by the step.
			f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("d", "ns", "d", "12", 4)) })
			Eventually(t, "d delivered", shows(st, "d", realtime.FidelityFull, "12"))
			// e: the step's watch passes 13 without it, so it was deleted.
			f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(Obj("x", "ns", "x", "13", 5)) })
			Eventually(t, "e dropped once the watch passed it", gone(st, "e"))
			// h: a delete in the step's watch passes 15 too; well before
			// RetireTimeout, which would drop it anyway.
			f.PushStep(key, FullStep, func(s realtime.Sink) { s.Delete("x", "16") })
			for start := time.Now(); st.Get("h") != nil; time.Sleep(time.Millisecond) {
				if time.Since(start) > planRetireTimeout/4 {
					t.Fatal("h not dropped once a delete in the step's watch passed it")
				}
			}
			if st.Get("g") == nil {
				t.Fatal("g dropped before RetireTimeout")
			}
			if everGone(rec, "d") {
				t.Fatal("a row created during the sweep disappeared before the step delivered it")
			}
			// g: neither; dropped after RetireTimeout.
			deadline := time.Now().Add(planRetireTimeout + 10*time.Second)
			for st.Get("g") != nil {
				if time.Now().After(deadline) {
					t.Fatal("g not dropped after RetireTimeout")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	})

	t.Run("plan: a first sweep that cannot load starts no step", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden, Message: "no"}) })
		Eventually(t, "forbidden", func() bool { return st.Status().State == realtime.StateForbidden })
		Never(t, "a step after a refused first sweep", 50*time.Millisecond, func() bool { return f.Sources.StartedStep(key, FullStep) > 0 })
	})

	t.Run("plan: a step beats the first sweep at equal fidelity", func(t *testing.T) {
		f, st := fixture(t, SecretsPlan(true, realtime.FullSweepOnDemand))
		f.Snapshot(key, FirstStep, "10", MetaObj("h1", "ns", "h1", "6"))
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		Eventually(t, "from the metadata step", func() bool {
			r := st.Get("h1")
			if r == nil {
				return false
			}
			typ, _ := r.Cell("type")
			keys, _ := r.Cell("Keys")
			return typ.Str() == HelmType && keys == realtime.IntCell(1)
		})
		// A newer event of the first sweep does not take it back.
		f.PushStep(key, FirstStep, func(s realtime.Sink) { s.Upsert(MetaObj("h1", "ns", "h1", "8")) })
		f.Fence(st, key, FirstStep)
		if typ, _ := st.Get("h1").Cell("type"); typ.Str() != HelmType {
			t.Fatal("the first sweep's entry won over a step's at equal fidelity")
		}
	})

	t.Run("plan: an unparsable resourceVersion with several steps restarts by the default plan", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		helmSrc, err := f.Sources.LatestStep(key, HelmRef)
		must(t, err)
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.Upsert(full("n1", "n1", "a5", 1)) })
		Eventually(t, "default step started", func() bool { return f.Sources.Started(key) == 1 })
		Eventually(t, "the plan's steps stopped", helmSrc.Stopped)
		if st.Get("n1") != nil {
			t.Fatal("an object with an unparsable resourceVersion was committed under a plan")
		}
		f.Snapshot(key, FullStep, "b1", full("n1", "n1", "a5", 1), TypedObj("h1", "ns", "h1", "b6", HelmType, 0, realtime.FidelityFull))
		Eventually(t, "loaded by the default plan", func() bool { return st.Get("n1") != nil && st.Get("h1") != nil })
		f.Plans.Set(key.Context, gvr, SecretsPlan(false, realtime.FullSweepAlways))
		Never(t, "the plan again", 50*time.Millisecond, func() bool { return f.Sources.StartedStep(key, NonHelmRef) > 1 })

		// Under a first sweep, the review's case: names and retirement would
		// compare such versions; the Store restarts instead.
		g, gst := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		g.Snapshot(key, FirstStep, "a", MetaObj("old", "ns", "web", "a5"))
		Eventually(t, "restarted by the default plan", func() bool { return g.Sources.StartedStep(key, FirstStep) == 1 && gst.Get("old") == nil })
		g.Snapshot(key, FullStep, "a21", Obj("new", "ns", "web", "a20", 1))
		Eventually(t, "the live object, in full", func() bool {
			r := gst.GetByName("ns", "web")
			return r != nil && r.UID == "new" && r.Fidelity() == realtime.FidelityFull
		})
	})

	t.Run("plan: relisting one step leaves the others alone; status is the worst step", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, NonHelmRef, "10", full("n1", "n1", "5", 1), full("n2", "n2", "5", 2))
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		Eventually(t, "loaded", func() bool { return len(uids(st, "n1", "n2", "h1")) == 3 && st.Status().State == realtime.StateLive })
		h1 := st.Get("h1")
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateRelisting})
			s.BeginReplace()
			s.Upsert(full("n1", "n1", "5", 1))
		})
		Eventually(t, "relisting", func() bool { return st.Status().State == realtime.StateRelisting })
		f.PushStep(key, HelmRef, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateDisconnected}) })
		Eventually(t, "the worst step's state", func() bool { return st.Status().State == realtime.StateDisconnected })
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) {
			s.EndReplace("11")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "n2 reconciled", gone(st, "n2"))
		if st.Get("h1") != h1 {
			t.Fatal("relisting one step touched another step's Record")
		}
		f.Snapshot(key, HelmRef, "12", helm("h1", "h1", "6"))
		Eventually(t, "both live again", func() bool { return st.Status().State == realtime.StateLive })
		if st.Get("h1") != h1 {
			t.Fatal("an unchanged object was recommitted by its own step's relist")
		}
	})

	t.Run("plan: status follows the first sweep, details exact and monotone, never ahead of changes", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		check := &detailsListener{t: t, recs: map[string]*realtime.Record{}}
		snap, cancel := st.Subscribe(check)
		defer cancel()
		check.init(snap)
		const n = 40
		var metas, fulls []*unstructured.Unstructured
		for i := range n {
			u := fmt.Sprintf("u%02d", i)
			metas = append(metas, MetaObj(u, "ns", u, "5"))
			fulls = append(fulls, Obj(u, "ns", u, "5", int64(i)))
		}
		f.Snapshot(key, FirstStep, "10", metas...)
		Eventually(t, "details pending", func() bool { return st.Status().Details == realtime.Details{Pending: n} })
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.BeginReplace() })
		for i, o := range fulls {
			f.PushStep(key, FullStep, func(s realtime.Sink) { s.Upsert(o) })
			if i%10 == 9 {
				Eventually(t, "exact details", func() bool {
					d := st.Status().Details
					return d.Loaded == int64(i+1) && d.Pending == int64(n-i-1) && st.Status().State == realtime.StateLive
				})
			}
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.EndReplace("11")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "details zero after retirement", func() bool { return st.Status().Details == (realtime.Details{}) })
		Eventually(t, "the last status delivered is the Store's", func() bool { return check.last() == st.Status() })
		check.verify()
	})

	t.Run("plan: a failing full step shows in Details, not in the Store's state", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateSyncing}) })
		f.Fence(st, key, FullStep)
		if d := st.Status().Details; d.State != realtime.StateUnspecified || d.Message != "" {
			t.Fatalf("a full step loading as usual is trouble: %+v", d)
		}
		f.PushStep(key, FullStep, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateError, Message: "list timed out"})
		})
		Eventually(t, "trouble in Details", func() bool {
			s := st.Status()
			return s.State == realtime.StateLive && s.Details.State == realtime.StateError && s.Details.Message == "list timed out" && s.Details.Pending == 1
		})
		f.PushStep(key, FullStep, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateSyncing}) })
		Eventually(t, "cleared", func() bool { return st.Status().Details.State == realtime.StateUnspecified })
	})

	t.Run("plan: Details.State covers metadata steps; done steps are no trouble", func(t *testing.T) {
		f, st := fixture(t, SecretsPlan(true, realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("h1", "ns", "h1", "5"), MetaObj("n1", "ns", "n1", "5"))
		Eventually(t, "steps started", func() bool {
			return f.Sources.StartedStep(key, HelmRef) == 1 && f.Sources.StartedStep(key, NonHelmRef) == 1
		})
		// The full step is done but relists, then polls: no trouble while
		// the metadata step still loads as usual.
		for _, state := range []realtime.SourceState{realtime.StateRelisting, realtime.StatePolling} {
			f.PushStep(key, NonHelmRef, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: state, Message: "fine"}) })
			f.Fence(st, key, NonHelmRef)
			if d := st.Status().Details; d.State != realtime.StateUnspecified || d.Message != "" || d.Pending == 0 {
				t.Fatalf("a %s step reported as trouble: %+v", realtime.StateName(state), d)
			}
		}
		// A failing metadata step holds Helm Secrets pending: trouble.
		f.PushStep(key, HelmRef, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateError, Message: "boom"}) })
		Eventually(t, "a failing metadata step in Details", func() bool {
			s := st.Status()
			return s.State == realtime.StateLive && s.Details.State == realtime.StateError && s.Details.Message == "boom" && s.Details.Pending > 0
		})
	})

	t.Run("plan: a restart keeps the demand", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepOnDemand))
		Eventually(t, "waiting for demand", func() bool { return st.Status().Details.OnDemand })
		st.Upgrade()
		Eventually(t, "demand taken", func() bool { return !st.Status().Details.OnDemand })
		// A change of steps restarts the Store before its first sweep loads.
		f.Plans.Set(key.Context, gvr, SecretsPlan(true, realtime.FullSweepOnDemand))
		Eventually(t, "restarted with the new first sweep", func() bool { return f.Sources.StartedStep(key, FirstStep) == 2 })
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "the full step starts without a new Upgrade", func() bool { return f.Sources.StartedStep(key, NonHelmRef) == 1 })
	})

	t.Run("plan: a step refused on a relist restarts the Store by the default plan", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, NonHelmRef, "10", full("n1", "n1", "5", 1))
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		Eventually(t, "loaded", func() bool {
			return st.Get("n1") != nil && st.Get("h1") != nil && st.Status().State == realtime.StateLive
		})
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateRelisting})
			s.SetStatus(realtime.Status{State: realtime.StateInvalidQuery, Message: "field label not supported: type"})
		})
		Eventually(t, "default step started", func() bool { return f.Sources.Started(key) == 1 })
		Eventually(t, "rows dropped for the relist", func() bool { return st.Get("n1") == nil && st.Get("h1") == nil })
		f.Snapshot(key, FullStep, "11", full("n1", "n1", "5", 1))
		Eventually(t, "relisted by the default plan", func() bool { return st.Get("n1") != nil })
	})

	t.Run("plan: one step with an unparsable resourceVersion restarts nothing", func(t *testing.T) {
		f, st := fixture(t, realtime.DefaultPlan())
		f.Live(key, [4]string{"a", "ns", "a", "a1"})
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("b", "ns", "b", "a2", 1)) })
		f.Fence(st, key, FullStep)
		if st.Get("a") == nil || st.Get("b") == nil || len(f.Sources.All(key)) != 1 {
			t.Fatalf("a Store with one step restarted for a resourceVersion it never compares (Sources %d)", len(f.Sources.All(key)))
		}
	})

	t.Run("plan: Upgrade from inside a callback of the Store", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepOnDemand))
		l := &upgradeOnStatus{st: st}
		_, cancel := st.Subscribe(l)
		defer cancel()
		// A Store whose Upgrade waits for its own committer would deadlock
		// here; the push runs aside so the test fails instead of hanging.
		go func() {
			if src, err := f.Sources.LatestStep(key, FirstStep); err == nil {
				_ = src.Do(func(s realtime.Sink) {
					s.BeginReplace()
					s.Upsert(MetaObj("a", "ns", "a", "5"))
					s.EndReplace("10")
					s.SetStatus(realtime.Status{State: realtime.StateLive})
				})
			}
		}()
		Eventually(t, "the full step started by an Upgrade from OnStatus", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
	})

	t.Run("plan: on demand, full steps start only after Upgrade, once", func(t *testing.T) {
		f, st := fixture(t, SecretsPlan(true, realtime.FullSweepOnDemand))
		st.Upgrade()
		Never(t, "a step before the first sweep is done", 30*time.Millisecond, func() bool {
			return f.Sources.StartedStep(key, HelmRef)+f.Sources.StartedStep(key, NonHelmRef) > 0
		})
		f2, st2 := fixture(t, SecretsPlan(true, realtime.FullSweepOnDemand))
		f2.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "the metadata step starts at once", func() bool { return f2.Sources.StartedStep(key, HelmRef) == 1 })
		Eventually(t, "details on demand", func() bool { return st2.Status().Details == realtime.Details{Pending: 1, OnDemand: true} })
		Never(t, "the full step without demand", 30*time.Millisecond, func() bool { return f2.Sources.StartedStep(key, NonHelmRef) > 0 })
		Eventually(t, "LIVE while waiting for demand", func() bool { return st2.Status().State == realtime.StateLive })
		st2.Upgrade()
		st2.Upgrade()
		Eventually(t, "the full step on demand", func() bool { return f2.Sources.StartedStep(key, NonHelmRef) == 1 })
		Eventually(t, "no longer on demand", func() bool { return !st2.Status().Details.OnDemand })
		st2.Upgrade()
		Never(t, "a second full step", 30*time.Millisecond, func() bool { return f2.Sources.StartedStep(key, NonHelmRef) > 1 })
		// The Upgrade before the first sweep was done is remembered.
		f.Snapshot(key, FirstStep, "10")
		Eventually(t, "remembered demand", func() bool { return f.Sources.StartedStep(key, NonHelmRef) == 1 })
	})

	t.Run("plan: auto waits for demand only above its limit", func(t *testing.T) {
		for _, tc := range []struct {
			objects int
			demand  bool
		}{{2, false}, {3, true}} {
			f := NewPlanStoresFixture(t, newStores, PlanStoresOptions{AutoLimit: 2})
			f.Plans.Set(key.Context, gvr, MetadataFirstPlan(realtime.FullSweepAuto))
			st, _ := f.Acquire(key)
			var objs []*unstructured.Unstructured
			for i := range tc.objects {
				objs = append(objs, MetaObj(fmt.Sprint(i), "ns", fmt.Sprint(i), "5"))
			}
			f.Snapshot(key, FirstStep, "10", objs...)
			if tc.demand {
				Eventually(t, "on demand above the limit", func() bool { return st.Status().Details.OnDemand })
				Never(t, "full step above the limit", 30*time.Millisecond, func() bool { return f.Sources.StartedStep(key, FullStep) > 0 })
				st.Upgrade()
			}
			Eventually(t, "full step", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		}
	})

	t.Run("plan: settings changes reach a started Store only as an Upgrade", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepOnDemand))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "on demand", func() bool { return st.Status().Details.OnDemand })
		first, err := f.Sources.LatestStep(key, FirstStep)
		must(t, err)
		// fullSweep changed to always: an Upgrade, nothing restarts.
		f.Plans.Set(key.Context, gvr, MetadataFirstPlan(realtime.FullSweepAlways))
		Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		if first.Stopped() || f.Sources.StartedStep(key, FirstStep) != 1 || st.Get("a") == nil {
			t.Fatal("a settings change restarted the Store")
		}

		g, gst := fixture(t, MetadataFirstPlan(realtime.FullSweepOnDemand))
		g.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "on demand", func() bool { return gst.Status().Details.OnDemand })
		// Metadata first turned off: an Upgrade; the first sweep retires as
		// usual once the full step has loaded.
		g.Plans.Set(key.Context, gvr, realtime.DefaultPlan())
		Eventually(t, "full step started", func() bool { return g.Sources.StartedStep(key, FullStep) == 1 })
		g.Snapshot(key, FullStep, "11", Obj("a", "ns", "a", "5", 1))
		Eventually(t, "retired", func() bool {
			return gst.Status().Details == (realtime.Details{}) && shows(gst, "a", realtime.FidelityFull, "5")()
		})

		// Metadata first turned on for a loaded Store: nothing.
		h, hst := fixture(t, realtime.DefaultPlan())
		h.Live(key, [4]string{"a", "ns", "a", "5"})
		h.Plans.Set(key.Context, gvr, MetadataFirstPlan(realtime.FullSweepAlways))
		Never(t, "a first sweep on a started Store", 50*time.Millisecond, func() bool { return h.Sources.StartedStep(key, FirstStep) > 0 })
		if h.Sources.Started(key) != 1 || hst.Get("a") == nil {
			t.Fatal("turning metadata first on restarted a started Store")
		}
	})

	t.Run("plan: a change of a started Store's steps restarts it", func(t *testing.T) {
		f, st := fixture(t, realtime.DefaultPlan())
		f.Live(key, [4]string{"n1", "ns", "n1", "5"})
		old, err := f.Sources.Latest(key)
		must(t, err)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Plans.Set(key.Context, gvr, secrets)
		Eventually(t, "old step stopped", old.Stopped)
		Eventually(t, "restarted: rows dropped, SYNCING", func() bool {
			return st.Get("n1") == nil && everGone(rec, "n1") && st.Status().State == realtime.StateSyncing
		})
		Eventually(t, "new steps", func() bool {
			return f.Sources.StartedStep(key, NonHelmRef) == 1 && f.Sources.StartedStep(key, HelmRef) == 1
		})
		f.Snapshot(key, NonHelmRef, "11", full("n1", "n1", "5", 1))
		f.Snapshot(key, HelmRef, "11")
		Eventually(t, "relisted", func() bool { return st.Get("n1") != nil && st.Status().State == realtime.StateLive })
	})

	t.Run("plan: a step refused with 400 restarts the Store by the default plan", func(t *testing.T) {
		f, st := fixture(t, secrets)
		f.Snapshot(key, HelmRef, "10", helm("h1", "h1", "6"))
		helmSrc, err := f.Sources.LatestStep(key, HelmRef)
		must(t, err)
		f.PushStep(key, NonHelmRef, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateInvalidQuery, Message: "field label not supported: type"})
		})
		Eventually(t, "default step started", func() bool { return f.Sources.Started(key) == 1 })
		Eventually(t, "the plan's other step stopped", helmSrc.Stopped)
		if s := st.Status().State; s == realtime.StateInvalidQuery {
			t.Fatal("the refused step's state reached the Store")
		}
		f.Snapshot(key, FullStep, "11", full("n1", "n1", "5", 1), TypedObj("h1", "ns", "h1", "6", HelmType, 0, realtime.FidelityFull))
		Eventually(t, "live on the default plan", func() bool {
			s := st.Status()
			return s.State == realtime.StateLive && s.Details == (realtime.Details{}) && shows(st, "h1", realtime.FidelityFull, "6")()
		})
		f.Plans.Set(key.Context, gvr, SecretsPlan(false, realtime.FullSweepAlways))
		Never(t, "the refused plan again", 50*time.Millisecond, func() bool { return f.Sources.StartedStep(key, NonHelmRef) > 1 })

		g, gst := fixture(t, realtime.DefaultPlan())
		g.Push(key, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateInvalidQuery, Message: "bad"}) })
		Eventually(t, "with the default plan the state passes through", func() bool { return gst.Status().State == realtime.StateInvalidQuery })
	})

	t.Run("plan: an invalid plan is replaced by the default", func(t *testing.T) {
		f, _ := fixture(t, realtime.LoadPlan{Steps: []realtime.LoadStep{{FieldSelector: "type=a", Fidelity: realtime.FidelityFull}}})
		Eventually(t, "default step", func() bool { return f.Sources.Started(key) == 1 })
		if len(f.Sources.All(key)) != 1 {
			t.Fatalf("Sources %v", f.Sources.All(key))
		}
	})

	t.Run("plan: Stores keyed with a field selector ignore plans", func(t *testing.T) {
		f := NewPlanStoresFixture(t, newStores, PlanStoresOptions{})
		f.Plans.Set(key.Context, gvr, SecretsPlan(true, realtime.FullSweepAlways))
		calls := f.Plans.Calls()
		for _, k := range []realtime.SourceKey{
			{Context: "c", GVR: gvr, FieldSelector: "spec.nodeName=n1"},
			realtime.SingleObjectKey(realtime.ObjectRef{Context: "c", GVR: gvr, Namespace: "ns", Name: "web"}),
		} {
			st, _ := f.Acquire(k)
			Eventually(t, "default step", func() bool { return f.Sources.Started(k) == 1 })
			Never(t, "another step", 30*time.Millisecond, func() bool { return len(f.Sources.All(k)) > 1 })
			f.Live(k, [4]string{"u", "ns", "web", "1"})
			if r := st.Get("u"); r == nil || r.MetadataOnly {
				t.Fatal("not a full Record")
			}
		}
		if f.Plans.Calls() != calls {
			t.Fatal("a Store with a field selector asked for a plan")
		}
	})

	t.Run("plan: a column-set change reprojects metadata Records as metadata", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "a", func() bool { return st.Get("a") != nil })
		f.Proj.SetColumns(gvr, append(slices.Clone(planColumns), "status.phase", "metadata.uid"))
		Eventually(t, "backfilled", func() bool {
			r := st.Get("a")
			c, ok := r.Cell("metadata.uid")
			return ok && c.Str() == "a" && cellKind(r, "status.phase") == realtime.CellPending && r.MetadataOnly
		})
	})

	t.Run("plan: a column-set change reprojects entries kept after retirement", func(t *testing.T) {
		f, st := fixture(t, MetadataFirstPlan(realtime.FullSweepAlways))
		f.PushStep(key, FirstStep, func(s realtime.Sink) {
			s.BeginReplace()
			s.EndReplace("10")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
			// Created after the full step's list: kept at retirement.
			s.Upsert(MetaObj("k", "ns", "k", "12"))
		})
		Eventually(t, "full step started", func() bool { return f.Sources.StartedStep(key, FullStep) == 1 })
		f.Snapshot(key, FullStep, "11")
		Eventually(t, "retired, k kept", func() bool {
			return st.Status().Details == (realtime.Details{}) && shows(st, "k", realtime.FidelityMetadata, "12")()
		})
		f.Proj.SetColumns(gvr, append(slices.Clone(planColumns), "metadata.uid"))
		Eventually(t, "the kept entry reprojected", func() bool {
			r := st.Get("k")
			if r == nil {
				return false
			}
			c, ok := r.Cell("metadata.uid")
			return ok && c.Str() == "k" && r.MetadataOnly
		})
	})

	t.Run("plan: rows-only keeps cells of both fidelities and no bytes", func(t *testing.T) {
		f := NewPlanStoresFixture(t, newStores, PlanStoresOptions{RowsOnly: true})
		f.Plans.Set(key.Context, gvr, MetadataFirstPlan(realtime.FullSweepAlways))
		st, _ := f.Acquire(key)
		f.Snapshot(key, FirstStep, "10", MetaObj("a", "ns", "a", "5"))
		Eventually(t, "metadata Record", func() bool { r := st.Get("a"); return r != nil && r.MetadataOnly })
		if r := st.Get("a"); !r.Object.None() || r.Fidelity() != realtime.FidelityNone || cellKind(r, "spec.n") != realtime.CellPending {
			t.Fatalf("rows-only metadata Record: object %d bytes, fidelity %d, spec.n %d", r.Object.Len(), r.Fidelity(), cellKind(r, "spec.n"))
		}
		f.Snapshot(key, FullStep, "11", Obj("a", "ns", "a", "5", 4))
		Eventually(t, "full Record", func() bool {
			r := st.Get("a")
			return r != nil && !r.MetadataOnly && cellKind(r, "spec.n") == realtime.CellInt
		})
		if r := st.Get("a"); !r.Object.None() {
			t.Fatal("rows-only kept object bytes")
		}
	})
}

// upgradeOnStatus calls the Store's Upgrade from inside OnStatus.
type upgradeOnStatus struct{ st realtime.Store }

func (upgradeOnStatus) OnChanges([]realtime.Change) {}
func (u *upgradeOnStatus) OnStatus(s realtime.Status) {
	if s.Details.OnDemand {
		u.st.Upgrade()
	}
}

// detailsListener checks, at every status a Store delivers, that its
// Details count no change not yet delivered (a status never overtakes its
// changes), and that they move one way while nothing is deleted.
type detailsListener struct {
	t    *testing.T
	mu   sync.Mutex
	recs map[string]*realtime.Record
	errs []string
	seen []realtime.Status
}

func (d *detailsListener) init(snap []*realtime.Record) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range snap {
		d.recs[r.UID] = r
	}
}

func (d *detailsListener) OnChanges(changes []realtime.Change) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range changes {
		if c.Old != nil {
			delete(d.recs, c.Old.UID)
		}
		if c.New != nil {
			d.recs[c.New.UID] = c.New
		}
	}
}

func (d *detailsListener) OnStatus(s realtime.Status) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Pending grows while the first sweep lists; once a step has delivered,
	// nothing is deleted here, so Loaded only rises and Pending only falls.
	if prev := len(d.seen); prev > 0 && s.Details != (realtime.Details{}) {
		p := d.seen[prev-1].Details
		if p.Loaded > 0 && (s.Details.Loaded < p.Loaded || s.Details.Pending > p.Pending) {
			d.errs = append(d.errs, fmt.Sprintf("details went back: %+v after %+v", s.Details, p))
		}
	}
	d.seen = append(d.seen, s)
	if s.Details == (realtime.Details{}) {
		return
	}
	var meta, full int64
	for _, r := range d.recs {
		if r.MetadataOnly {
			meta++
		} else {
			full++
		}
	}
	// Coalescing may deliver a status that trails the changes, never one
	// ahead of them: it counts no upgrade not yet delivered.
	if s.Details.Loaded > full || s.Details.Pending+s.Details.Loaded != meta+full {
		d.errs = append(d.errs, fmt.Sprintf("status %+v delivered with %d metadata and %d full Records", s.Details, meta, full))
	}
}

func (d *detailsListener) last() realtime.Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.seen) == 0 {
		return realtime.Status{}
	}
	return d.seen[len(d.seen)-1]
}

func (d *detailsListener) verify() {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.errs) > 0 {
		d.t.Fatal(d.errs)
	}
}
