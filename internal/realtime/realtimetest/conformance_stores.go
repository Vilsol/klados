package realtimetest

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

const conformanceGrace = 50 * time.Millisecond

// StoresFixture is one Stores implementation under test with its fakes.
type StoresFixture struct {
	T       *testing.T
	Info    *ClusterInfo
	Harness ProjectorHarness
	// The scripted Projector; nil when the fixture runs a real one.
	Proj    *Projector
	Sources *Sources
	// Plans is what the Stores ask for plans (DefaultPlan until Set).
	Plans  *Plans
	Stores realtime.Stores
}

// NewStoresFixture builds fresh fakes, the scripted Projector, and the
// Stores under test.
func NewStoresFixture(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores) *StoresFixture {
	return NewStoresFixtureWith(t, newStores, FakeProjectorHarness(t))
}

// NewStoresFixtureWith is NewStoresFixture with the Projector of h.
func NewStoresFixtureWith(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores, h ProjectorHarness) *StoresFixture {
	return newStoresFixture(t, newStores, h, func(*StoresDeps) {})
}

func newStoresFixture(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores, h ProjectorHarness, opts func(*StoresDeps)) *StoresFixture {
	f := &StoresFixture{T: t, Info: NewClusterInfo(), Harness: h, Sources: NewSources(), Plans: NewPlans()}
	f.Proj, _ = h.Projector.(*Projector)
	deps := StoresDeps{Info: f.Info, Projector: h.Projector, Sources: f.Sources.Factory, Grace: conformanceGrace, Plans: f.Plans}
	opts(&deps)
	f.Stores = newStores(t, deps)
	return f
}

func (f *StoresFixture) needScripted(t *testing.T) {
	if f.Proj == nil {
		t.Skip("needs the scripted Projector")
	}
}

// Key is a pod key in context "c".
func Key(namespace string) realtime.SourceKey {
	return realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: namespace}
}

// Acquire acquires key and releases it at cleanup.
func (f *StoresFixture) Acquire(key realtime.SourceKey) (realtime.Store, func()) {
	f.T.Helper()
	st, release, err := f.Stores.Acquire(context.Background(), key)
	must(f.T, err)
	f.T.Cleanup(release)
	return st, release
}

// Push runs fn on key's Source goroutine.
func (f *StoresFixture) Push(key realtime.SourceKey, fn func(realtime.Sink)) {
	f.T.Helper()
	src, err := f.Sources.Latest(key)
	must(f.T, err)
	must(f.T, src.Do(fn))
}

// Live upserts objs as one snapshot and marks key LIVE.
func (f *StoresFixture) Live(key realtime.SourceKey, objs ...[4]string) {
	f.T.Helper()
	f.Push(key, func(s realtime.Sink) {
		s.BeginReplace()
		for i, o := range objs {
			s.Upsert(Obj(o[0], o[1], o[2], o[3], int64(i)))
		}
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	Eventually(f.T, "store live", func() bool { return f.Stores.Lookup(key) != nil })
}

func uids(st realtime.Store, all ...string) []string {
	var out []string
	for _, u := range all {
		if st.Get(u) != nil {
			out = append(out, u)
		}
	}
	return out
}

func codeOf(err error) realtime.ErrorCode {
	if err == nil {
		return realtime.CodeUnspecified
	}
	return realtime.CodeOf(err)
}

// RunStoresConformance checks a realtime.Stores implementation (with its
// Store, Sink and Coverage) against the contract in internal/realtime.
// newStores builds one from the fakes in deps; it is called once per
// subtest.
func RunStoresConformance(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores) {
	RunStoresConformanceWithProjector(t, newStores, FakeProjectorHarness)
}

// RunStoresConformanceWithProjector runs the Stores suite with the Projector
// newHarness builds, so a real Projector can be checked against a Store
// (and a Store against it). Cases that script the Projector (gating a
// projection, counting generations) skip unless it is the fake.
func RunStoresConformanceWithProjector(t *testing.T, newStores func(*testing.T, StoresDeps) realtime.Stores, newHarness func(*testing.T) ProjectorHarness) {
	key := Key("")
	fixture := func(t *testing.T) *StoresFixture { return NewStoresFixtureWith(t, newStores, newHarness(t)) }

	t.Run("snapshot streams and reconciles deletes", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Live(key, [4]string{"a", "ns", "a", "1"}, [4]string{"b", "ns", "b", "1"}, [4]string{"c", "ns", "c", "1"})
		Eventually(t, "three records", func() bool { return len(uids(st, "a", "b", "c")) == 3 })
		f.Push(key, func(s realtime.Sink) {
			s.BeginReplace()
			s.Upsert(Obj("a", "ns", "a", "1", 0))
			s.Upsert(Obj("b", "ns", "b", "2", 9))
			s.EndReplace("2")
		})
		Eventually(t, "c reconciled away", func() bool { return st.Get("c") == nil && st.Get("b") != nil && st.Get("b").ResourceVersion == "2" })
		Eventually(t, "listener saw it", func() bool {
			m := rec.Apply(nil)
			return len(m) == 2 && m["c"] == nil
		})
		f.Push(key, func(s realtime.Sink) {
			s.EndReplace("3")
			s.Delete("nope", "")
		})
		if st.Get("a") == nil {
			t.Fatal("an EndReplace without BeginReplace deleted records")
		}
	})

	t.Run("unchanged resourceVersion keeps the Record", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"a", "ns", "a", "7"})
		Eventually(t, "a", func() bool { return st.Get("a") != nil })
		before := st.Get("a")
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "7", 0)) })
		Never(t, "a recommitted", 50*time.Millisecond, func() bool { return st.Get("a") != before || rec.Batches() > 0 })
	})

	t.Run("object without UID is dropped", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("", "ns", "x", "1", 0)) })
		Never(t, "a record without UID", 30*time.Millisecond, func() bool { return st.GetByName("ns", "x") != nil })
	})

	t.Run("same name with a new UID replaces the old one", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"old", "ns", "web", "1"})
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("new", "ns", "web", "2", 0)) })
		Eventually(t, "replaced", func() bool {
			r := st.GetByName("ns", "web")
			return r != nil && r.UID == "new" && st.Get("old") == nil
		})
		Eventually(t, "listener saw the delete", func() bool { m := rec.Apply(nil); return m["old"] == nil && m["new"] != nil })
	})

	t.Run("versions are process-wide and increasing", func(t *testing.T) {
		f := fixture(t)
		a, _ := f.Acquire(Key("a"))
		b, releaseB := f.Acquire(Key("b"))
		f.Push(Key("a"), func(s realtime.Sink) { s.Upsert(Obj("x", "a", "x", "1", 0)) })
		f.Push(Key("b"), func(s realtime.Sink) { s.Upsert(Obj("x", "b", "x", "1", 0)) })
		Eventually(t, "both", func() bool { return a.Get("x") != nil && b.Get("x") != nil })
		va, vb := a.Get("x").Version, b.Get("x").Version
		if va == vb || va == 0 || vb == 0 {
			t.Fatalf("versions %d and %d are not distinct", va, vb)
		}
		f.Push(Key("a"), func(s realtime.Sink) { s.Upsert(Obj("x", "a", "x", "2", 1)) })
		Eventually(t, "update", func() bool { return a.Get("x").ResourceVersion == "2" })
		if a.Get("x").Version <= max(va, vb) {
			t.Fatal("version did not increase past every earlier commit")
		}
		top := a.Get("x").Version
		releaseB()
		Eventually(t, "b evicted", func() bool {
			src, _ := f.Sources.Latest(Key("b"))
			return src.Stopped()
		})
		b2, _ := f.Acquire(Key("b"))
		f.Push(Key("b"), func(s realtime.Sink) { s.Upsert(Obj("x", "b", "x", "1", 0)) })
		Eventually(t, "b again", func() bool { return b2.Get("x") != nil })
		if b2.Get("x").Version <= top {
			t.Fatal("a recreated Store reused old versions")
		}
	})

	t.Run("Subscribe is atomic with concurrent commits", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := range 300 {
				f.Push(key, func(s realtime.Sink) {
					s.Upsert(Obj(fmt.Sprintf("u%d", i%50), "ns", fmt.Sprintf("n%d", i%50), fmt.Sprint(i), int64(i)))
					if i%7 == 0 {
						s.Delete(fmt.Sprintf("u%d", (i+3)%50), "")
					}
				})
			}
		}()
		type sub struct {
			rec  *Recorder
			snap []*realtime.Record
		}
		var subs []sub
		for range 10 {
			rec := NewRecorder(t)
			snap, cancel := st.Subscribe(rec)
			defer cancel()
			subs = append(subs, sub{rec, snap})
			time.Sleep(time.Millisecond)
		}
		<-done
		for i, s := range subs {
			Eventually(t, fmt.Sprintf("listener %d converges", i), func() bool {
				m := s.rec.Apply(s.snap)
				for j := range 50 {
					u := fmt.Sprintf("u%d", j)
					if m[u] != st.Get(u) {
						return false
					}
				}
				return true
			})
			seen := map[string]bool{}
			for _, r := range s.snap {
				seen[r.UID] = true
			}
			for _, c := range s.rec.Changes() {
				if c.Old == nil && c.New != nil && seen[c.New.UID] {
					t.Fatalf("listener %d got an add for %s, which its snapshot already had", i, c.New.UID)
				}
				if c.New != nil {
					seen[c.New.UID] = true
				}
				if c.Old != nil && c.New == nil {
					delete(seen, c.Old.UID)
				}
			}
		}
	})

	t.Run("callbacks may read the Store and cancel themselves", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		reader := NewRecorder(t)
		read := make(chan *realtime.Record, 10)
		reader.onChange = func(ch []realtime.Change) {
			_ = st.Status()
			_ = st.GetByName("ns", "a")
			read <- st.Get("a")
		}
		_, cancelReader := st.Subscribe(reader)
		defer cancelReader()
		quitter := NewRecorder(t)
		var cancelQuitter func()
		var mu sync.Mutex
		quitter.onChange = func([]realtime.Change) {
			mu.Lock()
			defer mu.Unlock()
			cancelQuitter()
		}
		mu.Lock()
		_, cancelQuitter = st.Subscribe(quitter)
		mu.Unlock()
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "1", 0)) })
		select {
		case r := <-read:
			if r == nil {
				t.Fatal("Get inside OnChanges did not see the committed Record")
			}
		case <-time.After(30 * time.Second):
			t.Fatal("a callback reading the Store deadlocked")
		}
		f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", "2", 1)) })
		Eventually(t, "second batch", func() bool { return reader.Batches() == 2 })
		if quitter.Batches() != 1 {
			t.Fatalf("a listener that cancelled itself got %d batches", quitter.Batches())
		}
	})

	t.Run("no callback starts after cancel returns", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		cancel()
		cancel()
		f.Push(key, func(s realtime.Sink) {
			s.Upsert(Obj("a", "ns", "a", "1", 0))
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Never(t, "a callback after cancel", 30*time.Millisecond, func() bool { return rec.Batches() > 0 || rec.LastStatus().State != 0 })
	})

	t.Run("at most one callback after cancel returns", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		done, stop := make(chan struct{}), make(chan struct{})
		// Commits keep coming before and after cancel, however a Store
		// batches them.
		go func() {
			defer close(done)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("a", "ns", "a", fmt.Sprint(i), int64(i))) })
			}
		}()
		Eventually(t, "some batches", func() bool { return rec.Batches() > 20 })
		cancel()
		atCancel := rec.Batches()
		time.Sleep(30 * time.Millisecond)
		close(stop)
		<-done
		if late := rec.Batches() - atCancel; late > 1 {
			t.Fatalf("%d callbacks after cancel returned", late)
		}
	})

	t.Run("callbacks are serialised in commit order", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := range 200 {
				f.Push(key, func(s realtime.Sink) {
					s.Upsert(Obj(fmt.Sprintf("u%d", i%20), "ns", fmt.Sprintf("n%d", i%20), fmt.Sprint(i), int64(i)))
				})
			}
		})
		wg.Go(func() {
			for range 20 {
				if f.Harness.Reproject != nil {
					f.Harness.Reproject(key.Context)
				}
				time.Sleep(time.Millisecond)
			}
		})
		wg.Wait()
		last := map[string]uint64{}
		for _, c := range rec.Changes() {
			if c.New == nil {
				continue
			}
			if c.New.Version <= last[c.New.UID] {
				t.Fatalf("%s: version %d after %d", c.New.UID, c.New.Version, last[c.New.UID])
			}
			last[c.New.UID] = c.New.Version
			if c.Old != nil && c.Old.Version >= c.New.Version {
				t.Fatalf("%s: change from %d to %d", c.New.UID, c.Old.Version, c.New.Version)
			}
		}
	})

	t.Run("commits follow the order of Sink calls", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		// UIDs in a scrambled order, so neither UID order nor a hash of it
		// matches the order of the calls; every tenth object is deleted again
		// right after its upsert.
		const n = 2000
		var want []string
		f.Push(key, func(s realtime.Sink) {
			s.BeginReplace()
			for i := range n {
				u := fmt.Sprintf("u%04d", (i*7919)%n)
				s.Upsert(Obj(u, "ns", "n"+u, "1", int64(i)))
				want = append(want, "+"+u)
				if i%10 == 9 {
					s.Delete(u, "")
					want = append(want, "-"+u)
				}
			}
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
		Eventually(t, "live", func() bool { return rec.LastStatus().State == realtime.StateLive })
		var got []string
		for _, c := range rec.Changes() {
			if c.New != nil {
				got = append(got, "+"+c.New.UID)
			} else {
				got = append(got, "-"+c.Old.UID)
			}
		}
		if len(got) != len(want) {
			t.Fatalf("%d changes, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("change %d is %s, want %s (commits out of Sink order)", i, got[i], want[i])
			}
		}
		snap, cancelSnap := st.Subscribe(NewRecorder(t))
		cancelSnap()
		slices.SortFunc(snap, func(a, b *realtime.Record) int { return cmp.Compare(a.Version, b.Version) })
		var kept []string
		for _, w := range want {
			if w[0] == '+' && st.Get(w[1:]) != nil {
				kept = append(kept, w[1:])
			}
		}
		if len(snap) != len(kept) {
			t.Fatalf("snapshot of %d, want %d", len(snap), len(kept))
		}
		for i, r := range snap {
			if r.UID != kept[i] {
				t.Fatalf("snapshot by Version: %d is %s, want %s", i, r.UID, kept[i])
			}
		}
	})

	t.Run("the Acquire ctx does not bound the Source", func(t *testing.T) {
		f := fixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		_, release, err := f.Stores.Acquire(ctx, key)
		must(t, err)
		defer release()
		cancel()
		src, err := f.Sources.Latest(key)
		must(t, err)
		Never(t, "Source stopped with the acquirer's ctx", 100*time.Millisecond, src.Stopped)
	})

	t.Run("a single-object Store has no grace period", func(t *testing.T) {
		f := fixture(t)
		key := realtime.SingleObjectKey(realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "a", Name: "web"})
		_, release := f.Acquire(key)
		first, err := f.Sources.Latest(key)
		must(t, err)
		release()
		f.Acquire(key)
		if n := f.Sources.Started(key); n != 2 {
			t.Fatalf("the released single-object Store was kept warm (%d Sources)", n)
		}
		Eventually(t, "first Source stopped", first.Stopped)
	})

	t.Run("AcquireExisting takes a reference only to a Store that exists", func(t *testing.T) {
		f := fixture(t)
		_, release := f.Acquire(Key(""))
		release()
		st, releaseExisting, ok := f.Stores.AcquireExisting(context.Background(), Key(""))
		if !ok || st.Key() != Key("") {
			t.Fatal("AcquireExisting missed a Store in its grace period")
		}
		defer releaseExisting()
		src, err := f.Sources.Latest(Key(""))
		must(t, err)
		Never(t, "a held Store stopped after the grace period", 2*conformanceGrace, src.Stopped)
		if _, _, ok := f.Stores.AcquireExisting(context.Background(), Key("nothing")); ok {
			t.Fatal("AcquireExisting found a Store that was never acquired")
		}
		if got := f.Sources.Keys(); len(got) != 1 {
			t.Fatalf("AcquireExisting started a Source: %v", got)
		}
	})

	t.Run("grace keeps an unreferenced Source, then stops it", func(t *testing.T) {
		f := fixture(t)
		_, release := f.Acquire(key)
		f.Live(key)
		release()
		release()
		_, release2 := f.Acquire(key)
		if f.Sources.Started(key) != 1 {
			t.Fatal("re-acquiring within the grace period started a second Source")
		}
		release2()
		src, _ := f.Sources.Latest(key)
		Eventually(t, "Source stopped after grace", src.Stopped)
		if f.Stores.Lookup(key) != nil {
			t.Fatal("Lookup found a stopped Store")
		}
	})

	t.Run("Lookup starts nothing and needs a LIVE Store", func(t *testing.T) {
		f := fixture(t)
		if f.Stores.Lookup(key) != nil || f.Sources.Started(key) != 0 {
			t.Fatal("Lookup of an unknown key returned or started a Store")
		}
		f.Acquire(key)
		if f.Stores.Lookup(key) != nil {
			t.Fatal("Lookup returned a SYNCING Store")
		}
		f.Live(key)
	})

	t.Run("cells come from the Projector; stored bytes stay unenriched", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"a", "ns", "web-1", "1"})
		Eventually(t, "a", func() bool { return st.Get("a") != nil })
		r := st.Get("a")
		if r.Columns != f.Harness.Projector.Columns(key.GVR) || len(r.Cells) != len(r.Columns.IDs) {
			t.Fatal("Record not computed against the current column set")
		}
		if f.Proj != nil {
			if c, ok := r.Cell("metadata.name"); !ok || c.Str() != "web-1" {
				t.Fatalf("name cell %v %v", c, ok)
			}
			if strings.Contains(string(r.Object), EnricherField) {
				t.Fatal("Record.Object carries enricher output")
			}
		}
		if r.Name != "web-1" || r.Namespace != "ns" || r.ResourceVersion != "1" {
			t.Fatalf("identity %q/%q@%q", r.Namespace, r.Name, r.ResourceVersion)
		}
	})

	t.Run("a column-set change backfills every Record", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		var objs [][4]string
		for i := range 30 {
			objs = append(objs, [4]string{fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("n%d", i), "1"})
		}
		f.Live(key, objs...)
		before := f.Harness.Projector.Columns(key.GVR)
		f.Harness.ChangeColumns()
		if f.Harness.Projector.Columns(key.GVR) == before {
			t.Fatal("ChangeColumns did not change the column set")
		}
		Eventually(t, "backfill", func() bool {
			cur := f.Harness.Projector.Columns(key.GVR)
			for i := range 30 {
				if r := st.Get(fmt.Sprintf("u%d", i)); r.Columns != cur || len(r.Cells) != len(cur.IDs) {
					return false
				}
			}
			return true
		})
	})

	t.Run("a commit that raced a column-set change is reprojected", func(t *testing.T) {
		f := fixture(t)
		f.needScripted(t)
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"other", "ns", "other", "1"})
		open := f.Proj.Gate("slow")
		calls := f.Proj.ProjectCalls()
		go f.Push(key, func(s realtime.Sink) { s.Upsert(Obj("slow", "ns", "slow", "1", 0)) })
		Eventually(t, "projection started", func() bool { return f.Proj.ProjectCalls() > calls })
		f.Proj.SetColumns(key.GVR, []string{"metadata.name", "spec.n", "metadata.uid"})
		// Let a backfill that does not wait for in-flight work finish first,
		// so only the commit-time check can save the gated Record.
		deadline := time.Now().Add(200 * time.Millisecond)
		for time.Now().Before(deadline) {
			if _, ok := st.Get("other").OwnCell("metadata.uid"); ok {
				break
			}
			time.Sleep(time.Millisecond)
		}
		open()
		Eventually(t, "Record on the newest set", func() bool {
			r := st.Get("slow")
			if r == nil {
				return false
			}
			c, ok := r.Cell("metadata.uid")
			return ok && c.Str() == "slow"
		})
	})

	t.Run("Projector.OnReproject redoes cells", func(t *testing.T) {
		f := fixture(t)
		f.needScripted(t)
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"a", "ns", "a", "1"}, [4]string{"b", "ns", "b", "1"})
		gen := func(u string) int64 {
			r := st.Get(u)
			if r == nil {
				return -1
			}
			c, _ := r.Cell("gen")
			return c.Int()
		}
		f.Proj.Reproject(key.Context, key.GVR, []realtime.ObjectKey{{Namespace: "ns", Name: "a"}})
		Eventually(t, "a reprojected by name", func() bool { return gen("a") == 1 })
		f.Proj.Reproject(key.Context, key.GVR, nil)
		Eventually(t, "all reprojected", func() bool { return gen("a") == 2 && gen("b") == 2 })
	})

	t.Run("OnReproject reaches only the Stores of its context", func(t *testing.T) {
		f := fixture(t)
		f.needScripted(t)
		other := realtime.SourceKey{Context: "d", GVR: key.GVR}
		st, _ := f.Acquire(key)
		ost, _ := f.Acquire(other)
		f.Live(key, [4]string{"a", "ns", "a", "1"})
		f.Live(other, [4]string{"b", "ns", "b", "1"})
		gen := func(s realtime.Store, u string) int64 {
			r := s.Get(u)
			if r == nil {
				return -1
			}
			c, _ := r.Cell("gen")
			return c.Int()
		}
		f.Proj.Reproject("d", key.GVR, nil)
		Eventually(t, "d reprojected", func() bool { return gen(ost, "b") == 1 })
		Never(t, "c reprojected", 30*time.Millisecond, func() bool { return gen(st, "a") != 0 })
		f.Proj.Reproject("", key.GVR, nil)
		Eventually(t, "every context reprojected", func() bool { return gen(st, "a") == 2 && gen(ost, "b") == 2 })
	})

	t.Run("Project gets the Store's context", func(t *testing.T) {
		f := fixture(t)
		f.needScripted(t)
		f.Proj.SetColumns(key.GVR, []string{"metadata.name", "context"})
		st, _ := f.Acquire(key)
		f.Live(key, [4]string{"a", "ns", "a", "1"})
		c, ok := st.Get("a").Cell("context")
		if !ok || c.Str() != key.Context {
			t.Fatalf("context cell %v %v", c, ok)
		}
	})

	t.Run("a status is reported after the changes before it", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		f.Live(key)
		f.Push(key, func(s realtime.Sink) {
			for i := range 200 {
				s.Upsert(Obj(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("n%d", i), "1", int64(i)))
			}
			s.Delete("u7", "")
			s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "after"})
		})
		Eventually(t, "status", func() bool { return st.Status().Message == "after" })
		for i := range 200 {
			if got := st.Get(fmt.Sprintf("u%d", i)); (got == nil) != (i == 7) {
				t.Fatalf("u%d not committed before the status that followed it", i)
			}
		}
	})

	t.Run("a status during a snapshot reports its progress", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Push(key, func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateSyncing, Expected: 25})
			s.BeginReplace()
			for i := range 10 {
				s.Upsert(Obj(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("n%d", i), "1", int64(i)))
			}
			s.Upsert(Obj("u3", "ns", "n3", "2", 3))
			s.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: 11, Expected: 25, Loaded: 99})
		})
		Eventually(t, "progress", func() bool { return st.Status().Synced == 11 })
		if s := st.Status(); s.Loaded != 10 || s.Expected != 25 {
			t.Fatalf("progress %d of %d, want 10 of 25", s.Loaded, s.Expected)
		}
		// The listener's delivery can trail Store.Status.
		Eventually(t, "listener progress", func() bool { return rec.LastStatus().Synced == 11 })
		if s := rec.LastStatus(); s.Loaded != 10 || s.Expected != 25 {
			t.Fatalf("listener saw %d of %d", s.Loaded, s.Expected)
		}
		f.Push(key, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: 12, Expected: 4}) })
		Eventually(t, "progress", func() bool { return st.Status().Synced == 12 })
		if s := st.Status(); s.Loaded != 10 || s.Expected != 10 {
			t.Fatalf("progress %d of %d, want Expected raised to Loaded", s.Loaded, s.Expected)
		}
		f.Push(key, func(s realtime.Sink) {
			s.EndReplace("2")
			s.SetStatus(realtime.Status{State: realtime.StateLive, Expected: 25})
		})
		Eventually(t, "live", func() bool { return st.Status().State == realtime.StateLive })
		if s := st.Status(); s.Loaded != 0 || s.Expected != 0 {
			t.Fatalf("progress %d of %d without an open snapshot", s.Loaded, s.Expected)
		}
	})

	t.Run("Source status passes through", func(t *testing.T) {
		f := fixture(t)
		st, _ := f.Acquire(key)
		rec := NewRecorder(t)
		_, cancel := st.Subscribe(rec)
		defer cancel()
		f.Push(key, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateUnsupported, Message: "gone"}) })
		Eventually(t, "status", func() bool {
			return st.Status().State == realtime.StateUnsupported && rec.LastStatus().Message == "gone"
		})
	})

	runScopeConformance(t, fixture)
}

func coverage(t *testing.T, f *StoresFixture, s realtime.Scope) (realtime.Coverage, func()) {
	t.Helper()
	c, release, err := f.Stores.AcquireScope(context.Background(), s)
	must(t, err)
	t.Cleanup(release)
	return c, release
}

func keysOf(c realtime.Coverage) []realtime.SourceKey {
	var out []realtime.SourceKey
	for _, st := range c.Current().Stores {
		out = append(out, st.Key())
	}
	slices.SortFunc(out, func(a, b realtime.SourceKey) int { return strings.Compare(a.Namespace, b.Namespace) })
	return out
}

func runScopeConformance(t *testing.T, fixture func(*testing.T) *StoresFixture) {
	pods := func(ns ...string) realtime.Scope {
		return realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: ns}
	}

	t.Run("scope: malformed requests are the only errors", func(t *testing.T) {
		f := fixture(t)
		// Only the canonical spelling of a resource is well-formed, so no
		// resource is cached twice under two keys.
		for _, gvr := range []string{"pods", "core..pods", "v1.pods", ".v1.pods", "core.v1.Pods", "Core.v1.pods",
			"core.V1.pods", "core.v1/.pods", "core.v1.pods/", "core.v1.pods/status", " core.v1.pods"} {
			if _, _, err := f.Stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: gvr}); codeOf(err) != realtime.CodeInvalidArgument {
				t.Fatalf("scope %q: %v", gvr, err)
			}
			if _, _, err := f.Stores.Acquire(context.Background(), realtime.SourceKey{Context: "c", GVR: gvr}); codeOf(err) != realtime.CodeInvalidArgument {
				t.Fatalf("key %q: %v", gvr, err)
			}
		}
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true})
		if _, _, err := f.Stores.AcquireScope(context.Background(), pods()); err != nil {
			t.Fatalf("a forbidden scope is an error instead of a status: %v", err)
		}
	})

	t.Run("scope: cluster-scoped kinds drop namespaces", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetClusterScoped("core.v1.nodes")
		s := realtime.Scope{Context: "c", GVR: "core.v1.nodes", Namespaces: []string{"b", "a"}}
		if n := f.Stores.Normalize(s); len(n.Namespaces) != 0 {
			t.Fatalf("Normalize kept %v", n.Namespaces)
		}
		c, _ := coverage(t, f, s)
		if k := keysOf(c); len(k) != 1 || k[0].Namespace != "" {
			t.Fatalf("keys %v", k)
		}
		if n := f.Stores.Normalize(pods("b", "a", "b")); !slices.Equal(n.Namespaces, []string{"a", "b"}) {
			t.Fatalf("Normalize %v", n.Namespaces)
		}
	})

	t.Run("scope: unknown kinds are UNSUPPORTED until discovery knows them", func(t *testing.T) {
		f := fixture(t)
		c, _ := coverage(t, f, realtime.Scope{Context: "c", GVR: "unknown.v1.things"})
		if cs := c.Current(); len(cs.Stores) != 0 || cs.Status.State != realtime.StateUnsupported {
			t.Fatalf("%+v", cs)
		}
		changed := make(chan struct{}, 10)
		cancel := c.Subscribe(func() { changed <- struct{}{} })
		defer cancel()
		f.Info.Learn("c", "unknown.v1.things")
		select {
		case <-changed:
		case <-time.After(30 * time.Second):
			t.Fatal("a kind discovery learned was not re-resolved")
		}
		if cs := c.Current(); len(cs.Stores) != 1 || cs.Status.State != realtime.StateUnspecified {
			t.Fatalf("after discovery: %+v", cs)
		}
	})

	t.Run("scope: an unknown kind is SYNCING while discovery runs, then UNSUPPORTED or resolved", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetDiscovering("c", true)
		missing, _ := coverage(t, f, realtime.Scope{Context: "c", GVR: "unknown.v1.things"})
		later, _ := coverage(t, f, realtime.Scope{Context: "c", GVR: "unknown.v1.widgets"})
		for _, c := range []realtime.Coverage{missing, later} {
			if cs := c.Current(); len(cs.Stores) != 0 || cs.Status.State != realtime.StateSyncing {
				t.Fatalf("while discovery runs: %+v", cs)
			}
		}
		changed := make(chan struct{}, 10)
		cancel := missing.Subscribe(func() { changed <- struct{}{} })
		defer cancel()
		f.Info.Learn("c", "unknown.v1.widgets")
		f.Info.SetDiscovering("c", false)
		select {
		case <-changed:
		case <-time.After(30 * time.Second):
			t.Fatal("the end of discovery was not re-resolved")
		}
		Eventually(t, "unsupported once discovery finished without it", func() bool {
			cs := missing.Current()
			return len(cs.Stores) == 0 && cs.Status.State == realtime.StateUnsupported
		})
		Eventually(t, "a kind discovery found gets its Store", func() bool {
			cs := later.Current()
			return len(cs.Stores) == 1 && cs.Status.State == realtime.StateUnspecified
		})
	})

	t.Run("scope: few namespaces get one Store each", func(t *testing.T) {
		f := fixture(t)
		c, _ := coverage(t, f, pods("b", "a"))
		if k := keysOf(c); len(k) != 2 || k[0].Namespace != "a" || k[1].Namespace != "b" || c.Current().Filter != nil {
			t.Fatalf("keys %v filter %v", k, c.Current().Filter)
		}
	})

	t.Run("scope: many namespaces use the cluster-wide Store", func(t *testing.T) {
		f := fixture(t)
		ns := []string{"a", "b", "c", "d", "e", "f"}
		c, _ := coverage(t, f, pods(ns...))
		if k := keysOf(c); len(k) != 1 || k[0].Namespace != "" || !slices.Equal(c.Current().Filter, ns) {
			t.Fatalf("keys %v filter %v", k, c.Current().Filter)
		}
	})

	t.Run("scope: a warm cluster-wide Store is reused", func(t *testing.T) {
		f := fixture(t)
		f.Acquire(Key(""))
		f.Live(Key(""))
		c, _ := coverage(t, f, pods("a"))
		if k := keysOf(c); len(k) != 1 || k[0].Namespace != "" || !slices.Equal(c.Current().Filter, []string{"a"}) {
			t.Fatalf("keys %v filter %v", k, c.Current().Filter)
		}
		if f.Sources.Started(Key("a")) != 0 {
			t.Fatal("started a namespaced Source although a warm cluster-wide Store covers it")
		}
		fs, _ := coverage(t, f, realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: []string{"a"}, FieldSelector: "spec.nodeName=n1"})
		if k := keysOf(fs); len(k) != 1 || k[0].FieldSelector != "spec.nodeName=n1" {
			t.Fatalf("a field selector did not get its own Store: %v", k)
		}
	})

	t.Run("scope: without cluster-wide access, permitted namespaces and PARTIAL", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true, Namespaces: []string{"a", "b"}})
		c, _ := coverage(t, f, pods())
		if k := keysOf(c); len(k) != 2 || c.Current().Partial == "" {
			t.Fatalf("keys %v partial %q", k, c.Current().Partial)
		}
		sel, _ := coverage(t, f, pods("a", "x"))
		if k := keysOf(sel); len(k) != 1 || k[0].Namespace != "a" || sel.Current().Partial == "" {
			t.Fatalf("keys %v partial %q", k, sel.Current().Partial)
		}
		none, _ := coverage(t, f, pods("x"))
		if cs := none.Current(); len(cs.Stores) != 0 || cs.Status.State != realtime.StateForbidden {
			t.Fatalf("%+v", cs)
		}
	})

	t.Run("scope: without cluster-wide access, at most MaxNamespacedStores Stores", func(t *testing.T) {
		f := fixture(t)
		var ns []string
		for i := range 3 * realtime.MaxNamespacedStores {
			ns = append(ns, fmt.Sprintf("n%03d", i))
		}
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true, Namespaces: ns})
		all, _ := coverage(t, f, pods())
		sel, _ := coverage(t, f, pods(ns...))
		for name, c := range map[string]realtime.Coverage{"all namespaces": all, "selected": sel} {
			k := keysOf(c)
			if len(k) != realtime.MaxNamespacedStores || k[0].Namespace != ns[0] || c.Current().Partial == "" {
				t.Fatalf("%s: %d keys from %v, partial %q", name, len(k), k[0], c.Current().Partial)
			}
		}
		if n := len(f.Sources.Keys()); n != realtime.MaxNamespacedStores {
			t.Fatalf("%d Sources started", n)
		}
	})

	t.Run("scope: a cluster-wide 403 re-resolves to namespaces", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Namespaces: []string{"a", "b"}})
		c, _ := coverage(t, f, pods())
		changed := make(chan struct{}, 10)
		cancel := c.Subscribe(func() { changed <- struct{}{} })
		defer cancel()
		if k := keysOf(c); len(k) != 1 || k[0].Namespace != "" {
			t.Fatalf("keys %v", k)
		}
		f.Push(Key(""), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
		select {
		case <-changed:
		case <-time.After(30 * time.Second):
			t.Fatal("Coverage did not announce the re-resolution")
		}
		if k := keysOf(c); len(k) != 2 || c.Current().Partial == "" {
			t.Fatalf("keys %v partial %q", k, c.Current().Partial)
		}
	})

	t.Run("scope: a known cluster-wide denial skips the cluster-wide list", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{ClusterWideDenied: true, Namespaces: []string{"a", "b"}})
		c, _ := coverage(t, f, pods())
		if k := keysOf(c); len(k) != 2 || k[0].Namespace == "" || c.Current().Partial == "" {
			t.Fatalf("keys %v partial %q", k, c.Current().Partial)
		}
		if slices.Contains(f.Sources.Keys(), Key("")) {
			t.Fatal("a cluster-wide Source was started although access was known to be denied")
		}
	})

	t.Run("scope: a 403 after a permissions refresh re-resolves again", func(t *testing.T) {
		f := fixture(t)
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Namespaces: []string{"a"}})
		c, _ := coverage(t, f, pods())
		f.Push(Key(""), func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
		Eventually(t, "namespaces", func() bool { k := keysOf(c); return len(k) == 1 && k[0].Namespace == "a" })
		// The refresh may forget the 403 and retry the cluster-wide list on
		// the same Store, whose new Source refuses again at once.
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Namespaces: []string{"a"}})
		Eventually(t, "namespaces again", func() bool {
			if src, err := f.Sources.Latest(Key("")); err == nil {
				_ = src.Do(func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
			}
			k := keysOf(c)
			return len(k) == 1 && k[0].Namespace == "a"
		})
	})

	t.Run("scope: a permissions change re-resolves", func(t *testing.T) {
		f := fixture(t)
		c, _ := coverage(t, f, pods())
		f.Info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true, Namespaces: []string{"a"}})
		Eventually(t, "re-resolved", func() bool { k := keysOf(c); return len(k) == 1 && k[0].Namespace == "a" })
	})

	t.Run("scope: release drops the Coverage's Stores", func(t *testing.T) {
		f := fixture(t)
		_, release := coverage(t, f, pods("a"))
		src, err := f.Sources.Latest(Key("a"))
		must(t, err)
		release()
		release()
		Eventually(t, "Source stopped", src.Stopped)
	})
}
