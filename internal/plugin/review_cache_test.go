package plugin_test

import (
	"context"
	"fmt"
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

// Reproductions of the plugin UI review (cache, panels, backfill). Each test
// asserts the documented contract; one that fails is a finding.

// C1. An object deleted while plugin_enrich runs for it: the output must not
// come back into the cache.
func TestReviewObjectDeletedDuringItsCallKeepsNoOutput(t *testing.T) {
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
	time.Sleep(time.Second)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, plugin.OutputAbsent.String(), r.e.Output(ref).State.String(), "the output of a deleted object")
	testza.AssertEqual(t, 0, total.Live+total.Retained)
}

// C2. Disconnecting with the list open: the outputs are live then, and the
// list is released after (the View's grace). Nothing may stay after that.
func TestReviewDisconnectWithTheListOpenFreesItsOutput(t *testing.T) {
	const n = 50
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "outputs", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	r.e.ForgetContext(podsKey.Context)
	release()
	time.Sleep(200 * time.Millisecond)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, 0, total.Retained, "outputs of a disconnected cluster are retained")
	testza.AssertEqual(t, plugin.OutputAbsent.String(), r.e.Output(outRef(podsKey, 0, "guest-echo")).State.String())
}

// C3. Two installable names with one key.
func TestReviewPluginKeysDoNotCollide(t *testing.T) {
	testza.AssertNotEqual(t, plugin.PluginKey("cert-manager"), plugin.PluginKey("cert--manager"))
	testza.AssertNotEqual(t, plugin.PluginKey("flux-2"), plugin.PluginKey("flux2"))

	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("cert-manager", "rv")}})
	add := func(name, mode string) {
		rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), "guest-"+mode, perms(podGet, nil), nil, plugin.HostAPIDeps{}, plugin.Limits{})
		testza.AssertNoError(t, err)
		t.Cleanup(func() { _ = rt.Close() })
		r.e.SetPlugin(name, rt, []string{"core.v1.pods"}, perms(podGet, nil))
	}
	// cert-manager returns {rv}; the other returns {uid, name, ...} for it.
	add("cert-manager", "rv")
	add("cert--manager", "echo")
	st, _ := r.acquire(t, podsKey, 0, 20, "7")
	waitFor(t, 30*time.Second, "both enriched", func() bool {
		return r.e.Calls("cert-manager", "core.v1.pods") == 20 && r.e.Calls("cert--manager", "core.v1.pods") == 20
	})
	time.Sleep(500 * time.Millisecond)
	foreign := 0
	for range 200 {
		if field(r.e.Output(outRef(podsKey, 0, "cert-manager")), "uid") != nil {
			foreign++
		}
	}
	own := count(st, 20, "cert-manager/out", isStr("7"))
	t.Logf("cert-manager's column shows its own value in %d of 20 rows; 200 reads of its output gave the other plugin's %d times", own, foreign)
	testza.AssertEqual(t, 0, foreign)
	testza.AssertEqual(t, 20, own)
}

// C4. A Store released and acquired again at the same moment (going from one
// view of a kind to another), above one lock chunk of objects.
func TestReviewReacquireDuringReleaseKeepsLiveOutput(t *testing.T) {
	for _, gvr := range []string{"core.v1.secrets", "core.v1.pods"} {
		t.Run(gvr, func(t *testing.T) {
			const n = 4000
			key := realtime.SourceKey{Context: "kind-a", GVR: gvr}
			cols := map[string][]resource.Column{gvr: {nameColumn(), pluginColumn("guest-echo", "uid")}}
			r := newRetainRig(t, time.Minute, cols)
			r.plugin(t, "echo", map[string][]string{gvr: {"get"}}, []string{gvr}, plugin.Limits{MaxQueue: 1 << 20})
			st, release := r.acquire(t, key, 0, n, "1")
			waitFor(t, 60*time.Second, "outputs", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
			for round := range 150 {
				var wg sync.WaitGroup
				old := release
				wg.Go(old)
				var next func()
				time.Sleep(time.Duration(round%50) * 20 * time.Microsecond)
				_, next, err := r.stores.Acquire(t.Context(), key)
				testza.AssertNoError(t, err)
				wg.Wait()
				release = next
				deadline := time.Now().Add(20 * time.Second)
				var total plugin.CacheStat
				last, since := -1, time.Now()
				for {
					_, total = stats(t, r.e)
					if total.Live == n && total.Retained == 0 {
						break
					}
					if total.Live != last {
						last, since = total.Live, time.Now()
					}
					if time.Since(since) > time.Second || time.Now().After(deadline) {
						pending := 0
						for i := range n {
							if r.e.Output(outRef(key, i, "guest-echo")).State == plugin.OutputPending {
								pending++
							}
						}
						t.Fatalf("round %d: the Store is followed and idle, with %d live entries, %d retained, of %d; %d outputs read pending", round, total.Live, total.Retained, n, pending)
					}
					time.Sleep(time.Millisecond)
				}
			}
			release()
		})
	}
}

// C5. A plugin that degrades while a list loads: every row must end
// unavailable, none pending for ever.
func TestReviewDegradeDuringALoadReachesEveryRow(t *testing.T) {
	const n, rounds = 6000, 12
	bad := atomic.Int64{}
	for round := range rounds {
		func() {
			r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-trap", "uid")}})
			r.plugin(t, "trap", podGet, []string{"core.v1.pods"}, plugin.Limits{})
			st, release := r.acquire(t, podsKey, 0, n, "1")
			defer release()
			waitFor(t, 60*time.Second, "loaded", func() bool { return count(st, n, "Name", isName) == n })
			last, since := -1, time.Now()
			for {
				p := count(st, n, "guest-trap/out", isState(realtime.CellPending))
				if p == 0 && count(st, n, "guest-trap/out", isState(realtime.CellUnavailable)) == n {
					return
				}
				if p != last {
					last, since = p, time.Now()
				}
				if time.Since(since) > 2*time.Second {
					bad.Add(1)
					t.Logf("round %d: %d of %d rows stay pending for a plugin that stopped", round, p, n)
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	testza.AssertEqual(t, int64(0), bad.Load(), fmt.Sprintf("%d of %d loads", bad.Load(), rounds))
}

var _ = realtimetest.Obj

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

// C4 with the interleaving forced: the list is acquired again while the
// release of the last reference is under way.
func TestReviewReacquireInsideDetachKeepsLiveOutput(t *testing.T) {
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
			calls := r.e.Calls("guest-echo", gvr)
			hook := func() { r.reacquire(t, key) }
			seam.hook.Store(&hook)
			release()
			time.Sleep(2 * time.Second)
			_, total := stats(t, r.e)
			state := r.e.Output(outRef(key, 0, "guest-echo")).State
			t.Logf("2 s later: %d live, %d retained, output reads %s, %d new calls", total.Live, total.Retained, state, r.e.Calls("guest-echo", gvr)-calls)
			testza.AssertEqual(t, n, total.Live, "the Store is attached, so every entry is live")
			testza.AssertEqual(t, plugin.OutputFresh.String(), state.String())
		})
	}
}
