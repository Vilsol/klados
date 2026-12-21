package plugin_test

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/resource"
)

var echoColumns = map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}}

func outRef(key realtime.SourceKey, i int, pluginName string) plugin.OutputRef {
	return plugin.OutputRef{ObjectID: plugin.ObjectID{Context: key.Context, GVR: key.GVR, UID: uid(i)}, Plugin: plugin.PluginKey(pluginName)}
}

func field(o plugin.Output, name string) any {
	m, _ := o.Value.(map[string]any)
	return m[name]
}

// The direct read of a changed object: Stale with the previous output, then
// Fresh with the new one, one notification each, never Pending or Absent.
func TestOutputReadKeepsTheLastOutputUntilTheNewOne(t *testing.T) {
	const changes = 10
	r := newRetainRig(t, time.Minute, rvColumns)
	r.plugin(t, "rv", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, 1, "1")
	waitFor(t, 30*time.Second, "first output", func() bool { return count(st, 1, "guest-rv/out", isStr("1")) == 1 })

	ref := outRef(podsKey, 0, "guest-rv")
	testza.AssertEqual(t, plugin.OutputFresh, r.e.Output(ref).State)
	var mu sync.Mutex
	var seen []plugin.Output
	cancel := r.e.WatchOutput(ref, func() {
		o := r.e.Output(ref)
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 || seen[len(seen)-1].State != o.State || seen[len(seen)-1].ResourceVersion != o.ResourceVersion {
			seen = append(seen, o)
		}
	})
	t.Cleanup(cancel)
	for i := 2; i < 2+changes; i++ {
		rv := itoa(i)
		r.upsert(t, podsKey, 0, rv)
		// The output is there before its notification, which must have come
		// before the next change.
		waitFor(t, 30*time.Second, "the notification of rv "+rv, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(seen) > 0 && seen[len(seen)-1].State == plugin.OutputFresh && seen[len(seen)-1].ResourceVersion == rv
		})
	}
	mu.Lock()
	defer mu.Unlock()
	testza.AssertLen(t, seen, 2*changes)
	for k := range changes {
		stale, fresh := seen[2*k], seen[2*k+1]
		testza.AssertEqual(t, plugin.OutputStale, stale.State, k)
		testza.AssertEqual(t, itoa(k+1), field(stale, "rv"), k)
		testza.AssertFalse(t, stale.StaleSince.IsZero())
		testza.AssertEqual(t, plugin.OutputFresh, fresh.State, k)
		testza.AssertEqual(t, itoa(k+2), field(fresh, "rv"), k)
	}
}

// Reading an object's plugin output requires no column and runs no
// projection: the Projector's counters do not move. The T0 way, a
// cel:plugins.<key> cell on the object watch, is a pass over the kind.
func TestOutputReadAddsNoColumnRequirement(t *testing.T) {
	const n = 100
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	time.Sleep(4 * plugin.FlushInterval)
	projects, requires := r.proj.counts()
	ids := slices.Clone(r.proj.Columns("core.v1.pods").IDs)

	ref := outRef(podsKey, 7, "guest-echo")
	var notified atomic.Int32
	cancel := r.e.WatchOutput(ref, func() { notified.Add(1) })
	o := r.e.Output(ref)
	testza.AssertEqual(t, plugin.OutputFresh, o.State)
	testza.AssertEqual(t, uid(7), field(o, "uid"))
	time.Sleep(4 * plugin.FlushInterval)
	cancel()
	p2, q2 := r.proj.counts()
	testza.AssertEqual(t, projects, p2, "the direct read projected")
	testza.AssertEqual(t, requires, q2, "the direct read required a column")
	testza.AssertEqual(t, ids, r.proj.Columns("core.v1.pods").IDs)

	objects := store.NewObjects(r.stores, r.proj)
	_, release, err := objects.Watch(t.Context(), realtime.ObjectRef{Context: podsKey.Context, GVR: podsKey.GVR, Namespace: "default", Name: name(7)},
		realtime.FidelityFull, []string{realtime.CELCellID("plugins." + plugin.PluginKey("guest-echo"))})
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	waitFor(t, 30*time.Second, "the cel: cell's pass", func() bool { p, _ := r.proj.counts(); return p-p2 >= n })
}

// Reopened after its objects changed while nobody looked: the watched
// object is enriched first, its consumer reads the last output (Stale) at
// once, and a list shows the outdated output as pending.
func TestWatchedObjectIsEnrichedFirst(t *testing.T) {
	const n = 40
	r := newRetainRig(t, time.Minute, echoColumns)
	rt := r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "first outputs", func() bool { return r.e.Calls("guest-echo", "core.v1.pods") == n })
	waitFor(t, 30*time.Second, "outputs announced", func() bool {
		return r.e.Output(outRef(podsKey, n-1, "guest-echo")).State == plugin.OutputFresh
	})
	release()

	// The Store, in its grace period, follows the changes; nobody enriches.
	r.feed(t, podsKey, 0, n, "2")
	waitFor(t, 30*time.Second, "changes", func() bool {
		rec := st.Get(uid(n - 1))
		return rec != nil && rec.ResourceVersion == "2"
	})
	ref := outRef(podsKey, n-1, "guest-echo")
	testza.AssertEqual(t, plugin.OutputStale, r.e.Output(ref).State)

	var mu sync.Mutex
	var order []string
	plugin.OnEnrichCall(r.e, func(_ string, id plugin.ObjectID) {
		mu.Lock()
		order = append(order, id.UID)
		mu.Unlock()
	})
	// The plugin is busy until the object is watched.
	resume := hold(t, rt)
	r.reacquire(t, podsKey)
	objects := r.e.WrapObjects(store.NewObjects(r.stores, r.proj))
	o := r.e.Output(ref)
	testza.AssertEqual(t, plugin.OutputStale, o.State, "the last output is not offered at once")
	testza.AssertEqual(t, uid(n-1), field(o, "uid"))
	_, releaseWatch, err := objects.Watch(t.Context(), realtime.ObjectRef{Context: podsKey.Context, GVR: podsKey.GVR, Namespace: "default", Name: name(n - 1)}, realtime.FidelityFull, nil)
	testza.AssertNoError(t, err)
	defer releaseWatch()
	resume()

	waitFor(t, 30*time.Second, "every object enriched again", func() bool { return r.e.Calls("guest-echo", "core.v1.pods") == 2*n })
	mu.Lock()
	defer mu.Unlock()
	at := slices.Index(order, uid(n-1))
	t.Logf("the watched object was call %d of %d", at, len(order))
	testza.AssertEqual(t, 0, at, "the watched object waited its turn")
	waitFor(t, 30*time.Second, "fresh output", func() bool {
		o := r.e.Output(ref)
		return o.State == plugin.OutputFresh && o.ResourceVersion == "2"
	})
}

// A list keeps showing output kept while no Store followed its objects only
// for objects that have not changed since: outdated ones are pending.
func TestOutdatedRetainedOutputIsPendingInLists(t *testing.T) {
	const n = 10
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	release()
	// Half of the objects change while the Store is in its grace period.
	for i := range n / 2 {
		r.upsert(t, podsKey, i, "2")
	}
	waitFor(t, 30*time.Second, "pending cells of changed objects", func() bool {
		return count(st, n, "guest-echo/out", isState(realtime.CellPending)) == n/2
	})
	testza.AssertEqual(t, n/2, count(st, n, "guest-echo/out", isUID))
	r.reacquire(t, podsKey)
	waitFor(t, 30*time.Second, "re-enriched", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	testza.AssertEqual(t, int64(n+n/2), r.e.Calls("guest-echo", "core.v1.pods"))
}

func stats(t testing.TB, e *plugin.Enrichment) (map[string]plugin.CacheStat, plugin.CacheStat) {
	t.Helper()
	per, total, ok := plugin.CacheStats(e)
	testza.AssertTrue(t, ok, "the cache's counters disagree with its contents")
	return per, total
}

func nsKey(ns string) realtime.SourceKey {
	return realtime.SourceKey{Context: podsKey.Context, GVR: podsKey.GVR, Namespace: ns}
}

// Retained entries are evicted oldest first at the per-plugin limit, and
// across plugins at the total limit; live entries never are.
func TestRetainedOutputIsEvictedAtTheLimits(t *testing.T) {
	const n = 10
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid"), pluginColumn("guest-rv", "rv")}})
	plugin.SetCacheLimits(r.e, plugin.CacheLimits{PluginBytes: 1 << 30, TotalBytes: 1 << 30, PluginRetained: n, TotalRetained: 3 * n / 2})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	r.plugin(t, "rv", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	enriched := func(key realtime.SourceKey, from int) bool {
		for i := from; i < from+n; i++ {
			for _, p := range []string{"guest-echo", "guest-rv"} {
				if r.e.Output(outRef(key, i, p)).State != plugin.OutputFresh {
					return false
				}
			}
		}
		return true
	}

	a, b, live := nsKey("a"), nsKey("b"), nsKey("c")
	_, releaseA := r.acquire(t, a, 0, n, "1")
	waitFor(t, 30*time.Second, "a enriched", func() bool { return enriched(a, 0) })
	_, _ = r.acquire(t, live, 200, n, "1")
	waitFor(t, 30*time.Second, "c enriched", func() bool { return enriched(live, 200) })
	releaseA()
	// 20 retained, over the total limit of 15: 5 of a's evicted.
	per, total := stats(t, r.e)
	testza.AssertEqual(t, 3*n/2, total.Retained)
	testza.AssertEqual(t, 2*n, total.Live)
	testza.AssertEqual(t, n, per["guest-echo"].Live)

	_, releaseB := r.acquire(t, b, 100, n, "1")
	waitFor(t, 30*time.Second, "b enriched", func() bool { return enriched(b, 100) })
	releaseB()
	per, total = stats(t, r.e)
	testza.AssertEqual(t, 3*n/2, total.Retained)
	testza.AssertEqual(t, 2*n, total.Live, "a live entry was evicted")
	for _, p := range []string{"guest-echo", "guest-rv"} {
		testza.AssertTrue(t, per[p].Retained <= n, per)
	}
	// b was released last: its outputs are the ones kept.
	kept := 0
	for i := 100; i < 100+n; i++ {
		for _, p := range []string{"guest-echo", "guest-rv"} {
			if r.e.Output(outRef(b, i, p)).State == plugin.OutputStale {
				kept++
			}
		}
	}
	testza.AssertEqual(t, 3*n/2, kept)
	for i := range n {
		testza.AssertEqual(t, plugin.OutputAbsent, r.e.Output(outRef(a, i, "guest-echo")).State)
		testza.AssertEqual(t, plugin.OutputFresh, r.e.Output(outRef(live, 200+i, "guest-echo")).State)
	}
}

func withoutBytes(s plugin.CacheStat) plugin.CacheStat { s.Bytes = 0; return s }

// A plugin returning huge outputs fills its own byte budget and no more: the
// outputs that do not fit are errors, the other plugin's are unaffected.
func TestHugeOutputsStayWithinTheBudget(t *testing.T) {
	const n = 20
	huge := plugin.ValueCost(`{"uid":"uid-0000","blob":"` + strings.Repeat("h", 64<<10) + `"}`)
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid"), pluginColumn("guest-huge", "uid")}})
	plugin.SetCacheLimits(r.e, plugin.CacheLimits{PluginBytes: 5 * huge, TotalBytes: 1 << 30, PluginRetained: 1000, TotalRetained: 1000})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	r.plugin(t, "huge", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "every cell", func() bool {
		return count(st, n, "guest-echo/out", isUID) == n &&
			count(st, n, "guest-huge/out", isUID)+count(st, n, "guest-huge/out", isState(realtime.CellError)) == n
	})
	per, total := stats(t, r.e)
	t.Logf("huge: %+v, total %+v", per["guest-huge"], total)
	testza.AssertTrue(t, per["guest-huge"].Bytes <= 5*huge)
	testza.AssertTrue(t, count(st, n, "guest-huge/out", isUID) >= 4)
	testza.AssertEqual(t, n-count(st, n, "guest-huge/out", isUID), count(st, n, "guest-huge/out", isState(realtime.CellError)))
	errs := 0
	for i := range n {
		if o := r.e.Output(outRef(podsKey, i, "guest-huge")); o.State == plugin.OutputError {
			errs++
			testza.AssertContains(t, o.Reason, "budget")
		}
	}
	testza.AssertTrue(t, errs >= n-5)
}

// A plugin whose output differs on every call, on an object changing all
// the time, keeps one entry of the object and one output update per change.
func TestChurningOutputKeepsOneEntry(t *testing.T) {
	const changes = 50
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-churn", "n")}})
	r.plugin(t, "churn", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, 1, "1")
	waitFor(t, 30*time.Second, "first output", func() bool { return r.e.Output(outRef(podsKey, 0, "guest-churn")).State == plugin.OutputFresh })
	for i := 2; i < 2+changes; i++ {
		r.upsert(t, podsKey, 0, itoa(i))
	}
	waitFor(t, 30*time.Second, "the last output", func() bool {
		o := r.e.Output(outRef(podsKey, 0, "guest-churn"))
		return o.State == plugin.OutputFresh && o.ResourceVersion == itoa(1+changes)
	})
	per, _ := stats(t, r.e)
	testza.AssertEqual(t, 1, per["guest-churn"].Live)
	testza.AssertTrue(t, per["guest-churn"].Bytes <= plugin.ValueCost(`{"uid":"uid-0000","n":1,"blob":"`+strings.Repeat("c", 1024+512)+`"}`), per)
	testza.AssertTrue(t, r.e.Calls("guest-churn", "core.v1.pods") <= changes+1)
	_ = st
}

// Unloading, upgrading or changing the permissions of a plugin drops its
// outputs, retained ones included.
func TestPluginChangesDropItsOutput(t *testing.T) {
	const n = 10
	for _, tc := range []string{"unload", "upgrade", "permissions"} {
		t.Run(tc, func(t *testing.T) {
			r := newRetainRig(t, time.Minute, echoColumns)
			rt := r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
			st, release := r.acquire(t, podsKey, 0, n, "1")
			waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
			release()
			_, total := stats(t, r.e)
			testza.AssertEqual(t, n, total.Retained)
			ref := outRef(podsKey, 0, "guest-echo")
			switch tc {
			case "unload":
				r.e.RemovePlugin(rt.Name())
				testza.AssertEqual(t, plugin.OutputUnavailable, r.e.Output(ref).State)
			case "upgrade":
				next := newGuest(t, "echo", perms(podGet, nil), plugin.HostAPIDeps{}, plugin.Limits{}, nil)
				r.e.SetPlugin(next.Name(), next, []string{"core.v1.pods"}, perms(podGet, nil))
				testza.AssertEqual(t, plugin.OutputAbsent, r.e.Output(ref).State)
				r.reacquire(t, podsKey)
				waitFor(t, 30*time.Second, "enriched again", func() bool { return r.e.Calls(next.Name(), "core.v1.pods") == n })
				waitFor(t, 30*time.Second, "its output", func() bool { return r.e.Output(ref).State == plugin.OutputFresh })
				return
			case "permissions":
				refused := r.e.SetPlugin(rt.Name(), rt, []string{"core.v1.pods"}, perms(map[string][]string{"core.v1.pods": {"list"}}, nil))
				testza.AssertEqual(t, []string{"core.v1.pods"}, refused)
				testza.AssertEqual(t, plugin.OutputUnavailable, r.e.Output(ref).State)
			}
			_, total = stats(t, r.e)
			testza.AssertEqual(t, plugin.CacheStat{}, total)
		})
	}
}

// Output computed for an object after its Store was released and the plugin
// unloaded is not kept.
func TestEnrichmentFinishingAfterUnloadKeepsNothing(t *testing.T) {
	const n = 30
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-slow", "uid")}})
	rt := r.plugin(t, "slow", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	_, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "calls under way", func() bool { return r.e.Calls("guest-slow", "core.v1.pods") >= 2 })
	release()
	r.e.RemovePlugin(rt.Name())
	time.Sleep(4 * plugin.FlushInterval)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, plugin.CacheStat{}, total)
	testza.AssertEqual(t, plugin.OutputUnavailable, r.e.Output(outRef(podsKey, n-1, "guest-slow")).State)
}

// A disconnect drops the context's retained outputs; outputs of objects an
// attached Store still shows stay, and other contexts are untouched.
func TestDisconnectDropsTheContextsRetainedOutput(t *testing.T) {
	const n = 5
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	a := realtime.SourceKey{Context: "k0000000001", GVR: "core.v1.pods", Namespace: "x"}
	live := realtime.SourceKey{Context: "k0000000001", GVR: "core.v1.pods", Namespace: "y"}
	b := realtime.SourceKey{Context: "k0000000002", GVR: "core.v1.pods", Namespace: "x"}
	_, ra := r.acquire(t, a, 0, n, "1")
	_, _ = r.acquire(t, live, 100, n, "1")
	_, rb := r.acquire(t, b, 0, n, "1")
	waitFor(t, 30*time.Second, "enriched", func() bool { return r.e.Calls("guest-echo", "core.v1.pods") == 3*n })
	waitFor(t, 30*time.Second, "outputs", func() bool { _, total := stats(t, r.e); return total.Live == 3*n })
	ra()
	rb()

	r.e.ForgetContext(a.Context)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, plugin.CacheStat{Live: n, Retained: n}, withoutBytes(total))
	testza.AssertEqual(t, plugin.OutputAbsent, r.e.Output(outRef(a, 0, "guest-echo")).State)
	testza.AssertEqual(t, plugin.OutputFresh, r.e.Output(outRef(live, 100, "guest-echo")).State)
	o := r.e.Output(outRef(b, 0, "guest-echo"))
	testza.AssertEqual(t, plugin.OutputStale, o.State)
	testza.AssertEqual(t, b.Context, field(o, "context"))

	// Reconnected, a reopened Store enriches its objects again.
	sa := r.reacquire(t, a)
	waitFor(t, 30*time.Second, "enriched again", func() bool { return count(sa, n, "guest-echo/out", isUID) == n })
}

// A deleted object's output goes; the object created again under its name
// has a new UID and its own output.
func TestDeletedObjectDropsItsOutput(t *testing.T) {
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, _ := r.acquire(t, podsKey, 0, 2, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, 2, "guest-echo/out", isUID) == 2 })
	src, err := r.sources.Latest(podsKey)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) { sink.Delete(uid(0), "2") }))
	old := outRef(podsKey, 0, "guest-echo")
	waitFor(t, 30*time.Second, "the output dropped", func() bool { return r.e.Output(old).State == plugin.OutputAbsent })

	recreated := realtimetest.Obj("uid-new", "default", name(0), "3", 0)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) { sink.Upsert(recreated) }))
	ref := plugin.OutputRef{ObjectID: plugin.ObjectID{Context: podsKey.Context, GVR: podsKey.GVR, UID: "uid-new"}, Plugin: plugin.PluginKey("guest-echo")}
	waitFor(t, 30*time.Second, "the new object's output", func() bool { return r.e.Output(ref).State == plugin.OutputFresh })
	testza.AssertEqual(t, "uid-new", field(r.e.Output(ref), "uid"))
	testza.AssertEqual(t, plugin.OutputAbsent, r.e.Output(old).State)
	per, _ := stats(t, r.e)
	testza.AssertEqual(t, 2, per["guest-echo"].Live)
}

// Secret outputs are never retained: releasing the last Store holding the
// Secrets drops them.
func TestSecretOutputsAreNotRetained(t *testing.T) {
	const n = 5
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.secrets": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	r.plugin(t, "echo", map[string][]string{"core.v1.secrets": {"get"}}, []string{"core.v1.secrets"}, plugin.Limits{})
	key := realtime.SourceKey{Context: "kind-a", GVR: "core.v1.secrets"}
	st, release := r.acquire(t, key, 0, n, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	release()
	_, total := stats(t, r.e)
	testza.AssertEqual(t, plugin.CacheStat{}, total)
	testza.AssertEqual(t, plugin.OutputAbsent, r.e.Output(outRef(key, 0, "guest-echo")).State)
}

// Consumers subscribing and reading while Stores are acquired and released
// and the plugin is replaced: no race, no deadlock, consistent counters, and
// nothing reads as Fresh once no Store holds the objects.
func TestConcurrentConsumersStoresAndPlugins(t *testing.T) {
	const n = 20
	r := newRetainRig(t, time.Minute, echoColumns)
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })

	objects := r.e.WrapObjects(store.NewObjects(r.stores, r.proj))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(fn func(i int)) {
		wg.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				fn(i)
			}
		})
	}
	loop(func(i int) {
		_, release, err := r.stores.Acquire(t.Context(), nsKey("default"))
		if err == nil {
			release()
		}
	})
	loop(func(i int) {
		ref := outRef(podsKey, i%n, "guest-echo")
		cancel := r.e.WatchOutput(ref, func() { _ = r.e.Output(ref) })
		_ = r.e.Output(ref)
		cancel()
	})
	loop(func(i int) {
		w, release, err := objects.Watch(t.Context(), realtime.ObjectRef{Context: podsKey.Context, GVR: podsKey.GVR, Namespace: "default", Name: name(i % n)}, realtime.FidelityFull, nil)
		if err == nil {
			_, _ = w.Current()
			release()
		}
	})
	loop(func(i int) { r.e.Focus(plugin.ObjectID{Context: podsKey.Context, GVR: podsKey.GVR, UID: uid(i % n)})() })
	loop(func(i int) {
		r.upsert(t, podsKey, i%n, itoa(2+i))
		time.Sleep(time.Millisecond)
	})
	loop(func(i int) {
		if i%50 == 0 {
			plugin.CacheStats(r.e)
		}
		time.Sleep(time.Millisecond)
	})
	time.Sleep(time.Second)
	close(stop)
	wg.Wait()
	_, _ = stats(t, r.e)

	rt := newGuest(t, "echo", perms(podGet, nil), plugin.HostAPIDeps{}, plugin.Limits{}, nil)
	r.e.SetPlugin(rt.Name(), rt, []string{"core.v1.pods"}, perms(podGet, nil))
	waitFor(t, 30*time.Second, "replaced plugin's cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	release()
	time.Sleep(2 * plugin.FlushInterval)
	_, total := stats(t, r.e)
	testza.AssertEqual(t, 0, total.Live, total)
	for i := range n {
		testza.AssertNotEqual(t, plugin.OutputFresh, r.e.Output(outRef(podsKey, i, "guest-echo")).State, i)
	}
}
