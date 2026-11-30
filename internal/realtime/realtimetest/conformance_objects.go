package realtimetest

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// RunObjectsConformance checks a realtime.Objects implementation: it serves
// from the Store covering the object, also while that Store still loads, and
// holds a single-object Store only by the rules on realtime.Objects; it
// follows the name across recreation, requires its cells, and calls back
// only for its object. newObjects builds one from deps (the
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
		w, release, err := o.Watch(context.Background(), ref, realtime.FidelityFull, cells)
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

	dedicated := ObjectKeyFor(ref)
	started := func(f *StoresFixture, key realtime.SourceKey) bool { return slices.Contains(f.Sources.Keys(), key) }
	syncing := func(f *StoresFixture, objs ...[4]string) {
		t.Helper()
		f.Push(Key(""), func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateSyncing})
			s.BeginReplace()
			for i, o := range objs {
				s.Upsert(Obj(o[0], o[1], o[2], o[3], int64(i)))
			}
		})
	}
	current := func(w realtime.ObjectWatch, uid, rv string, state realtime.SourceState) func() bool {
		return func() bool {
			r, st := w.Current()
			if uid == "" {
				return r == nil && st.State == state
			}
			return r != nil && r.UID == uid && r.ResourceVersion == rv && st.State == state
		}
	}

	t.Run("served from a covering Store whose first load still runs, and followed there", func(t *testing.T) {
		f, o := setup(t)
		cov, _ := f.Acquire(Key(""))
		var rows [][4]string
		for i := range 20 {
			rows = append(rows, [4]string{fmt.Sprintf("o%d", i), "a", fmt.Sprintf("row-%d", i), "1"})
		}
		syncing(f, append(rows, [4]string{"u1", "a", "web", "1"})...)
		Eventually(t, "loading", func() bool { return cov.GetByName("a", "web") != nil })
		w, _ := watch(t, o)
		if r, st := w.Current(); r == nil || r.UID != "u1" || st.State != realtime.StateSyncing {
			t.Fatalf("current %v %v", r, st)
		}
		// Clicking through the rows of the loading list starts nothing.
		for _, row := range rows {
			rw, release, err := o.Watch(context.Background(), realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "a", Name: row[2]}, realtime.FidelityFull, nil)
			must(t, err)
			if r, _ := rw.Current(); r == nil || r.UID != row[0] {
				t.Fatalf("%s: current %v", row[2], r)
			}
			release()
		}
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("u1", "a", "web", "2", 0)) })
		Eventually(t, "changed during the load", current(w, "u1", "2", realtime.StateSyncing))
		f.Push(Key(""), func(s realtime.Sink) {
			s.EndReplace("2")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "live", current(w, "u1", "2", realtime.StateLive))
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("u1", "a", "web", "3", 0)) })
		Eventually(t, "changed after the load", current(w, "u1", "3", realtime.StateLive))
		if keys := f.Sources.Keys(); len(keys) != 1 {
			t.Fatalf("started Sources %v", keys)
		}
	})

	t.Run("a covering Store still loading without the object: a dedicated Store until the covering one has it", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		syncing(f, [4]string{"o1", "a", "other", "1"})
		w, _ := watch(t, o)
		Eventually(t, "dedicated Store started", func() bool { return started(f, dedicated) })
		if r, st := w.Current(); r != nil || st.State != realtime.StateSyncing {
			t.Fatalf("current %v %v", r, st)
		}
		f.Live(dedicated, [4]string{"u1", "a", "web", "5"})
		Eventually(t, "served by the dedicated Store", current(w, "u1", "5", realtime.StateLive))
		src, err := f.Sources.Latest(dedicated)
		must(t, err)
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("u1", "a", "web", "4", 0)) })
		Never(t, "an older state from the covering Store", 50*time.Millisecond, func() bool { r, _ := w.Current(); return r == nil || r.ResourceVersion != "5" })
		if src.Stopped() {
			t.Fatal("the dedicated Store was released while it was ahead")
		}
		f.Push(Key(""), func(s realtime.Sink) { s.Upsert(Obj("u1", "a", "web", "5", 0)) })
		Eventually(t, "dedicated Store released once the covering one caught up", src.Stopped)
		Eventually(t, "served by the covering Store", current(w, "u1", "5", realtime.StateSyncing))
	})

	t.Run("missing: the dedicated Store answers during the covering load, the covering Store once loaded", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		syncing(f, [4]string{"o1", "a", "other", "1"})
		w, _ := watch(t, o)
		f.Live(dedicated)
		Eventually(t, "missing before the covering load ends", current(w, "", "", realtime.StateLive))
		src, err := f.Sources.Latest(dedicated)
		must(t, err)
		f.Push(Key(""), func(s realtime.Sink) {
			s.EndReplace("2")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "dedicated Store released", src.Stopped)
		Eventually(t, "missing", current(w, "", "", realtime.StateLive))
	})

	t.Run("the covering load ends without the object before the dedicated Store answers", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		syncing(f)
		w, _ := watch(t, o)
		src, err := f.Sources.Latest(dedicated)
		must(t, err)
		f.Push(Key(""), func(s realtime.Sink) {
			s.EndReplace("2")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "dedicated Store released", src.Stopped)
		Eventually(t, "missing", current(w, "", "", realtime.StateLive))
	})

	t.Run("a covering Store that turns FORBIDDEN hands over to a dedicated Store", func(t *testing.T) {
		f, o := setup(t)
		f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"u1", "a", "web", "1"})
		w, _ := watch(t, o)
		if started(f, dedicated) {
			t.Fatal("a dedicated Store next to a live covering Store that holds the object")
		}
		f.Push(Key(""), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
		Eventually(t, "dedicated Store started", func() bool { return started(f, dedicated) })
		f.Live(dedicated, [4]string{"u1", "a", "web", "2"})
		Eventually(t, "served by the dedicated Store", current(w, "u1", "2", realtime.StateLive))
	})

	t.Run("a covering Store in its grace period serves without a new Source", func(t *testing.T) {
		f, o := setup(t)
		_, release := f.Acquire(Key(""))
		f.Live(Key(""), [4]string{"u1", "a", "web", "1"})
		release()
		w, _ := watch(t, o)
		if r, _ := w.Current(); r == nil || r.UID != "u1" {
			t.Fatalf("current %v", r)
		}
		if keys := f.Sources.Keys(); len(keys) != 1 {
			t.Fatalf("started Sources %v", keys)
		}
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
			s.Delete("u1", "")
			s.Upsert(Obj("u3", "a", "web", "3", 0))
		})
		Eventually(t, "recreated", func() bool { r, _ := w.Current(); return r != nil && r.UID == "u3" && len(calls) > 0 })
		f.Push(Key(""), func(s realtime.Sink) { s.Delete("u3", "") })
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
