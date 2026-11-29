package realtimetest

import (
	"context"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// RunObjectsConformance checks a realtime.Objects implementation: it serves
// from a warm Store when one covers the object and starts a single-object
// Store otherwise, follows the name across recreation, requires its cells,
// and calls back only for its object. newObjects builds one from deps (the
// reference Stores and the fake Projector).
func RunObjectsConformance(t *testing.T, newObjects func(*testing.T, ObjectsDeps) realtime.Objects) {
	RunObjectsConformanceWithStores(t, newObjects, newRefStores)
}

// RunObjectsConformanceWithStores runs the Objects suite over the Stores
// newStores builds instead of the reference Stores.
func RunObjectsConformanceWithStores(t *testing.T, newObjects func(*testing.T, ObjectsDeps) realtime.Objects, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	setup := func(t *testing.T) (*StoresFixture, realtime.Objects) {
		f := NewStoresFixture(t, newStores)
		return f, newObjects(t, ObjectsDeps{Stores: f.Stores, Projector: f.Proj})
	}
	ref := realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "a", Name: "web"}
	watch := func(t *testing.T, o realtime.Objects, cells ...string) (realtime.ObjectWatch, func()) {
		t.Helper()
		w, release, err := o.Watch(context.Background(), ref, cells)
		must(t, err)
		t.Cleanup(release)
		return w, release
	}

	t.Run("served from a warm Store without new API traffic", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"u1", "a", "web", "1"})
		w, _ := watch(t, o)
		rec, st := w.Current()
		if rec == nil || rec.UID != "u1" || st.State != realtime.StateLive {
			t.Fatalf("current %v %v", rec, st)
		}
		if len(f.Sources.Keys()) != 1 {
			t.Fatalf("started Sources %v", f.Sources.Keys())
		}
	})

	t.Run("a single-object Store when nothing covers it", func(t *testing.T) {
		f, o := setup(t)
		w, release := watch(t, o)
		key := ObjectKeyFor(ref)
		f.Live(key, [4]string{"u1", "a", "web", "1"})
		Eventually(t, "object", func() bool { r, _ := w.Current(); return r != nil })
		src, err := f.Sources.Latest(key)
		must(t, err)
		release()
		Eventually(t, "Store released", src.Stopped)
	})

	t.Run("follows the name and calls back only for its object", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"u1", "a", "web", "1"}, [4]string{"u2", "a", "other", "1"})
		w, _ := watch(t, o)
		calls := make(chan struct{}, 100)
		cancel := w.Subscribe(func() {
			_, _ = w.Current()
			calls <- struct{}{}
		})
		defer cancel()
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("u2", "a", "other", "2", 1)) })
		Never(t, "callback for another object", 50*time.Millisecond, func() bool { return len(calls) > 0 })
		f.Push(Key(""), func(s realtime.Sink) {
			s.Delete("u1")
			s.Upsert(Obj("u3", "a", "web", "3", 0))
		})
		Eventually(t, "recreated", func() bool { r, _ := w.Current(); return r != nil && r.UID == "u3" && len(calls) > 0 })
		f.Push(Key(""), func(s realtime.Sink) { s.Delete("u3") })
		Eventually(t, "gone", func() bool { r, _ := w.Current(); return r == nil })
	})

	t.Run("requires its cells for its lifetime; bad ids never fail it", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"u1", "a", "web", "1"})
		f.Proj.Offer("core.v1.pods", "metadata.uid")
		w, release := watch(t, o, "metadata.uid", "no.such.column", "cel:does not compile")
		if f.Proj.Required("core.v1.pods", "metadata.uid") != 1 {
			t.Fatal("cells not required")
		}
		Eventually(t, "cell backfilled", func() bool {
			r, _ := w.Current()
			if r == nil {
				return false
			}
			c, ok := r.Cell("metadata.uid")
			return ok && c.Str() == "u1"
		})
		if f.Proj.Columns("core.v1.pods").Has("no.such.column") {
			t.Fatal("an unknown id joined the column set")
		}
		release()
		if f.Proj.Required("core.v1.pods", "metadata.uid") != 0 {
			t.Fatal("cells not released")
		}
	})
}
