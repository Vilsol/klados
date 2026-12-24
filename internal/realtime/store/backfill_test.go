package store_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/view"
	"github.com/Vilsol/klados/internal/resource"
)

// gatedProjector wraps the real Projector: it counts Project calls with the
// ids each asked for, and holds those that compute an id of held until the
// gate opens.
type gatedProjector struct {
	*projection.Projector
	calls atomic.Int64
	mu    sync.Mutex
	asked [][]string
	held  map[string]bool
	gate  chan struct{}
}

func (g *gatedProjector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	g.calls.Add(1)
	g.mu.Lock()
	g.asked = append(g.asked, slices.Clone(cols.IDs))
	gate := g.gate
	wait := gate != nil && slices.ContainsFunc(cols.IDs, func(id string) bool { return g.held[id] })
	g.mu.Unlock()
	if wait {
		<-gate
	}
	return g.Projector.Project(contextName, gvr, cols, obj, partial)
}

// hold makes Project calls computing any of ids wait; the result opens the
// gate.
func (g *gatedProjector) hold(ids ...string) (open func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.held = map[string]bool{}
	for _, id := range ids {
		g.held[id] = true
	}
	g.gate = make(chan struct{})
	gate := g.gate
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.gate = nil
			g.mu.Unlock()
			close(gate)
		})
	}
}

func (g *gatedProjector) since(n int) [][]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked[n:])
}

func (g *gatedProjector) mark() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.asked)
}

// bfEnv is a Store over the real Projector whose user columns and template
// cells the test sets.
type bfEnv struct {
	t     *testing.T
	f     *realtimetest.StoresFixture
	s     *store.Stores
	proj  *projection.Projector
	gp    *gatedProjector
	key   realtime.SourceKey
	st    *store.Store
	mu    sync.Mutex
	user  []resource.Column
	templ []resource.Column
}

func newBF(t *testing.T, cfg store.Config) *bfEnv {
	e := &bfEnv{t: t, key: realtimetest.Key("")}
	e.proj = projection.New(context.Background(), projection.Options{
		UserColumns: func(string) []resource.Column {
			e.mu.Lock()
			defer e.mu.Unlock()
			return slices.Clone(e.user)
		},
		Descriptor: func(string) *resource.Descriptor {
			e.mu.Lock()
			defer e.mu.Unlock()
			if len(e.templ) == 0 {
				return nil
			}
			return &resource.Descriptor{Columns: append(slices.Clone(resource.FallbackColumns), e.templ...)}
		},
	})
	e.gp = &gatedProjector{Projector: e.proj}
	h := realtimetest.ProjectorHarness{Projector: e.gp}
	e.f = realtimetest.NewStoresFixtureWith(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		cfg.Info, cfg.Projector, cfg.Sources, cfg.Plans = deps.Info, deps.Projector, deps.Sources, deps.Plans
		if cfg.Grace == 0 {
			cfg.Grace = time.Minute
		}
		e.s = store.New(context.Background(), cfg)
		t.Cleanup(e.s.Close)
		return e.s
	}, h)
	return e
}

func (e *bfEnv) acquire() {
	st, _ := e.f.Acquire(e.key)
	e.st = st.(*store.Store)
}

// setUser replaces the user columns: name=expr pairs.
func (e *bfEnv) setUser(pairs ...string) {
	var cols []resource.Column
	for _, p := range pairs {
		name, expr, _ := strings.Cut(p, "=")
		cols = append(cols, resource.Column{Name: name, Expr: expr})
	}
	e.mu.Lock()
	e.user = cols
	e.mu.Unlock()
	e.proj.Invalidate(e.key.GVR)
}

// setTemplates replaces the template cells, as a plugin load does.
func (e *bfEnv) setTemplates(load string, exprs ...string) {
	var cols []resource.Column
	for _, x := range exprs {
		cols = append(cols, resource.Column{ID: realtime.CELCellID(x), Expr: x, TemplateOf: load})
	}
	e.mu.Lock()
	e.templ = cols
	e.mu.Unlock()
	e.proj.Invalidate(e.key.GVR)
}

func (e *bfEnv) load(n int) {
	e.t.Helper()
	load(e.f, e.key, n, 0)
}

func (e *bfEnv) records() []*realtime.Record {
	snap, cancel := e.st.Subscribe(nopListener{})
	cancel()
	return snap
}

type nopListener struct{}

func (nopListener) OnChanges([]realtime.Change) {}
func (nopListener) OnStatus(realtime.Status)    {}

// settled reports whether every Record is on the newest set.
func (e *bfEnv) settled() bool {
	cols := e.proj.Columns(e.key.GVR)
	for _, r := range e.records() {
		if r.Columns != cols {
			return false
		}
	}
	return true
}

// consistent checks every Record's cells against a full projection of its
// stored object on its set.
func (e *bfEnv) consistent() {
	e.t.Helper()
	for _, r := range e.records() {
		obj := &unstructured.Unstructured{}
		testza.AssertNoError(e.t, obj.UnmarshalJSON(r.Object.JSON()))
		want := e.proj.Project(e.key.Context, e.key.GVR, r.Columns, obj, nil)
		if !reflect.DeepEqual(want, r.Cells) {
			e.t.Fatalf("%s: cells %v, a full projection gives %v (ids %v)", r.UID, r.Cells, want, r.Columns.IDs)
		}
	}
}

// A new column computes only that column for each Record, from its stored
// object, and keeps every other cell.
func TestBackfillComputesOnlyNewCells(t *testing.T) {
	e := newBF(t, store.Config{})
	e.acquire()
	e.load(200)
	mark := e.gp.mark()
	before := e.st.Get("-u7")
	e.setUser("A=spec.n + 1")
	realtimetest.Eventually(t, "backfilled", e.settled)
	for _, ids := range e.gp.since(mark) {
		testza.AssertEqual(t, []string{"A"}, ids, "a backfill call asks for the new ids only")
	}
	testza.AssertEqual(t, 200, len(e.gp.since(mark)))
	r := e.st.Get("-u7")
	c, _ := r.Cell("A")
	testza.AssertEqual(t, int64(8), c.Int())
	name, _ := r.Cell("Name")
	old, _ := before.Cell("Name")
	testza.AssertEqual(t, old, name)
	stats := e.st.BackfillStats()
	testza.AssertEqual(t, int64(200), stats.Computed)
	testza.AssertEqual(t, int64(0), stats.Full)
	e.consistent()

	// Same id, another expression: recomputed, nothing else.
	mark = e.gp.mark()
	e.setUser("A=spec.n * 10")
	realtimetest.Eventually(t, "recomputed", e.settled)
	for _, ids := range e.gp.since(mark) {
		if !slices.Equal(ids, []string{"A"}) && !slices.Equal(ids, e.proj.Columns(e.key.GVR).IDs) {
			t.Fatalf("asked for %v", ids)
		}
	}
	c, _ = e.st.Get("-u7").Cell("A")
	testza.AssertEqual(t, int64(70), c.Int())
	e.consistent()
}

// The randomized check: column-set changes (new ids, dropped ids, changed
// expressions) interleaved with upserts and deletes, in small chunks, give
// what a full projection gives, for many seeds.
func TestBackfillMatchesFullProjectionUnderWatchEvents(t *testing.T) {
	pool := []string{"A=spec.n", "A=spec.n + 1", "B=spec.n * 2", "B=string(spec.n)", "C=metadata.name + '/' + string(spec.n)", "D=spec.n > 3", "E=metadata.namespace"}
	seeds := 40
	if testing.Short() {
		seeds = 8
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(uint64(seed), 7))
			e := newBF(t, store.Config{BackfillChunk: 1 + rng.IntN(24), ShrinkDelay: -1, Workers: 1 + rng.IntN(4)})
			e.acquire()
			e.load(120)
			live := map[string]bool{}
			for i := range 120 {
				live[fmt.Sprintf("-u%d", i)] = true
			}
			rv := 2
			for range 60 {
				switch op := rng.IntN(10); {
				case op < 3:
					var cols []string
					seen := map[string]bool{}
					for _, p := range pool {
						name, _, _ := strings.Cut(p, "=")
						if !seen[name] && rng.IntN(2) == 0 {
							seen[name] = true
							cols = append(cols, p)
						}
					}
					e.setUser(cols...)
				case op < 8:
					i := rng.IntN(150)
					uid := fmt.Sprintf("-u%d", i)
					rv++
					o := realtimetest.Obj(uid, "", fmt.Sprintf("p%d", i), fmt.Sprint(rv), int64(rng.IntN(9)))
					e.f.Push(e.key, func(s realtime.Sink) { s.Upsert(o) })
					live[uid] = true
				default:
					i := rng.IntN(150)
					uid := fmt.Sprintf("-u%d", i)
					e.f.Push(e.key, func(s realtime.Sink) { s.Delete(uid, "") })
					delete(live, uid)
				}
				if rng.IntN(4) == 0 {
					time.Sleep(time.Duration(rng.IntN(500)) * time.Microsecond)
				}
			}
			realtimetest.Eventually(t, "settled", func() bool { return e.settled() && e.st.Len() == len(live) })
			e.consistent()
			for uid := range live {
				if e.st.Get(uid) == nil {
					t.Fatalf("%s missing", uid)
				}
			}
		})
	}
}

// Cells being computed read CellPending from Record.Cell, never a stale or
// absent value; a View sorting by one counts the rows as computing and sorts
// them last, and both resolve when the backfill ends.
func TestBackfillPendingIsVisibleAndResolves(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 8})
	e.acquire()
	e.load(40)
	views := view.NewWithOptions(context.Background(), e.f.Stores, e.gp, view.Options{Grace: time.Second})
	t.Cleanup(views.Close)

	const expr = "spec.n * 3"
	id := realtime.CELCellID(expr)
	open := e.gp.hold(id)
	defer open()
	e.setTemplates("p#1", expr)
	realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > 0 && !e.settled() })
	c, ok := e.st.Get("-u3").Cell(id)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, realtime.CellPending, c.Kind())

	v, release, err := views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: e.key.Context, GVR: e.key.GVR}, Sort: realtime.Sort{ColumnID: id, Descending: true}})
	testza.AssertNoError(t, err)
	defer release()
	realtimetest.Eventually(t, "computing", func() bool {
		st := v.Status()
		return st.State == realtime.StateSyncing && strings.Contains(st.Message, "computing")
	})
	win := v.Window(realtime.WindowRequest{Limit: 5})
	for _, r := range win.Records {
		c, _ := r.Cell(id)
		testza.AssertEqual(t, realtime.CellPending, c.Kind(), r.UID)
	}

	open()
	realtimetest.Eventually(t, "live and sorted", func() bool {
		if v.Status().State != realtime.StateLive {
			return false
		}
		w := v.Window(realtime.WindowRequest{Limit: 1})
		if len(w.Records) != 1 {
			return false
		}
		c, _ := w.Records[0].Cell(id)
		return c.Kind() == realtime.CellInt && c.Int() == 39*3
	})
	e.consistent()
}

// Rows a View looks at are computed first: focus given while the pass runs
// is taken by its next chunk.
func TestBackfillComputesFocusedRowsFirst(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 16, Workers: 2})
	e.acquire()
	e.load(400)
	order := &changeOrder{}
	_, cancel := e.st.Subscribe(order)
	defer cancel()
	focus := []string{"-u399", "-u398", "-u250", "-u3", "-u100"}

	open := e.gp.hold("A")
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "the first chunk waits", func() bool { return e.gp.mark() > 0 })
	e.st.FocusBackfill(focus)
	open()
	realtimetest.Eventually(t, "backfilled", e.settled)
	got := order.uids()
	// The first chunk was queued before the focus; the second takes it.
	for _, uid := range focus {
		at := slices.Index(got, uid)
		if at < 0 || at >= 32 {
			t.Fatalf("%s committed at %d of %d, want within the first two chunks", uid, at, len(got))
		}
	}
	testza.AssertTrue(t, e.st.BackfillStats().Focused >= 1)
}

type changeOrder struct {
	mu   sync.Mutex
	list []string
}

func (o *changeOrder) OnChanges(cs []realtime.Change) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range cs {
		if c.New != nil {
			o.list = append(o.list, c.New.UID)
		}
	}
}
func (o *changeOrder) OnStatus(realtime.Status) {}
func (o *changeOrder) uids() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.list)
}

// A second change while a pass runs: the pass ends at its next chunk and the
// next one goes on from where each Record is, against the newest set.
func TestBackfillTwoChangesInARow(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 16})
	e.acquire()
	e.load(300)
	open := e.gp.hold("A")
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > 0 })
	e.setUser("A=spec.n", "B=spec.n + 2")
	open()
	realtimetest.Eventually(t, "backfilled", e.settled)
	e.consistent()
	stats := e.st.BackfillStats()
	// Each Record computed A at most once and B once: at most two per Record.
	testza.AssertTrue(t, stats.Computed <= 600, "computed %d", stats.Computed)
	testza.AssertEqual(t, int64(0), stats.Full)
}

// A Store released during a pass stops it; one restarted by a new plan
// during a pass ends up consistent on the newest set.
func TestBackfillReleaseAndRestart(t *testing.T) {
	t.Run("release", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			e := newBF(t, store.Config{BackfillChunk: 8, Grace: time.Millisecond})
			st, release, err := e.f.Stores.Acquire(context.Background(), e.key)
			testza.AssertNoError(t, err)
			e.st = st.(*store.Store)
			e.load(100)
			before := e.gp.calls.Load()
			open := e.gp.hold("A")
			e.setUser("A=spec.n")
			realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > 0 })
			release()
			open()
			realtimetest.Eventually(t, "store stopped", func() bool { return e.f.Stores.Lookup(e.key) == nil })
			calls := e.gp.calls.Load()
			for {
				time.Sleep(50 * time.Millisecond)
				if c := e.gp.calls.Load(); c == calls {
					break
				} else {
					calls = c
				}
			}
			// The pass ends with the Store: no call once it stopped, and never
			// more than the one pass would have made.
			testza.AssertTrue(t, calls-before <= 100, "%d calls", calls-before)
			time.Sleep(100 * time.Millisecond)
			testza.AssertEqual(t, calls, e.gp.calls.Load(), "a stopped Store's pass goes on")
		})
	})
	t.Run("restart", func(t *testing.T) {
		e := newBF(t, store.Config{BackfillChunk: 8})
		e.acquire()
		e.load(100)
		open := e.gp.hold("A")
		e.setUser("A=spec.n")
		realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > 0 })
		a := realtimetest.StepRef{FieldSelector: "status.phase=Running", Fidelity: realtime.FidelityFull}
		b := realtimetest.StepRef{FieldSelector: "status.phase!=Running", Fidelity: realtime.FidelityFull}
		e.f.Plans.Set(e.key.Context, e.key.GVR, realtime.LoadPlan{Steps: []realtime.LoadStep{
			{FieldSelector: a.FieldSelector, Fidelity: a.Fidelity}, {FieldSelector: b.FieldSelector, Fidelity: b.Fidelity}}})
		open()
		realtimetest.Eventually(t, "steps started", func() bool {
			return e.f.Sources.StartedStep(e.key, a) > 0 && e.f.Sources.StartedStep(e.key, b) > 0
		})
		var lo, hi []*unstructured.Unstructured
		for i := range 100 {
			o := realtimetest.Obj(fmt.Sprintf("-u%d", i), "", fmt.Sprintf("p%d", i), "2", int64(i))
			if i < 50 {
				lo = append(lo, o)
			} else {
				hi = append(hi, o)
			}
		}
		e.f.Snapshot(e.key, a, "2", lo...)
		e.f.Snapshot(e.key, b, "2", hi...)
		realtimetest.Eventually(t, "relisted and backfilled", func() bool { return e.st.Len() == 100 && e.settled() })
		e.consistent()
	})
}

// A set that shrinks is remapped only after ShrinkDelay; meanwhile
// Record.Cell hides the dropped cells. When the set grows back first (a
// plugin reloaded), the Projector hands back the earlier set and nothing is
// computed or remapped at all.
func TestBackfillDefersShrinkAndReusesTheEarlierSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newBF(t, store.Config{ShrinkDelay: 300 * time.Millisecond})
		e.acquire()
		e.load(50)
		e.setTemplates("p#1", "spec.n + 100")
		realtimetest.Eventually(t, "backfilled", e.settled)
		with := e.proj.Columns(e.key.GVR)
		id := realtime.CELCellID("spec.n + 100")
		before := e.st.BackfillStats()

		e.setTemplates("p#2")
		without := e.proj.Columns(e.key.GVR)
		testza.AssertFalse(t, without.Has(id))
		_, ok := e.st.Get("-u1").Cell(id)
		testza.AssertFalse(t, ok, "a dropped cell is hidden at once")
		e.setTemplates("p#2", "spec.n + 100")
		testza.AssertEqual(t, with, e.proj.Columns(e.key.GVR), "the earlier set comes back")
		time.Sleep(500 * time.Millisecond)
		after := e.st.BackfillStats()
		testza.AssertEqual(t, before.Computed, after.Computed)
		testza.AssertEqual(t, before.Remapped, after.Remapped)
		c, _ := e.st.Get("-u1").Cell(id)
		testza.AssertEqual(t, int64(101), c.Int())

		// A shrink that stays is remapped after the delay.
		e.setTemplates("p#3")
		time.Sleep(100 * time.Millisecond)
		testza.AssertEqual(t, with, e.st.Get("-u1").Columns, "remapped before the delay")
		realtimetest.Eventually(t, "remapped after it", e.settled)
		testza.AssertEqual(t, before.Computed, e.st.BackfillStats().Computed)
	})
}

// A rows-only Store has no objects to compute new cells from: it relists.
func TestBackfillRowsOnlyRelists(t *testing.T) {
	e := newBF(t, store.Config{RowsOnly: true})
	e.acquire()
	e.load(20)
	e.setUser("A=spec.n + 1")
	realtimetest.Eventually(t, "relist started", func() bool { return e.f.Sources.Started(e.key) == 2 })
	e.load(20)
	realtimetest.Eventually(t, "new column after the relist", func() bool {
		c, ok := e.st.Get("-u5").Cell("A")
		return ok && c.Kind() == realtime.CellInt && c.Int() == 6
	})
}

// A View serving a window of rows the pass has not reached asks the Store to
// take them first, and so does a View whose set changed under its last
// window.
func TestBackfillTakesTheViewsWindowFirst(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 16, Workers: 2})
	e.acquire()
	e.load(400)
	views := view.NewWithOptions(context.Background(), e.f.Stores, e.gp, view.Options{Grace: time.Second})
	t.Cleanup(views.Close)
	v, release, err := views.Acquire(context.Background(), realtime.Query{Scope: realtime.Scope{Context: e.key.Context, GVR: e.key.GVR}, Sort: realtime.Sort{ColumnID: "Name", Descending: true}})
	testza.AssertNoError(t, err)
	defer release()
	realtimetest.Eventually(t, "view live", func() bool {
		return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{Limit: 1}).Total == 400
	})
	order := &changeOrder{}
	_, cancel := e.st.Subscribe(order)
	defer cancel()

	open := e.gp.hold("A")
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "the first chunk waits", func() bool { return e.gp.mark() > 0 })
	win := v.Window(realtime.WindowRequest{Offset: 200, Limit: 10})
	open()
	realtimetest.Eventually(t, "backfilled", e.settled)
	got := order.uids()
	for _, r := range win.Records {
		if at := slices.Index(got, r.UID); at < 0 || at >= 32 {
			t.Fatalf("%s committed at %d, want within the first two chunks", r.UID, at)
		}
	}
	testza.AssertTrue(t, e.st.BackfillStats().Focused >= int64(len(win.Records)))
}

// Reprojections of single objects (plugin output, drain state) that arrive
// during a pass are done between its chunks; the pass goes on without
// scanning again.
func TestBackfillTakesKeyedReprojectionsBetweenChunks(t *testing.T) {
	e := newBF(t, store.Config{BackfillChunk: 16})
	e.acquire()
	e.load(200)
	open := e.gp.hold("A")
	e.setUser("A=spec.n")
	realtimetest.Eventually(t, "a chunk waits", func() bool { return e.gp.mark() > 0 })
	for i := range 5 {
		e.proj.Reproject(e.key.Context, e.key.GVR, []realtime.ObjectKey{{UID: fmt.Sprintf("-u%d", 150+i)}})
	}
	open()
	realtimetest.Eventually(t, "backfilled", e.settled)
	stats := e.st.BackfillStats()
	testza.AssertEqual(t, int64(1), stats.Passes, "one scan")
	testza.AssertEqual(t, int64(5), stats.Full)
	e.consistent()
}
