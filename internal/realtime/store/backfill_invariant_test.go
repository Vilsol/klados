package store_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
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

// The invariant of store/backfill.go under forced interleavings: once a
// column set or the state outside the objects changed and the Store settled,
// no Record is behind.

// seam wraps the Projector the Store sees and plays the state outside the
// objects. columns runs after each Columns call with the caller's stack (the
// value was already read), after runs when a Project call has computed its
// cells, before it returns.
type seam struct {
	realtime.Projector
	columns atomic.Pointer[func(stack string)]
	after   atomic.Pointer[func(name string)]

	mu     sync.Mutex
	common int64
	byName map[string]int64
}

func (s *seam) Columns(gvr string) *realtime.ColumnSet {
	c := s.Projector.Columns(gvr)
	if fn := s.columns.Load(); fn != nil {
		buf := make([]byte, 8<<10)
		(*fn)(string(buf[:runtime.Stack(buf, false)]))
	}
	return c
}

func (s *seam) ext(name string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.common + s.byName[name]
}

// setExt changes the outside state of name, or of every object when it is
// empty, without announcing it.
func (s *seam) setExt(name string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == "" {
		s.common = n
	} else {
		s.byName[name] = n
	}
}

func (s *seam) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	obj.Object["ext"] = s.ext(obj.GetName())
	cells := s.Projector.Project(contextName, gvr, cols, obj, partial)
	if fn := s.after.Load(); fn != nil {
		(*fn)(obj.GetName())
	}
	return cells
}

func newSeamed(t *testing.T, cfg store.Config) (*bfEnv, *seam) {
	e := newBF(t, store.Config{Grace: time.Second})
	s := &seam{Projector: e.proj, byName: map[string]int64{}}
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

// behind lists the Records whose set is not the newest.
func (e *bfEnv) behind() []string {
	cols := e.proj.Columns(e.key.GVR)
	out := []string{}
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

// waitOr waits for ch, but at most d: for interleavings a correct Store does
// not allow, where the other side never gets there.
func waitOr(ch <-chan struct{}, d time.Duration) {
	select {
	case <-ch:
	case <-time.After(d):
	}
}

// The set changes between the committer's column check and its commit. A scan
// before that commit sees neither a new object nor the update of an old one.
func TestBackfillCoversACommitThatRacesTheChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		i    int
		rv   string
	}{{"new object", 100, "2"}, {"updated object", 3, "2"}} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := newSeamed(t, store.Config{})
			e.acquire()
			e.load(50)
			realtimetest.Eventually(t, "loaded", func() bool { return e.st.Len() == 50 && e.settled() })
			var armed atomic.Bool
			armed.Store(true)
			scanned := make(chan struct{})
			var once sync.Once
			fn := func(stack string) {
				switch {
				case strings.Contains(stack, "(*Store).process("):
					once.Do(func() { time.AfterFunc(50*time.Millisecond, func() { close(scanned) }) })
				case strings.Contains(stack, "(*Store).commitLoop(") && armed.CompareAndSwap(true, false):
					e.setUser("A=spec.n + 1")
					waitOr(scanned, 200*time.Millisecond)
				}
			}
			s.columns.Store(&fn)
			e.upsert(tc.i, tc.rv)
			realtimetest.Eventually(t, "committed", func() bool {
				r := e.st.Get(fmt.Sprintf("-u%d", tc.i))
				return r != nil && r.ResourceVersion == tc.rv
			})
			testza.AssertFalse(t, armed.Load(), "the committer was not held")
			realtimetest.Eventually(t, "every Record on the new set", e.settled)
			s.columns.Store(nil)
			c, _ := e.st.Get(fmt.Sprintf("-u%d", tc.i)).Cell("A")
			testza.AssertEqual(t, int64(tc.i+1), c.Int())
		})
	}
}

// The state outside the objects changes while an object, projected with the
// old state, waits in the ingest pipeline.
func TestReprojectionCoversObjectsInThePipeline(t *testing.T) {
	for _, tc := range []struct {
		name string
		i    int
		keys []realtime.ObjectKey
	}{
		{"new object, all", 100, nil},
		{"updated object, all", 3, nil},
		{"new object, by uid", 100, []realtime.ObjectKey{{UID: "-u100"}}},
		{"updated object, by name", 3, []realtime.ObjectKey{{Name: "p3"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := newSeamed(t, store.Config{})
			e.setUser("E=ext")
			e.acquire()
			e.load(20)
			realtimetest.Eventually(t, "loaded", e.settled)
			name, uid := fmt.Sprintf("p%d", tc.i), fmt.Sprintf("-u%d", tc.i)
			projected, release := make(chan struct{}), make(chan struct{})
			var once, scan sync.Once
			after := func(n string) {
				if n == name {
					once.Do(func() { close(projected); <-release })
				}
			}
			s.after.Store(&after)
			scanned := make(chan struct{})
			cols := func(stack string) {
				if strings.Contains(stack, "(*Store).process(") {
					scan.Do(func() { time.AfterFunc(50*time.Millisecond, func() { close(scanned) }) })
				}
			}
			s.columns.Store(&cols)
			e.upsert(tc.i, "2")
			<-projected
			s.setExt("", 1)
			e.proj.Reproject(e.key.Context, e.key.GVR, tc.keys)
			waitOr(scanned, 200*time.Millisecond)
			close(release)
			realtimetest.Eventually(t, "the new outside state", func() bool {
				r := e.st.Get(uid)
				if r == nil || r.ResourceVersion != "2" {
					return false
				}
				c, _ := r.Cell("E")
				return c.Int() == 1
			})
		})
	}
}

// pushRange lists objects from to to of n on step's running Source, opening
// the snapshot at the first and closing it after the last.
func pushRange(e *bfEnv, step realtimetest.StepRef, from, to, n int) {
	e.f.PushStep(e.key, step, func(s realtime.Sink) {
		if from == 0 {
			s.BeginReplace()
		}
		for i := from; i < to; i++ {
			s.Upsert(realtimetest.Obj(fmt.Sprintf("%s-u%d", step.FieldSelector, i), "", fmt.Sprintf("%s-p%d", step.FieldSelector, i), "1", int64(i)))
		}
		if to == n {
			s.EndReplace("1")
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		}
	})
}

// A rows-only Store relists for new cells. A second change while that list
// runs leaves the objects already delivered behind: another relist follows.
func TestRowsOnlyRelistsAgainForAChangeDuringTheRelist(t *testing.T) {
	e := newBF(t, store.Config{RowsOnly: true})
	e.acquire()
	started := func(n int) func() bool { return func() bool { return e.f.Sources.Started(e.key) == n } }
	pushRange(e, realtimetest.DefaultStep, 0, 20, 20)
	realtimetest.Eventually(t, "loaded", func() bool { return e.st.Len() == 20 })
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "relist started", started(2))
	pushRange(e, realtimetest.DefaultStep, 0, 10, 20)
	realtimetest.Eventually(t, "half relisted", func() bool { return len(e.behind()) == 10 })
	e.setUser("A=spec.n", "B=spec.n + 1")
	pushRange(e, realtimetest.DefaultStep, 10, 20, 20)
	realtimetest.Eventually(t, "second relist started", started(3))
	pushRange(e, realtimetest.DefaultStep, 0, 20, 20)
	realtimetest.Eventually(t, "settled", e.settled)
	testza.AssertEqual(t, 20, len(e.records()))
	testza.AssertEqual(t, 3, e.f.Sources.Started(e.key))
}

// A rows-only relist brings unchanged objects (same resourceVersion). They
// are projected again when the state outside them changed, of all or by key.
func TestRowsOnlyFollowsTheStateOutsideTheObjects(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []realtime.ObjectKey
	}{{"all", nil}, {"by key", []realtime.ObjectKey{{UID: "-u3"}}}} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := newSeamed(t, store.Config{RowsOnly: true})
			e.setUser("E=ext")
			e.acquire()
			pushRange(e, realtimetest.DefaultStep, 0, 20, 20)
			realtimetest.Eventually(t, "loaded", func() bool { return e.st.Len() == 20 && e.settled() })
			before := e.st.Get("-u3").Version
			s.setExt("", 7)
			e.proj.Reproject(e.key.Context, e.key.GVR, tc.keys)
			realtimetest.Eventually(t, "relist started", func() bool { return e.f.Sources.Started(e.key) == 2 })
			pushRange(e, realtimetest.DefaultStep, 0, 20, 20)
			realtimetest.Eventually(t, "the new outside state", func() bool {
				c, _ := e.st.Get("-u3").Cell("E")
				return c.Int() == 7
			})
			testza.AssertTrue(t, e.st.Get("-u3").Version > before, "a new version, so clients get the row")
			testza.AssertEqual(t, 2, e.f.Sources.Started(e.key))
		})
	}
}

// Steps of one plan relist at their own pace: the end of one step's list
// does not start the others' over.
func TestRowsOnlyRelistsStepsIndependently(t *testing.T) {
	e := newBF(t, store.Config{RowsOnly: true})
	fast := realtimetest.StepRef{FieldSelector: "status.phase=Running", Fidelity: realtime.FidelityFull}
	slow := realtimetest.StepRef{FieldSelector: "status.phase!=Running", Fidelity: realtime.FidelityFull}
	e.f.Plans.Set(e.key.Context, e.key.GVR, realtime.LoadPlan{Steps: []realtime.LoadStep{
		{FieldSelector: fast.FieldSelector, Fidelity: fast.Fidelity}, {FieldSelector: slow.FieldSelector, Fidelity: slow.Fidelity}}})
	e.acquire()
	pushRange(e, fast, 0, 10, 10)
	pushRange(e, slow, 0, 10, 10)
	realtimetest.Eventually(t, "loaded", func() bool { return e.st.Len() == 20 })
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "both relist", func() bool {
		return e.f.Sources.StartedStep(e.key, fast) == 2 && e.f.Sources.StartedStep(e.key, slow) == 2
	})
	pushRange(e, slow, 0, 5, 10)
	pushRange(e, fast, 0, 10, 10)
	realtimetest.Eventually(t, "the fast step's rows", func() bool { return len(e.behind()) == 5 })
	pushRange(e, slow, 5, 10, 10)
	realtimetest.Eventually(t, "settled", e.settled)
	testza.AssertEqual(t, 2, e.f.Sources.StartedStep(e.key, slow))
	testza.AssertEqual(t, 2, e.f.Sources.StartedStep(e.key, fast))
}

// A reprojection of everything (a plugin reloaded, degraded or removed)
// yields to newer requests and to the rows on screen like any other pass.
func TestWholeReprojectionServesVisibleRowsAndNewColumnsFirst(t *testing.T) {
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
	done, lastAt := 0, 0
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
					lastAt = done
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
	testza.AssertTrue(t, lastAt <= 5*16, "rows on screen had the new column after %d of %d Records", lastAt, n)
	stats := e.st.BackfillStats()
	testza.AssertTrue(t, stats.Full >= n && stats.Full <= n+16, "%d Records computed whole: each once, but for the first chunk", stats.Full)
	testza.AssertTrue(t, stats.Computed <= 16, "%d Records computed again: the new column comes with the whole projection", stats.Computed)
}

// Output of a plugin that keeps coming (keyed reprojections) does not hold
// up a pass: it takes at most half of each chunk.
func TestKeyedReprojectionsDoNotStarveAPass(t *testing.T) {
	const n, chunk = 400, 16
	e := newBF(t, store.Config{BackfillChunk: chunk})
	e.acquire()
	e.load(n)
	keys := make([]realtime.ObjectKey, n)
	for i := range keys {
		keys[i].UID = fmt.Sprintf("-u%d", i)
	}
	var again atomic.Bool
	again.Store(true)
	// Every commit asks for everything by key once more.
	_, cancel := e.st.Subscribe(changesFunc(func([]realtime.Change) {
		if again.Load() {
			e.proj.Reproject(e.key.Context, e.key.GVR, keys)
		}
	}))
	defer cancel()
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "the pass ends under the flood", e.settled)
	again.Store(false)
	e.consistent()
}

// A column whose expression changed under the same id: until every Record is
// redone the order is by old and new values, and the View says so.
func TestRedefinedSortColumnIsReportedAsComputing(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 8})
	e.setUser("A=spec.n")
	e.acquire()
	e.load(40)
	views := view.NewWithOptions(context.Background(), e.f.Stores, e.gp, view.Options{Grace: time.Second})
	t.Cleanup(views.Close)
	v, release, err := views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: e.key.Context, GVR: e.key.GVR}, Sort: realtime.Sort{ColumnID: "A"}})
	testza.AssertNoError(t, err)
	defer release()
	first := func() string { return v.Window(realtime.WindowRequest{Limit: 1}).Records[0].UID }
	realtimetest.Eventually(t, "live", func() bool {
		return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{Limit: 1}).Total == 40 && first() == "-u0"
	})
	open := e.gp.hold("A")
	defer open()
	e.setUser("A=0 - spec.n")
	realtimetest.Eventually(t, "computing every row", func() bool {
		st := v.Status()
		return st.State == realtime.StateSyncing && st.Message == "computing 40 rows"
	})
	open()
	realtimetest.Eventually(t, "sorted by the new definition", func() bool {
		return v.Status().State == realtime.StateLive && first() == "-u39"
	})
}

// Column changes race batches of updates, as when plugins load while lists
// do, unforced.
func TestBackfillSettlesUnderChurn(t *testing.T) {
	const n = 300
	rounds := 40
	if testing.Short() {
		rounds = 10
	}
	e, s := newSeamed(t, store.Config{ShrinkDelay: -1, Workers: 3})
	e.acquire()
	e.load(n)
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range rounds {
		src, err := e.f.Sources.Latest(e.key)
		testza.AssertNoError(t, err)
		rv := fmt.Sprint(round + 2)
		var wg sync.WaitGroup
		d1, d2 := time.Duration(rng.IntN(3000))*time.Microsecond, time.Duration(rng.IntN(1000))*time.Microsecond
		wg.Go(func() {
			time.Sleep(d1)
			e.setUser(fmt.Sprintf("A=spec.n + %d", 2*round), "E=ext")
			time.Sleep(d2)
			s.setExt("", int64(round))
			e.proj.Reproject("", e.key.GVR, nil)
			e.setUser(fmt.Sprintf("A=spec.n + %d", 2*round+1), "E=ext")
		})
		testza.AssertNoError(t, src.Do(func(s realtime.Sink) {
			for i := range n {
				s.Upsert(realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), rv, int64(i)))
			}
		}))
		wg.Wait()
		realtimetest.Eventually(t, "settled", func() bool {
			for _, r := range e.records() {
				a, _ := r.Cell("A")
				x, _ := r.Cell("E")
				o, _ := r.Cell("Name")
				if r.ResourceVersion != rv || a.Kind() != realtime.CellInt || x.Int() != int64(round) || o.Str() != r.Name {
					return false
				}
			}
			return e.settled()
		})
	}
}

type changesFunc func([]realtime.Change)

func (f changesFunc) OnChanges(c []realtime.Change) { f(c) }
func (changesFunc) OnStatus(realtime.Status)        {}
