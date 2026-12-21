package plugin_test

import (
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/resource"
)

// retainRig is rig with the parts the retained output needs: the inner
// Stores (to see a Store stop), a Projector that counts its work as the T0
// tracer did, and a grace period of the test's choosing.
type retainRig struct {
	*rig
	cache *store.Stores
	proj  *countingProjector
}

func newRetainRig(t testing.TB, grace time.Duration, columns map[string][]resource.Column) *retainRig {
	t.Helper()
	ctx := t.Context()
	e := plugin.NewEnrichment(ctx)
	t.Cleanup(e.Close)
	inner := projection.New(ctx, projection.Options{Descriptor: func(gvr string) *resource.Descriptor {
		cols, ok := columns[gvr]
		if !ok {
			return nil
		}
		return &resource.Descriptor{Columns: cols}
	}})
	proj := &countingProjector{Projector: e.WrapProjector(inner)}
	sources := realtimetest.NewSources()
	cache := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: proj, Sources: sources.Factory, Grace: grace})
	t.Cleanup(cache.Close)
	return &retainRig{rig: &rig{e: e, stores: e.WrapStores(cache), sources: sources, k8s: &fakeK8s{}}, cache: cache, proj: proj}
}

// countingProjector counts Project and Require calls: a pass over n objects
// is n Project calls.
type countingProjector struct {
	realtime.Projector
	mu       sync.Mutex
	projects int64
	requires int64
}

func (c *countingProjector) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	c.mu.Lock()
	c.projects++
	c.mu.Unlock()
	return c.Projector.Project(contextName, gvr, cols, obj, partial)
}

func (c *countingProjector) Require(gvr string, ids []string) (func(), error) {
	c.mu.Lock()
	c.requires++
	c.mu.Unlock()
	return c.Projector.Require(gvr, ids)
}

func (c *countingProjector) counts() (projects, requires int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.projects, c.requires
}

// acquire acquires key's Store and fills it with pods from..from+n-1 at rv.
func (r *retainRig) acquire(t testing.TB, key realtime.SourceKey, from, n int, rv string) (realtime.Store, func()) {
	t.Helper()
	st, release, err := r.stores.Acquire(t.Context(), key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	r.feed(t, key, from, n, rv)
	return st, release
}

func (r *retainRig) feed(t testing.TB, key realtime.SourceKey, from, n int, rv string) {
	t.Helper()
	ns := key.Namespace
	if ns == "" {
		ns = "default"
	}
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.BeginReplace()
		for i := from; i < from+n; i++ {
			sink.Upsert(realtimetest.Obj(uid(i), ns, name(i), rv, int64(i)))
		}
		sink.EndReplace(rv)
		sink.SetStatus(realtime.Status{State: realtime.StateLive})
	}))
}

// reacquire acquires key's Store as it is (warm, or empty and loading).
func (r *retainRig) reacquire(t testing.TB, key realtime.SourceKey) realtime.Store {
	t.Helper()
	st, release, err := r.stores.Acquire(t.Context(), key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	return st
}

// upsert changes pod i in key's Store to rv.
func (r *retainRig) upsert(t testing.TB, key realtime.SourceKey, i int, rv string) {
	t.Helper()
	ns := key.Namespace
	if ns == "" {
		ns = "default"
	}
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) { sink.Upsert(realtimetest.Obj(uid(i), ns, name(i), rv, int64(i))) }))
}

// stopped waits until key's Store has stopped (grace over).
func (r *retainRig) stopped(t testing.TB, key realtime.SourceKey) {
	t.Helper()
	waitFor(t, 30*time.Second, "the Store to stop", func() bool { return r.cache.Lookup(key) == nil })
}

type listenerFunc func([]realtime.Change)

func (f listenerFunc) OnChanges(c []realtime.Change) { f(c) }
func (listenerFunc) OnStatus(realtime.Status)        {}

func cellText(c realtime.Cell) string {
	if c.Kind() == realtime.CellString {
		return c.Str()
	}
	return fmt.Sprintf("<kind %d>", c.Kind())
}

func isStr(want string) func(realtime.Cell, int) bool {
	return func(c realtime.Cell, _ int) bool { return c.Kind() == realtime.CellString && c.Str() == want }
}

var rvColumns = map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-rv", "rv")}}

// A changed object keeps showing its previous plugin output until the new
// output replaces it: a list sees the object change (previous output) and
// then the new output, never a pending or empty plugin value in between.
// The new output does not wait out a flush interval when it is the first
// after a quiet period, or when someone looks at the object (a tab): one that
// waited would come a flush interval after the change, or after the output
// before it, however fast the machine, so one that comes sooner did not wait.
func TestChangedObjectKeepsItsOutputUntilTheNewOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		focused bool
		pause   time.Duration
	}{
		{name: "quiet", pause: 2 * plugin.FlushInterval},
		{name: "focused", focused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const changes = 10
			r := newRetainRig(t, time.Minute, rvColumns)
			r.plugin(t, "rv", podGet, []string{"core.v1.pods"}, plugin.Limits{})
			st, _ := r.acquire(t, podsKey, 0, 1, "1")
			waitFor(t, 30*time.Second, "first output", func() bool { return count(st, 1, "guest-rv/out", isStr("1")) == 1 })
			if tc.focused {
				t.Cleanup(r.e.Focus(plugin.ObjectID{Context: podsKey.Context, GVR: podsKey.GVR, UID: uid(0)}))
			}

			type seen struct {
				rv, out string
				at      time.Time
			}
			var mu sync.Mutex
			var got []seen
			_, cancel := st.Subscribe(listenerFunc(func(changes []realtime.Change) {
				mu.Lock()
				defer mu.Unlock()
				for _, c := range changes {
					if c.New != nil && c.New.UID == uid(0) {
						cell, _ := c.New.Cell("guest-rv/out")
						got = append(got, seen{rv: c.New.ResourceVersion, out: cellText(cell), at: time.Now()})
					}
				}
			}))
			t.Cleanup(cancel)

			shortest := time.Hour
			made := 0
			for ; made < changes || (shortest >= plugin.FlushInterval/2 && made < 20*changes); made++ {
				time.Sleep(tc.pause)
				rv := itoa(made + 2)
				r.upsert(t, podsKey, 0, rv)
				// The listener hears of an output after the index has it.
				waitFor(t, 30*time.Second, "output of rv "+rv, func() bool {
					mu.Lock()
					defer mu.Unlock()
					return len(got) > 0 && got[len(got)-1].out == rv
				})
				mu.Lock()
				last, since := len(got)-1, len(got)-2
				if tc.focused {
					since--
				}
				if since >= 0 {
					shortest = min(shortest, got[last].at.Sub(got[since].at))
				}
				mu.Unlock()
			}
			mu.Lock()
			defer mu.Unlock()
			testza.AssertLen(t, got, 2*made, got)
			for k := range made {
				obj, out := got[2*k], got[2*k+1]
				prev, rv := itoa(k+1), itoa(k+2)
				testza.AssertEqual(t, seen{rv: rv, out: prev}, seen{rv: obj.rv, out: obj.out}, "the object change keeps the previous output")
				testza.AssertEqual(t, seen{rv: rv, out: rv}, seen{rv: out.rv, out: out.out}, "the new output replaces it in one update")
			}
			t.Logf("shortest wait for an output over %d changes: %v", made, shortest)
			testza.AssertTrue(t, shortest < plugin.FlushInterval/2, "every output waited for the flush interval: ", shortest)
		})
	}
}

// A Store released and stopped, then acquired again, shows the plugin output
// of its unchanged objects in its first Records and does not call the
// plugin for them again.
func TestReopenedStoreShowsTheLastOutputAtOnce(t *testing.T) {
	const n = 50
	r := newRetainRig(t, time.Millisecond, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release := r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	calls := r.e.Calls("guest-echo", "core.v1.pods")
	release()
	r.stopped(t, podsKey)

	st, _ = r.acquire(t, podsKey, 0, n, "1")
	waitFor(t, 30*time.Second, "built-in cells", func() bool { return count(st, n, "Name", isName) == n })
	testza.AssertEqual(t, n, count(st, n, "guest-echo/out", isUID), "the first Records lack the retained output")
	time.Sleep(4 * plugin.FlushInterval)
	testza.AssertEqual(t, calls, r.e.Calls("guest-echo", "core.v1.pods"), "unchanged objects were enriched again")
}

// Two contexts may reach the same cluster (two kubeconfig files defining
// "prod"): the same UIDs, different context ids. Each context's cells show
// the output the plugin computed for that context.
func TestSameObjectsInTwoContextsKeepTheirOwnOutput(t *testing.T) {
	const n = 5
	r := newRetainRig(t, time.Minute, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "context")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	a := realtime.SourceKey{Context: "k0000000001", GVR: "core.v1.pods"}
	b := realtime.SourceKey{Context: "k0000000002", GVR: "core.v1.pods"}
	sa, _ := r.acquire(t, a, 0, n, "1")
	sb, _ := r.acquire(t, b, 0, n, "1")
	waitFor(t, 30*time.Second, "both contexts' cells", func() bool {
		return count(sa, n, "guest-echo/out", isStr(a.Context)) == n && count(sb, n, "guest-echo/out", isStr(b.Context)) == n
	})
	time.Sleep(4 * plugin.FlushInterval)
	testza.AssertEqual(t, n, count(sa, n, "guest-echo/out", isStr(a.Context)))
	testza.AssertEqual(t, n, count(sb, n, "guest-echo/out", isStr(b.Context)))
	testza.AssertEqual(t, int64(2*n), r.e.Calls("guest-echo", "core.v1.pods"))
}

func itoa(i int) string { return strconv.Itoa(i) }
