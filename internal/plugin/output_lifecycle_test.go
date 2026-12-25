package plugin_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// The life of plugin outputs around deletes, disconnects and Stores coming
// and going (docs/PLUGIN_ARCHITECTURE.md, "Retained output").

// An object deleted while plugin_enrich runs for it: the output must not
// come back into the cache.
func TestObjectDeletedDuringItsCallKeepsNoOutput(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	in, out := make(chan struct{}), make(chan struct{})
	var once sync.Once
	plugin.OnEnrichCall(r.e, func(string, plugin.ObjectID) { once.Do(func() { close(in); <-out }) })
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, 1, "1")
	<-in
	src, err := r.sources.Latest(podsKey)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(s realtime.Sink) { s.Delete(uid(0), "2") }))
	ref := outRef(podsKey, 0, "guest-echo")
	waitFor(t, 5*time.Second, "deleted", func() bool { return st.Get(uid(0)) == nil && r.e.Output(ref).State == plugin.OutputAbsent })
	close(out)
	// The plugin's executor is one goroutine: once it called for another
	// object, the first call's output has been dealt with.
	r.upsert(t, podsKey, 1, "3")
	waitFor(t, 30*time.Second, "the next object", func() bool { return r.e.Output(outRef(podsKey, 1, "guest-echo")).State == plugin.OutputFresh })
	_, total := stats(t, r.e)
	testza.AssertEqual(t, plugin.OutputAbsent.String(), r.e.Output(ref).State.String(), "the output of a deleted object")
	testza.AssertEqual(t, 1, total.Live)
	testza.AssertEqual(t, 0, total.Retained)
}

// Disconnecting with the list open: the outputs are live then, and the list
// is released after (the View's grace). Nothing may stay after that, also not
// what a call in progress returns, until the context connects again.
func TestDisconnectWithTheListOpenFreesItsOutput(t *testing.T) {
	const n = 50
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "outputs", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	r.e.ForgetContext(podsKey.Context)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, n, total.Live, "the open list keeps what it shows")
	in, out := make(chan struct{}), make(chan struct{})
	var once sync.Once
	plugin.OnEnrichCall(r.e, func(string, plugin.ObjectID) { once.Do(func() { close(in); <-out }) })
	r.upsert(t, podsKey, 0, "2")
	<-in
	calls := r.e.Calls("guest-echo", podsKey.GVR)
	release()
	_, total = stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live+total.Retained, "outputs of a disconnected cluster stay")
	close(out)
	waitFor(t, 30*time.Second, "the call in progress", func() bool { return r.e.Calls("guest-echo", podsKey.GVR) == calls+1 })

	r.e.RememberContext(podsKey.Context)
	_, release = r.acquire(t, podsKey, 0, n, "3")
	// Calls counts a call before it is made: its output may come only now, for the
	// version from before, and is computed anew.
	waitFor(t, 30*time.Second, "outputs again", func() bool {
		_, total := stats(t, r.e)
		return total.Live == n && r.e.Output(outRef(podsKey, 0, "guest-echo")).State == plugin.OutputFresh
	})
	release()
	_, total = stats(t, r.e)
	testza.AssertEqual(t, n, total.Retained, "a connected cluster's outputs are retained")
}

// Outputs are kept and read by plugin name, so one plugin's output is never
// taken for another's, whatever their names have in common.
func TestOutputsAreReadByPluginName(t *testing.T) {
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	add := func(name, mode string) {
		rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), "guest-"+mode, perms(podGet, nil), nil, plugin.HostAPIDeps{}, plugin.Limits{})
		testza.AssertNoError(t, err)
		t.Cleanup(func() { _ = rt.Close() })
		r.e.SetPlugin(name, rt, []string{"core.v1.pods"}, perms(podGet, nil))
	}
	// The first returns {rv}, the second {uid, name, ...}. Both have the key
	// certManager; the Registry keeps them from being loaded together.
	add("cert-manager", "rv")
	add("cert--manager", "echo")
	r.acquire(t, podsKey, 0, 20, "7")
	own, foreign := outRef(podsKey, 0, "cert-manager"), outRef(podsKey, 0, "cert--manager")
	waitFor(t, 30*time.Second, "both enriched", func() bool {
		return r.e.Output(own).State == plugin.OutputFresh && r.e.Output(foreign).State == plugin.OutputFresh
	})
	for range 100 {
		testza.AssertEqual(t, "7", field(r.e.Output(own), "rv"))
		testza.AssertEqual(t, uid(0), field(r.e.Output(foreign), "uid"))
	}
	testza.AssertEqual(t, plugin.OutputUnavailable, r.e.Output(outRef(podsKey, 0, "certManager")).State)
}

// A Store released and acquired again at the same moment (going from one
// view of a kind to another), above one lock chunk of objects.
func TestReacquireDuringReleaseKeepsLiveOutput(t *testing.T) {
	for _, gvr := range []string{"core.v1.secrets", "core.v1.pods"} {
		t.Run(gvr, func(t *testing.T) {
			const n = 4000
			key := realtime.SourceKey{Context: "kind-a", GVR: gvr}
			cols := map[string][]resource.Column{gvr: {nameColumn(), pluginColumn("guest-echo", "uid")}}
			r := newRetainRig(t, time.Minute, cols)
			r.plugin(t, "echo", map[string][]string{gvr: {"get"}}, []string{gvr}, plugin.Limits{MaxQueue: 1 << 20})
			st, release := r.acquire(t, key, 0, n, "1")
			waitFor(t, 60*time.Second, "outputs", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
			for round := range 30 {
				var wg sync.WaitGroup
				old := release
				wg.Go(old)
				var next func()
				time.Sleep(time.Duration(round%50) * 20 * time.Microsecond)
				_, next, err := r.stores.Acquire(t.Context(), key)
				testza.AssertNoError(t, err)
				wg.Wait()
				release = next
				waitFor(t, 30*time.Second, fmt.Sprintf("every output live again, round %d", round), func() bool {
					_, total := stats(t, r.e)
					return total.Live == n && total.Retained == 0
				})
				testza.AssertEqual(t, plugin.OutputFresh, r.e.Output(outRef(key, round, "guest-echo")).State)
			}
			release()
		})
	}
}

// A plugin that degrades while a list loads: every row must end unavailable,
// none pending for ever.
func TestDegradeDuringALoadReachesEveryRow(t *testing.T) {
	const n = 6000
	for range 3 {
		func() {
			r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-trap", "uid")}})
			r.plugin(t, "trap", podGet, []string{"core.v1.pods"}, plugin.Limits{})
			st, release := r.acquire(t, podsKey, 0, n, "1")
			defer release()
			waitFor(t, 60*time.Second, "every row unavailable", func() bool {
				return count(st, n, "guest-trap/out", isState(realtime.CellUnavailable)) == n
			})
		}()
	}
}

// seamStores gives each Store a Subscribe whose cancel runs a hook first: a
// goroutine switch inside Enrichment.detach, at the point where the Store is
// no longer attached and its outputs are not yet released.
type seamStores struct {
	realtime.Stores
	mu     sync.Mutex
	stores map[realtime.Store]*seamStore
	hook   atomic.Pointer[func()]
}

type seamStore struct {
	realtime.Store
	s *seamStores
}

func (s *seamStores) Acquire(ctx context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	st, release, err := s.Stores.Acquire(ctx, key)
	if err != nil {
		return st, release, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.stores[st]
	if w == nil {
		w = &seamStore{st, s}
		s.stores[st] = w
	}
	return w, release, nil
}

func (s *seamStore) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	snap, cancel := s.Store.Subscribe(l)
	return snap, func() {
		if fn := s.s.hook.Swap(nil); fn != nil {
			(*fn)()
		}
		cancel()
	}
}

// The same with the interleaving forced: the list is acquired again while the
// release of the last reference is under way.
func TestReacquireInsideDetachKeepsLiveOutput(t *testing.T) {
	for _, gvr := range []string{"core.v1.secrets", "core.v1.pods"} {
		t.Run(gvr, func(t *testing.T) {
			const n = 50
			key := realtime.SourceKey{Context: "kind-a", GVR: gvr}
			r := newRetainRig(t, time.Minute, map[string][]resource.Column{gvr: {nameColumn(), pluginColumn("guest-echo", "uid")}})
			seam := &seamStores{Stores: r.cache, stores: map[realtime.Store]*seamStore{}}
			r.stores = r.e.WrapStores(seam)
			r.plugin(t, "echo", map[string][]string{gvr: {"get"}}, []string{gvr}, plugin.Limits{})
			st, release := r.acquire(t, key, 0, n, "1")
			waitFor(t, 30*time.Second, "outputs", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
			hook := func() { r.reacquire(t, key) }
			seam.hook.Store(&hook)
			release()
			testza.AssertTrue(t, seam.hook.Load() == nil, "the Store was not acquired inside the release")
			_, total := stats(t, r.e)
			testza.AssertEqual(t, n, total.Live, "the Store is attached, so every entry is live")
			testza.AssertEqual(t, 0, total.Retained)
			testza.AssertEqual(t, plugin.OutputFresh.String(), r.e.Output(outRef(key, 0, "guest-echo")).State.String())
		})
	}
}

// handStores are Stores that the test fills and changes by itself, so that what
// they tell comes exactly where the test wants it.
type handStores struct {
	realtime.Stores
	stores []*handStore
	cov    *handCoverage
}

type handStore struct {
	realtime.Store
	key  realtime.SourceKey
	recs []*realtime.Record
	l    realtime.StoreListener
	// Called by Subscribe once the snapshot is taken, before it returns.
	opening func()
}

// handCoverage is what covers a Scope: one Store, until move.
type handCoverage struct {
	mu      sync.Mutex
	store   realtime.Store
	changed func()
}

func handPod(i int, rv string) *realtime.Record {
	return &realtime.Record{UID: uid(i), Namespace: "default", Name: name(i), ResourceVersion: rv, Version: realtime.NextVersion(),
		Object: realtime.Plain(podJSON(uid(i), name(i), 1))}
}

func (s *handStores) Acquire(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	for _, st := range s.stores {
		if st.key == key {
			return st, func() {}, nil
		}
	}
	return nil, nil, fmt.Errorf("no Store of %v", key)
}

func (s *handStores) AcquireScope(context.Context, realtime.Scope) (realtime.Coverage, func(), error) {
	return s.cov, func() {}, nil
}

func (s *handStore) Key() realtime.SourceKey { return s.key }

func (s *handStore) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	s.l = l
	if s.opening != nil {
		s.opening()
	}
	return s.recs, func() {}
}

func (c *handCoverage) Current() realtime.CoverageState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return realtime.CoverageState{Stores: []realtime.Store{c.store}}
}

func (c *handCoverage) Subscribe(fn func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changed = fn
	return func() {}
}

func (c *handCoverage) move(st realtime.Store) {
	c.mu.Lock()
	c.store = st
	changed := c.changed
	c.mu.Unlock()
	if changed != nil {
		changed()
	}
}

// open acquires st through the enrichment.
func (r *retainRig) open(t testing.TB, st *handStore) (release func()) {
	t.Helper()
	_, release, err := r.e.WrapStores(&handStores{stores: []*handStore{st}}).Acquire(t.Context(), st.key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	return release
}

func (r *retainRig) fresh(t testing.TB, i int) {
	t.Helper()
	waitFor(t, 30*time.Second, "the output of "+uid(i), func() bool { return r.e.Output(outRef(podsKey, i, "guest-echo")).State == plugin.OutputFresh })
}

// The last reference to a Store is released while the Store delivers a change:
// the attachment has the change, and the outputs are let go of before it follows
// them. Followed after that, an output would be live for no Store: neither a
// disconnect nor the limits drop it, and once its object is gone nothing does.
func TestReleaseInsideAChangeLeavesNoLiveOutput(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	list := &handStore{key: podsKey, recs: []*realtime.Record{handPod(0, "1"), handPod(1, "1")}}
	release := r.open(t, list)
	closed := &handStore{key: nsKey("default"), recs: []*realtime.Record{handPod(2, "1")}}
	releaseClosed := r.open(t, closed)
	for i := range 3 {
		r.fresh(t, i)
	}
	releaseClosed()

	// The eviction of pod 2's retained output, by the delete of pod 0, is told
	// between the attachment's Records and the outputs of the changed ones.
	room := plugin.CacheLimits{PluginBytes: 1 << 30, TotalBytes: 1 << 30, PluginRetained: 100, TotalRetained: 100}
	full := room
	full.PluginRetained = 0
	plugin.SetCacheLimits(r.e, full)
	var inside atomic.Bool
	cancel := r.e.WatchOutput(outRef(podsKey, 2, "guest-echo"), func() {
		if inside.CompareAndSwap(false, true) {
			plugin.SetCacheLimits(r.e, room)
			release()
		}
	})
	defer cancel()
	list.l.OnChanges([]realtime.Change{{Old: list.recs[0]}, {Old: list.recs[1], New: handPod(1, "2")}})
	testza.AssertTrue(t, inside.Load(), "the Store was not released inside the change")

	_, total := stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live, "an output is live and no Store is attached")
	testza.AssertEqual(t, 1, total.Retained)
	r.e.ForgetContext(podsKey.Context)
	_, total = stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live+total.Retained, "an output of a disconnected context stays")
}

// An object deleted after the snapshot of an attaching Store was taken and before
// the attachment has it: the snapshot must not bring it back.
func TestDeleteWhileAStoreAttachesIsNotLost(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	list := &handStore{key: podsKey, recs: []*realtime.Record{handPod(0, "1"), handPod(1, "1")}}
	list.opening = func() { list.l.OnChanges([]realtime.Change{{Old: list.recs[0]}}) }
	r.open(t, list)
	r.fresh(t, 1)
	testza.AssertEqual(t, plugin.OutputAbsent.String(), r.e.Output(outRef(podsKey, 0, "guest-echo")).State.String(), "a deleted object is held")
	_, total := stats(t, r.e)
	testza.AssertEqual(t, 1, total.Live)
}

// The same with a second Store that held the object and is released meanwhile:
// its output is retained, and the first Store's snapshot must not make it live.
func TestReleaseWhileAnotherStoreAttachesLeavesNoLiveOutput(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	other := &handStore{key: nsKey("default"), recs: []*realtime.Record{handPod(0, "1")}}
	releaseOther := r.open(t, other)
	r.fresh(t, 0)
	list := &handStore{key: podsKey, recs: []*realtime.Record{handPod(0, "1")}}
	list.opening = func() {
		list.l.OnChanges([]realtime.Change{{Old: list.recs[0]}})
		releaseOther()
	}
	release := r.open(t, list)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live, "an output is live and no Store holds its object")
	testza.AssertEqual(t, 1, total.Retained)
	r.e.ForgetContext(podsKey.Context)
	release()
	_, total = stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live+total.Retained, "an output of a disconnected context stays")
}

// An object that changes after the snapshot of an attaching Store was taken: its
// retained output is outdated since the release, whatever the snapshot says.
func TestChangeWhileAStoreAttachesKeepsTheOutputStale(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	rt := r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	list := &handStore{key: podsKey, recs: []*realtime.Record{handPod(0, "1")}}
	release := r.open(t, list)
	r.fresh(t, 0)
	release()
	defer hold(t, rt)()
	released := time.Now()
	list.opening = func() { list.l.OnChanges([]realtime.Change{{Old: list.recs[0], New: handPod(0, "2")}}) }
	r.open(t, list)
	out := r.e.Output(outRef(podsKey, 0, "guest-echo"))
	testza.AssertEqual(t, plugin.OutputStale.String(), out.State.String())
	testza.AssertFalse(t, out.StaleSince.After(released), "stale since "+released.Sub(out.StaleSince).String()+" before the list opened again")
}

// The Stores of a Scope change while the first of them attaches: the new ones
// are followed, and the first is let go of.
func TestCoverageThatMovesWhileItAttachesIsFollowed(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	first := &handStore{key: podsKey, recs: []*realtime.Record{handPod(0, "1")}}
	next := &handStore{key: nsKey("default"), recs: []*realtime.Record{handPod(1, "1")}}
	cov := &handCoverage{store: first}
	first.opening = func() { cov.move(next) }
	_, release, err := r.e.WrapStores(&handStores{cov: cov}).AcquireScope(t.Context(), realtime.Scope{Context: podsKey.Context, GVR: podsKey.GVR})
	testza.AssertNoError(t, err)
	defer release()
	r.fresh(t, 1)
	waitFor(t, 30*time.Second, "the first Store let go of", func() bool {
		_, total := stats(t, r.e)
		return total.Live == 1
	})
}

// A plugin whose module starts after its columns are in the set, as a slow one
// does: the cells of objects it has not been called for yet are pending, not
// blank.
func TestCellsOfAPluginThatStartsLateArePending(t *testing.T) {
	const n = 20
	r := newRetainRig(t, time.Minute, echoColumns)
	release := make(chan struct{})
	defer close(release)
	plugin.OnEnrichCall(r.e, func(string, plugin.ObjectID) { <-release })
	all := func(st realtime.Store, kind realtime.CellKind) func() bool {
		return func() bool {
			for i := range n {
				rec := st.Get(uid(i))
				if rec == nil {
					return false
				}
				if c, _ := rec.Cell("guest-echo/out"); c.Kind() != kind {
					return false
				}
			}
			return true
		}
	}
	st, _ := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 5*time.Second, "loaded without the plugin", all(st, realtime.CellNull))
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	waitFor(t, 5*time.Second, "every cell pending", all(st, realtime.CellPending))
}

// Two Stores over the same pods come and go while pods change, are deleted
// and come back, the plugin reloads and the context disconnects. At rest
// every pod of an open list has its output, live and once; after a
// disconnect and the last release nothing is left.
func TestOutputsUnderChurn(t *testing.T) {
	for seed := range uint64(2) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { outputChurn(t, rand.New(rand.NewPCG(seed, 3))) })
	}
}

func outputChurn(t *testing.T, rnd *rand.Rand) {
	const pods = 40
	r := newRetainRig(t, time.Millisecond, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	keys := []realtime.SourceKey{podsKey, nsKey("default")}
	rv, objs := 1, map[int]int{}
	for i := range pods {
		objs[i] = rv
	}
	stores, release := map[int]realtime.Store{}, map[int]func(){}
	do := func(k int, fn func(realtime.Sink)) {
		src, err := r.sources.Latest(keys[k])
		if err != nil {
			t.Fatal(err)
		}
		if err := src.Do(fn); err != nil {
			t.Fatal(err)
		}
	}
	obj := func(i int) (string, func(realtime.Sink)) {
		return uid(i), func(s realtime.Sink) {
			s.Upsert(realtimetest.Obj(uid(i), "default", name(i), strconv.Itoa(objs[i]), int64(i)))
		}
	}
	open := func(k int) {
		st, rel, err := r.stores.Acquire(t.Context(), keys[k])
		if err != nil {
			t.Fatal(err)
		}
		stores[k], release[k] = st, rel
		do(k, func(s realtime.Sink) {
			s.BeginReplace()
			for i := range objs {
				_, up := obj(i)
				up(s)
			}
			s.EndReplace(strconv.Itoa(rv))
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
	}
	reloads := 0
	for range 300 {
		switch op := rnd.IntN(100); {
		case op < 45:
			i := rnd.IntN(pods)
			rv++
			if _, ok := objs[i]; ok && rnd.IntN(3) == 0 {
				delete(objs, i)
				for k := range stores {
					do(k, func(s realtime.Sink) { s.Delete(uid(i), strconv.Itoa(rv)) })
				}
				continue
			}
			objs[i] = rv
			_, up := obj(i)
			for k := range stores {
				do(k, up)
			}
		case op < 80:
			k := rnd.IntN(2)
			if rel := release[k]; rel != nil {
				rel()
				delete(stores, k)
				delete(release, k)
			} else {
				open(k)
			}
		case op < 84:
			r.e.ForgetContext(podsKey.Context)
		case op < 90:
			r.e.RememberContext(podsKey.Context)
		case op < 91 && reloads < 4:
			reloads++
			r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
		default:
			time.Sleep(time.Duration(rnd.IntN(3000)) * time.Microsecond)
		}
	}
	r.e.RememberContext(podsKey.Context)
	for k := range keys {
		if release[k] == nil {
			open(k)
		}
	}
	waitFor(t, 30*time.Second, "every pod's output fresh and shown", func() bool {
		for i := range objs {
			if r.e.Output(outRef(podsKey, i, "guest-echo")).State != plugin.OutputFresh {
				return false
			}
			for _, st := range stores {
				rec := st.Get(uid(i))
				if rec == nil {
					return false
				}
				if c, ok := rec.Cell("guest-echo/out"); !ok || c.Str() != uid(i) {
					return false
				}
			}
		}
		return true
	})
	if _, total := stats(t, r.e); total.Live != len(objs) {
		t.Errorf("%d live outputs for %d pods", total.Live, len(objs))
	}
	r.e.ForgetContext(podsKey.Context)
	for _, rel := range release {
		rel()
	}
	for _, k := range keys {
		r.stopped(t, k)
	}
	waitFor(t, 10*time.Second, "nothing left of a disconnected context", func() bool {
		_, total := stats(t, r.e)
		return total.Live == 0 && total.Retained == 0
	})
}
