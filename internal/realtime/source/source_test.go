package source_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

var podsGR = schema.GroupResource{Resource: "pods"}

// The bug this redesign exists to kill: a pod deleted while the watch was
// down must not linger. The relist after the watch ends is reconciled by
// EndReplace.
func TestRelistRemovesObjectsDeletedWhileWatchWasDown(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"), pod("c", "ns", "c"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	testza.AssertTrue(t, hasUIDs(st, "a", "b", "c"))

	rec := realtimetest.NewRecorder(t)
	snap, cancel := st.Subscribe(rec)
	defer cancel()

	fc.setWatchErr(func(int, metav1.ListOptions) error { return apierrors.NewServiceUnavailable("apiserver restarting") })
	fc.closeWatches()
	fc.removeSilently("c")
	fc.put(pod("d", "ns", "d"))
	realtimetest.Eventually(t, "relisted", func() bool { return fc.lists.Load() >= 2 })
	fc.setWatchErr(nil)

	realtimetest.Eventually(t, "c reconciled away and d added", func() bool { return st.Get("c") == nil && st.Get("d") != nil })
	waitState(t, st, realtime.StateLive)
	// The listener gets the last batch a moment after the index has it.
	realtimetest.Eventually(t, "the listener saw the same", func() bool {
		m := rec.Apply(snap)
		return m["c"] == nil && m["d"] != nil && len(m) == 3
	})
}

func TestGoneRelistsAndReconciles(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	testza.AssertEqual(t, int32(1), fc.lists.Load())

	states := &stateRecorder{}
	_, cancel := st.Subscribe(states)
	defer cancel()

	fc.removeSilently("b")
	fc.watchError(410, metav1.StatusReasonExpired)

	realtimetest.Eventually(t, "b gone after the relist", func() bool { return st.Get("b") == nil })
	realtimetest.Eventually(t, "relist status seen", func() bool { return states.saw(realtime.StateRelisting) })
	waitState(t, st, realtime.StateLive)
	testza.AssertEqual(t, int32(2), fc.lists.Load())
	testza.AssertNotNil(t, st.Get("a"))
	testza.AssertFalse(t, states.saw(realtime.StateError), "a 410 is a relist, not an error")
}

type stateRecorder struct {
	mu     sync.Mutex
	states []realtime.SourceState
}

func (r *stateRecorder) OnChanges([]realtime.Change) {}

func (r *stateRecorder) OnStatus(s realtime.Status) {
	r.mu.Lock()
	r.states = append(r.states, s.State)
	r.mu.Unlock()
}

func (r *stateRecorder) saw(state realtime.SourceState) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.states, state)
}

func TestWatchErrorBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testOptions(), store.Config{})
		fc := e.conn.cluster("")
		fc.put(pod("a", "ns", "a"))
		fc.setWatchErr(func(int, metav1.ListOptions) error { return apierrors.NewInternalError(fmt.Errorf("etcd timeout")) })
		st := e.acquire(podKey(""))
		realtimetest.Eventually(t, "error state", func() bool { return st.Status().State == realtime.StateError })
		time.Sleep(500 * time.Millisecond)
		// 20 ms doubling to 200 ms over half a second is at most about seven
		// attempts; a hot loop makes thousands.
		calls := fc.watches.Load()
		testza.AssertTrue(t, calls >= 2 && calls <= 10, "watch calls in 500 ms: %d", calls)
		testza.AssertNotNil(t, st.Get("a"), "rows stay while the watch fails")

		fc.setWatchErr(nil)
		waitState(t, st, realtime.StateLive)
	})
}

func TestForbiddenStopsRetrying(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.setListErr(func(int, metav1.ListOptions) error { return apierrors.NewForbidden(podsGR, "", fmt.Errorf("no")) })
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateForbidden)
	before := fc.lists.Load()
	time.Sleep(300 * time.Millisecond)
	testza.AssertEqual(t, before, fc.lists.Load(), "a 403 is not retried on a timer")

	fc.setListErr(nil)
	fc.put(pod("a", "ns", "a"))
	e.conn.setConnected(true)
	waitState(t, st, realtime.StateLive)
	testza.AssertNotNil(t, st.Get("a"))
}

func TestForbiddenRetriesAfterPermissionsRefresh(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.setListErr(func(int, metav1.ListOptions) error { return apierrors.NewForbidden(podsGR, "", fmt.Errorf("no")) })
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateForbidden)
	fc.setListErr(nil)
	e.info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Known: true, ClusterWide: true})
	waitState(t, st, realtime.StateLive)
}

func TestNotFoundIsUnsupported(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.setListErr(func(int, metav1.ListOptions) error { return apierrors.NewNotFound(podsGR, "") })
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateUnsupported)
}

func TestWatchWithoutVerbPolls(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"))
	fc.setWatchErr(func(int, metav1.ListOptions) error { return apierrors.NewMethodNotSupported(podsGR, "watch") })
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StatePolling)
	fc.put(pod("b", "ns", "b"))
	fc.removeSilently("a")
	realtimetest.Eventually(t, "polled again", func() bool { return st.Get("b") != nil && st.Get("a") == nil })
}

// PodMetrics have no UID.
func TestObjectsWithoutUIDAreKept(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("", "ns", "a"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "the object", func() bool { return st.Get("ns/a") != nil })
	fc.remove("")
	realtimetest.Eventually(t, "its deletion", func() bool { return st.Get("ns/a") == nil })
}

func TestDisconnectedWaitsForReconnect(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)

	e.conn.setConnected(false)
	fc.closeWatches()
	waitState(t, st, realtime.StateDisconnected)
	testza.AssertNotNil(t, st.Get("a"), "rows stay while disconnected")

	fc.removeSilently("a")
	fc.put(pod("b", "ns", "b"))
	e.conn.setConnected(true)
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "reconciled", func() bool { return st.Get("a") == nil && st.Get("b") != nil })
}

// Bookmarks move the watch's resourceVersion forward without a Record, so a
// watch that ends normally resumes there instead of relisting.
func TestBookmarkResumesWithoutRelist(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "watching", func() bool { return fc.watches.Load() == 1 })
	testza.AssertTrue(t, fc.lastWatchOpts().AllowWatchBookmarks)

	rec := realtimetest.NewRecorder(t)
	_, cancel := st.Subscribe(rec)
	defer cancel()
	fc.add(pod("b", "ns", "b"))
	fc.bookmark("1000")
	realtimetest.Eventually(t, "b", func() bool { return st.Get("b") != nil })
	time.Sleep(50 * time.Millisecond)
	fc.closeWatches()

	realtimetest.Eventually(t, "re-watched", func() bool { return fc.watches.Load() == 2 })
	testza.AssertEqual(t, "1000", fc.lastWatchOpts().ResourceVersion)
	testza.AssertEqual(t, int32(1), fc.lists.Load(), "no relist")
	for _, c := range rec.Changes() {
		testza.AssertNotNil(t, c.New)
		testza.AssertEqual(t, "b", c.New.UID, "a bookmark produced a change")
	}
}

// By default the snapshot is a LIST from the watch cache (resourceVersion
// "0", no freshness wait), even where WatchList is served, and the watch
// starts at the list's resourceVersion: whatever changed after the cache's
// answer arrives on it.
func TestDefaultSnapshotListsFromTheWatchCache(t *testing.T) {
	opts := testOptions()
	opts.WatchList = source.DefaultOptions().WatchList
	e := newEnv(t, opts, store.Config{})
	fc := e.conn.cluster("")
	fc.watchList = true
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "watching", func() bool { return fc.watches.Load() == 1 })
	fc.mu.Lock()
	list, w := fc.listOpts[0], fc.watchOpts[0]
	fc.mu.Unlock()
	testza.AssertEqual(t, "0", list.ResourceVersion)
	testza.AssertEqual(t, metav1.ResourceVersionMatch(""), list.ResourceVersionMatch)
	testza.AssertNil(t, w.SendInitialEvents, "no WatchList unless asked for")
	testza.AssertEqual(t, "3", w.ResourceVersion, "the watch starts where the list ended")

	fc.remove("b")
	fc.add(pod("c", "ns", "c"))
	realtimetest.Eventually(t, "the watch caught up", func() bool { return st.Get("b") == nil && st.Get("c") != nil })
	testza.AssertEqual(t, int32(1), fc.lists.Load())
}

// A snapshot from a stale cache can be older than the watch history: the
// watch from its resourceVersion is refused with 410, which relists from that
// resourceVersion (not "0" again), and when even that is too old, from etcd
// (resourceVersion ""). None of it is an ERROR.
func TestExpiredSnapshotRelists(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"))
	fc.setWatchErr(func(call int, _ metav1.ListOptions) error {
		if call == 1 {
			// Changed since the snapshot, and the history is gone.
			fc.removeSilently("b")
			fc.put(pod("c", "ns", "c"))
			return apierrors.NewResourceExpired("too old resource version: 3 (10)")
		}
		return nil
	})
	fc.setListErr(func(call int, opts metav1.ListOptions) error {
		if call == 2 {
			return apierrors.NewResourceExpired("too old resource version: 3 (10)")
		}
		return nil
	})
	states := &stateRecorder{}
	st := e.acquire(podKey(""))
	_, cancel := st.Subscribe(states)
	defer cancel()
	realtimetest.Eventually(t, "relisted", func() bool { return fc.lists.Load() == 3 })
	waitState(t, st, realtime.StateLive)
	realtimetest.Eventually(t, "reconciled", func() bool { return st.Get("b") == nil && st.Get("c") != nil && st.Get("a") != nil })
	fc.mu.Lock()
	var rvs []string
	for _, o := range fc.listOpts {
		rvs = append(rvs, o.ResourceVersion)
	}
	fc.mu.Unlock()
	testza.AssertEqual(t, []string{"0", "3", ""}, rvs)
	testza.AssertFalse(t, states.saw(realtime.StateError), "an expired snapshot is a relist, not an error")
}

// A server without a watch cache answers the resourceVersion "0" list from
// etcd in pages of the limit the reflector asks for.
func TestServerWithoutWatchCachePagesTheSnapshot(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.pageLimit = 2
	for i := range 7 {
		fc.put(pod(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i)))
	}
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	testza.AssertEqual(t, 7, st.(*store.Store).Len())
	testza.AssertEqual(t, int32(4), fc.lists.Load())
	fc.mu.Lock()
	first := fc.listOpts[0]
	fc.mu.Unlock()
	testza.AssertEqual(t, "0", first.ResourceVersion)
	testza.AssertEqual(t, int64(500), first.Limit)
}

// A paged snapshot knows from its first page how many objects to expect, and
// says so in the status the Store publishes.
func TestPagedSnapshotReportsProgress(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.pageLimit = 2
	for i := range 7 {
		fc.put(pod(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i)))
	}
	subscribed := make(chan struct{})
	fc.setListErr(func(int, metav1.ListOptions) error { <-subscribed; return nil })
	st := e.acquire(podKey(""))
	statuses := &statusRecorder{}
	_, cancel := st.Subscribe(statuses)
	defer cancel()
	close(subscribed)
	// Listeners get statuses after the Store has them.
	realtimetest.Eventually(t, "LIVE delivered", func() bool {
		all := statuses.all()
		return len(all) > 0 && all[len(all)-1].State == realtime.StateLive
	})
	var progress [][2]int64
	for _, s := range statuses.all() {
		if s.State == realtime.StateSyncing && s.Expected > 0 {
			progress = append(progress, [2]int64{s.Loaded, s.Expected})
		}
	}
	testza.AssertEqual(t, [][2]int64{{2, 7}, {4, 7}, {6, 7}}, progress)
	testza.AssertEqual(t, int64(0), st.Status().Expected)
}

type statusRecorder struct {
	mu       sync.Mutex
	statuses []realtime.Status
}

func (r *statusRecorder) OnChanges([]realtime.Change) {}

func (r *statusRecorder) OnStatus(s realtime.Status) {
	r.mu.Lock()
	r.statuses = append(r.statuses, s)
	r.mu.Unlock()
}

func (r *statusRecorder) all() []realtime.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.statuses)
}

func TestWatchListStreamsTheInitialList(t *testing.T) {
	opts := testOptions()
	opts.WatchList = true
	e := newEnv(t, opts, store.Config{})
	fc := e.conn.cluster("")
	fc.watchList = true
	fc.put(pod("a", "ns", "a"), pod("b", "ns", "b"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	testza.AssertTrue(t, hasUIDs(st, "a", "b"))
	testza.AssertEqual(t, int32(0), fc.lists.Load(), "the initial list streamed through the watch")

	fc.removeSilently("b")
	fc.watchError(410, metav1.StatusReasonExpired)
	realtimetest.Eventually(t, "b reconciled away by the streamed relist", func() bool { return st.Get("b") == nil })
	testza.AssertEqual(t, int32(0), fc.lists.Load())
}

func TestWatchListFallsBackToPagedList(t *testing.T) {
	opts := testOptions()
	opts.WatchList = true
	e := newEnv(t, opts, store.Config{})
	fc := e.conn.cluster("")
	fc.pageLimit = 2
	for i := range 7 {
		fc.put(pod(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i)))
	}
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)
	testza.AssertEqual(t, 7, st.(*store.Store).Len())
	testza.AssertTrue(t, fc.lists.Load() >= 4, "paged: %d list calls", fc.lists.Load())
}

// A blocked object-watch subscriber and a slow Store listener must not pace
// ingest: every commit lands while both are held in their first call, and
// what piled up reaches the listener merged.
func TestSlowSubscribersDoNotStallIngest(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("w", "ns", "watched"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)

	block := make(chan struct{})
	defer close(block)
	objects := store.NewObjects(e.stores, e.proj)
	w, release, err := objects.Watch(context.Background(), realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "ns", Name: "watched"}, realtime.FidelityFull, nil)
	testza.AssertNoError(t, err)
	defer release()
	var entered atomic.Bool
	cancelW := w.Subscribe(func() {
		entered.Store(true)
		<-block
	})
	defer cancelW()
	fc.add(pod("w", "ns", "watched"))
	realtimetest.Eventually(t, "the subscriber is held", entered.Load)

	var calls atomic.Int32
	slow := &slowListener{block: make(chan struct{}), calls: &calls}
	unblock := sync.OnceFunc(func() { close(slow.block) })
	defer unblock()
	_, cancelSlow := st.Subscribe(slow)
	defer cancelSlow()

	const n = 3000
	for i := range n {
		uid := fmt.Sprintf("u%d", i)
		fc.add(pod(uid, "ns", fmt.Sprintf("p%d", i)))
		if i%10 == 0 {
			fc.add(pod("w", "ns", "watched"))
		}
		if i%80 == 79 {
			// The fake watch buffers 100 events.
			realtimetest.Eventually(t, "drained", func() bool { return st.Get(uid) != nil })
		}
	}
	realtimetest.Eventually(t, "every commit applied", func() bool { return st.Get(fmt.Sprintf("u%d", n-1)) != nil })
	realtimetest.Eventually(t, "the listener is held in its first call", func() bool { return calls.Load() == 1 })
	unblock()
	realtimetest.Eventually(t, "the listener got the last commit", func() bool { return slow.last.Load() == int32(n-1) })
	testza.AssertTrue(t, calls.Load() < n/4, "slow listener calls: %d", calls.Load())
}

// slowListener is held in every call until block closes; last is the
// highest N of the pods u<N> it got.
type slowListener struct {
	block chan struct{}
	calls *atomic.Int32
	last  atomic.Int32
}

func (s *slowListener) OnChanges(changes []realtime.Change) {
	s.calls.Add(1)
	<-s.block
	for _, c := range changes {
		var n int32
		if _, err := fmt.Sscanf(c.New.UID, "u%d", &n); err == nil {
			s.last.Store(max(s.last.Load(), n))
		}
	}
}

func (s *slowListener) OnStatus(realtime.Status) {}

// A cluster-wide 403 makes the scope namespace-only; a namespace whose own
// list is refused is left out and the Coverage reports PARTIAL.
func TestPartiallyForbiddenScope(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	e.info.SetAccess("c", "core.v1.pods", realtime.ListAccess{Namespaces: []string{"a", "b"}})
	e.conn.cluster("").setListErr(func(int, metav1.ListOptions) error { return apierrors.NewForbidden(podsGR, "", fmt.Errorf("no")) })
	e.conn.cluster("b").setListErr(func(int, metav1.ListOptions) error { return apierrors.NewForbidden(podsGR, "", fmt.Errorf("no")) })
	e.conn.cluster("a").put(pod("x", "a", "x"))

	cov, release, err := e.stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: "core.v1.pods"})
	testza.AssertNoError(t, err)
	defer release()
	realtimetest.Eventually(t, "only namespace a", func() bool {
		cs := cov.Current()
		return len(cs.Stores) == 1 && cs.Stores[0].Key().Namespace == "a" && cs.Partial != ""
	})
	cs := cov.Current()
	waitState(t, cs.Stores[0], realtime.StateLive)
	testza.AssertNotNil(t, cs.Stores[0].Get("x"))

	sel, releaseSel, err := e.stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: []string{"b"}})
	testza.AssertNoError(t, err)
	defer releaseSel()
	realtimetest.Eventually(t, "b alone is forbidden", func() bool {
		cs := sel.Current()
		return len(cs.Stores) == 0 && cs.Status.State == realtime.StateForbidden
	})
}
