package store_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/view"
)

// Reproductions of the plugin UI review (cache, panels, backfill). Each test
// asserts the documented contract; one that fails is a finding.

// seam wraps the Projector the Store sees: columns runs after each Columns
// call with the caller's stack (the value was already read), after runs when
// a Project call has computed its cells, before it returns.
type seam struct {
	realtime.Projector
	columns atomic.Pointer[func(stack string)]
	after   atomic.Pointer[func(name string)]
	ext     atomic.Int64
}

func (s *seam) Columns(gvr string) *realtime.ColumnSet {
	c := s.Projector.Columns(gvr)
	if fn := s.columns.Load(); fn != nil {
		buf := make([]byte, 8<<10)
		(*fn)(string(buf[:runtime.Stack(buf, false)]))
	}
	return c
}

func (s *seam) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	// ext plays state outside the object (node drain state, plugin output).
	obj.Object["ext"] = s.ext.Load()
	cells := s.Projector.Project(contextName, gvr, cols, obj, partial)
	if fn := s.after.Load(); fn != nil {
		(*fn)(obj.GetName())
	}
	return cells
}

func newSeamed(t *testing.T, cfg store.Config) (*bfEnv, *seam) {
	e := newBF(t, store.Config{Grace: time.Second})
	s := &seam{Projector: e.proj}
	e.f = realtimetest.NewStoresFixtureWith(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		cfg.Info, cfg.Projector, cfg.Sources, cfg.Plans = deps.Info, deps.Projector, deps.Sources, deps.Plans
		if cfg.Grace == 0 {
			cfg.Grace = time.Minute
		}
		e.s = store.New(context.Background(), cfg)
		t.Cleanup(e.s.Close)
		return e.s
	}, realtimetest.ProjectorHarness{Projector: s})
	return e, s
}

func (e *bfEnv) behind() []string {
	cols := e.proj.Columns(e.key.GVR)
	var out []string
	for _, r := range e.records() {
		if r.Columns != cols {
			out = append(out, r.UID)
		}
	}
	slices.Sort(out)
	return out
}

func (e *bfEnv) upsert(i int, rv string) {
	e.f.Push(e.key, func(s realtime.Sink) {
		s.Upsert(realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), rv, int64(i)))
	})
}

// R1. The set changes between the committer's column check and its commit:
// the backfill has scanned by then, so what the pass commits stays behind.
func TestReviewCommitRacingTheScanIsBackfilled(t *testing.T) {
	for _, tc := range []struct {
		name string
		i    int
		rv   string
	}{{"new object", 100, "2"}, {"updated object", 3, "2"}} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := newSeamed(t, store.Config{})
			e.acquire()
			e.load(50)
			time.Sleep(50 * time.Millisecond)
			var armed atomic.Bool
			armed.Store(true)
			scanned := make(chan struct{})
			var once sync.Once
			fn := func(stack string) {
				switch {
				case strings.Contains(stack, "(*Store).process("):
					// columnPass has scanned; its first chunk starts, and
					// reads the entries before it waits for the committer.
					once.Do(func() { time.AfterFunc(50*time.Millisecond, func() { close(scanned) }) })
				case strings.Contains(stack, "(*Store).commitLoop(") && armed.CompareAndSwap(true, false):
					e.setUser("A=spec.n + 1")
					<-scanned
				}
			}
			s.columns.Store(&fn)
			e.upsert(tc.i, tc.rv)
			realtimetest.Eventually(t, "committed", func() bool {
				r := e.st.Get(fmt.Sprintf("-u%d", tc.i))
				return r != nil && r.ResourceVersion == tc.rv
			})
			realtimetest.Eventually(t, "the others backfilled", func() bool { return len(e.behind()) <= 1 })
			time.Sleep(2 * time.Second)
			if b := e.behind(); len(b) > 0 {
				c, ok := e.st.Get(b[0]).Cell("A")
				t.Fatalf("2 s after the pass %v is still on the old set; cell A: kind %d (pending is %d), present %t", b, c.Kind(), realtime.CellPending, ok)
			}
		})
	}
}

// R1 without a seam: batches of changes race column-set changes, as when
// plugins load while lists do. Counts the rounds that leave a Record behind
// for good. It reports; the seamed test above is the assertion.
func TestReviewColumnChangesUnderChurnStress(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	const n = 600
	pad := strings.Repeat("x,", 200)
	e := newBF(t, store.Config{ShrinkDelay: -1, Workers: 3})
	e.acquire()
	e.load(n)
	rng := rand.New(rand.NewPCG(1, 2))
	stuck, rounds, records := 0, 0, 0
	for start := time.Now(); time.Since(start) < 60*time.Second; rounds++ {
		src, err := e.f.Sources.Latest(e.key)
		testza.AssertNoError(t, err)
		rv := fmt.Sprint(rounds + 2)
		var wg sync.WaitGroup
		d1, d2 := time.Duration(rng.IntN(20000))*time.Microsecond, time.Duration(rng.IntN(6000))*time.Microsecond
		wg.Go(func() {
			time.Sleep(d1)
			e.setUser(fmt.Sprintf("A=spec.n + %d", 2*rounds))
			time.Sleep(d2)
			e.setUser(fmt.Sprintf("A=spec.n + %d", 2*rounds+1))
		})
		testza.AssertNoError(t, src.Do(func(s realtime.Sink) {
			for i := range n {
				o := realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), rv, int64(i))
				list := make([]any, 60)
				for j := range list {
					list[j] = map[string]any{"name": fmt.Sprint(j), "image": pad, "ready": true}
				}
				_ = unstructured.SetNestedSlice(o.Object, list, "spec", "containers")
				s.Upsert(o)
			}
		}))
		wg.Wait()
		deadline := time.Now().Add(500 * time.Millisecond)
		left := e.behind()
		for len(left) > 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			left = e.behind()
		}
		if len(left) > 0 {
			time.Sleep(time.Second)
			if left = e.behind(); len(left) > 0 {
				stuck++
				records += len(left)
			}
		}
	}
	t.Logf("%d of %d rounds left Records behind for good, %d Records in all", stuck, rounds, records)
}

// R2. State outside the objects changes (OnReproject) while an object is in
// the ingest pipeline, projected with the old state and not committed yet:
// the reprojection's scan does not see it and nothing redoes it.
func TestReviewReprojectionCoversObjectsInThePipeline(t *testing.T) {
	for _, tc := range []struct {
		name string
		i    int
		keys []realtime.ObjectKey
	}{{"new object, all", 100, nil}, {"updated object, all", 3, nil}, {"updated object, by key", 3, []realtime.ObjectKey{{Name: "p3"}}}} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := newSeamed(t, store.Config{})
			e.setUser("E=ext")
			e.acquire()
			e.load(20)
			realtimetest.Eventually(t, "loaded", e.settled)
			name := fmt.Sprintf("p%d", tc.i)
			projected, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			after := func(n string) {
				if n == name {
					once.Do(func() { close(projected); <-release })
				}
			}
			s.after.Store(&after)
			scanned := make(chan struct{})
			var scan sync.Once
			cols := func(stack string) {
				if strings.Contains(stack, "(*Store).process(") {
					scan.Do(func() { time.AfterFunc(50*time.Millisecond, func() { close(scanned) }) })
				}
			}
			s.columns.Store(&cols)
			e.upsert(tc.i, "2")
			<-projected
			s.ext.Store(1)
			e.proj.Reproject(e.key.Context, e.key.GVR, tc.keys)
			<-scanned
			close(release)
			uid := fmt.Sprintf("-u%d", tc.i)
			ext := func() int64 {
				r := e.st.Get(uid)
				if r == nil || r.ResourceVersion != "2" {
					return -1
				}
				c, _ := r.Cell("E")
				return c.Int()
			}
			realtimetest.Eventually(t, "committed", func() bool { return ext() >= 0 })
			time.Sleep(2 * time.Second)
			testza.AssertEqual(t, int64(1), ext(), "2 s after the reprojection the row still shows the old outside state")
		})
	}
}

// R3. Rows-only: a second change during the relist the first one started.
// Objects the relist delivered before it are never recomputed.
func TestReviewRowsOnlySecondChangeDuringTheRelist(t *testing.T) {
	e := newBF(t, store.Config{RowsOnly: true})
	e.acquire()
	e.load(20)
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "relist started", func() bool { return e.f.Sources.Started(e.key) == 2 })
	push := func(from, to int) {
		e.f.Push(e.key, func(s realtime.Sink) {
			if from == 0 {
				s.BeginReplace()
			}
			for i := from; i < to; i++ {
				s.Upsert(realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), "1", int64(i)))
			}
			if to == 20 {
				s.EndReplace("1")
				s.SetStatus(realtime.Status{State: realtime.StateLive})
			}
		})
	}
	push(0, 10)
	realtimetest.Eventually(t, "half relisted", func() bool { return len(e.behind()) == 10 })
	e.setUser("A=spec.n", "B=spec.n + 1")
	time.Sleep(100 * time.Millisecond)
	push(10, 20)
	time.Sleep(2 * time.Second)
	t.Logf("sources started: %d", e.f.Sources.Started(e.key))
	testza.AssertEqual(t, []string(nil), e.behind(), "rows still without column B, and no relist under way")
}

// R4. A column whose expression changed under the same id: until every
// Record is redone, the order is by the old definition, and the View says LIVE.
func TestReviewRedefinedSortColumnIsReportedAsComputing(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 8})
	e.setUser("A=spec.n")
	e.acquire()
	e.load(40)
	views := view.NewWithOptions(context.Background(), e.f.Stores, e.gp, view.Options{Grace: time.Second})
	t.Cleanup(views.Close)
	v, release, err := views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: e.key.Context, GVR: e.key.GVR}, Sort: realtime.Sort{ColumnID: "A"}})
	testza.AssertNoError(t, err)
	defer release()
	realtimetest.Eventually(t, "live", func() bool {
		return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{Limit: 1}).Total == 40
	})
	mark := e.gp.mark()
	open := e.gp.hold("A")
	defer open()
	e.setUser("A=0 - spec.n")
	realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > mark })
	time.Sleep(200 * time.Millisecond)
	st, w := v.Status(), v.Window(realtime.WindowRequest{Limit: 3})
	c, _ := w.Records[0].Cell("A")
	t.Logf("status %s %q; first row %s, its cell kind %d (pending is %d)", realtime.StateName(st.State), st.Message, w.Records[0].UID, c.Kind(), realtime.CellPending)
	testza.AssertEqual(t, realtime.StateSyncing, st.State, "the sort is by cells that are all being recomputed")
	open()
	realtimetest.Eventually(t, "sorted by the new definition", func() bool {
		w := v.Window(realtime.WindowRequest{Limit: 1})
		return v.Status().State == realtime.StateLive && w.Records[0].UID == "-u39"
	})
}

// R5. A reprojection of everything (a plugin reloaded, degraded, or removed)
// is one pass that ignores focus and newer requests: the rows on screen get a
// new column only after it.
func TestReviewColumnChangeDuringAWholePassServesVisibleRowsFirst(t *testing.T) {
	const n = 2000
	e := newBF(t, store.Config{BackfillChunk: 16, Workers: 2})
	e.acquire()
	e.load(n)
	mark := e.gp.mark()
	open := e.gp.hold("Name")
	e.proj.Reproject("", e.key.GVR, nil)
	realtimetest.Eventually(t, "the whole pass started", func() bool { return e.gp.mark() > mark })
	e.setUser("A=spec.n")
	focus := map[string]bool{}
	var uids []string
	for i := range 20 {
		uids = append(uids, fmt.Sprintf("-u%d", i*37))
		focus[uids[i]] = true
	}
	e.st.FocusBackfill(uids)
	var mu sync.Mutex
	done, lastAt := 0, int64(0)
	_, cancel := e.st.Subscribe(changesFunc(func(cs []realtime.Change) {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range cs {
			if c.New == nil {
				continue
			}
			if _, ok := c.New.OwnCell("A"); ok {
				done++
				if focus[c.New.UID] {
					delete(focus, c.New.UID)
					lastAt = int64(done)
				}
			}
		}
	}))
	defer cancel()
	open()
	realtimetest.Eventually(t, "settled", e.settled)
	realtimetest.Eventually(t, "rows shown", func() bool { mu.Lock(); defer mu.Unlock(); return len(focus) == 0 })
	mu.Lock()
	defer mu.Unlock()
	t.Logf("the last of 20 rows on screen had the new column after %d of %d Records", lastAt, n)
	testza.AssertTrue(t, lastAt <= 5*16, "rows on screen come within the first chunks")
}

// R6. The same kind, reprojected whole: how much garbage the pass lets the
// heap grow by, against a backfill of one column. Run under a memory limit.
func TestReviewWholePassMemory(t *testing.T) {
	if os.Getenv("KLADOS_REVIEW_MEM") == "" {
		t.Skip("set KLADOS_REVIEW_MEM=1")
	}
	const n, budget = 20000, 700 << 20
	e := newBF(t, store.Config{Budget: budget})
	e.acquire()
	e.f.Push(e.key, func(s realtime.Sink) {
		s.BeginReplace()
		for i := range n {
			o := realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), "1", int64(i))
			list := make([]any, 100)
			for j := range list {
				list[j] = map[string]any{"name": fmt.Sprint(i, j), "image": "registry.example.com/team/service:v1.2.3", "ready": true, "restarts": int64(j), "state": map[string]any{"running": map[string]any{"startedAt": "2026-12-20T00:00:00Z"}}}
			}
			_ = unstructured.SetNestedSlice(o.Object, list, "spec", "containers")
			s.Upsert(o)
		}
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "loaded", func() bool { return e.st != nil && e.st.Len() == n })
	measure := func(what string, start func(), done func() bool) uint64 {
		runtime.GC()
		runtime.GC()
		read := func() uint64 {
			s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
			metrics.Read(s)
			return s[0].Value.Uint64()
		}
		live := read()
		start()
		peak := live
		for deadline := time.Now().Add(80 * time.Second); !done(); time.Sleep(200 * time.Microsecond) {
			peak = max(peak, read())
			if time.Now().After(deadline) {
				t.Fatal(what, " did not finish")
			}
		}
		t.Logf("%s: live %d MiB, peak %d MiB above it (allowance %d MiB)", what, live>>20, (peak-live)>>20, uint64(budget)/4>>20)
		return peak - live
	}
	base := e.st.BackfillStats()
	col := measure("one new column", func() { e.setUser("A=spec.n") }, func() bool { return e.st.BackfillStats().Computed-base.Computed >= n })
	whole := measure("everything reprojected", func() { e.proj.Reproject("", e.key.GVR, nil) }, func() bool { return e.st.BackfillStats().Full-base.Full >= n })
	testza.AssertTrue(t, whole <= col*3/2, "the whole pass is not held to the backfill's allowance")
}

type changesFunc func([]realtime.Change)

func (f changesFunc) OnChanges(c []realtime.Change) { f(c) }
func (changesFunc) OnStatus(realtime.Status)        {}
