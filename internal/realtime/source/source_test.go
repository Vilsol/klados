package source_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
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
	m := rec.Apply(snap)
	testza.AssertNil(t, m["c"])
	testza.AssertNotNil(t, m["d"])
	testza.AssertLen(t, m, 3)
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
// ingest: commits keep landing while they lag.
func TestSlowSubscribersDoNotStallIngest(t *testing.T) {
	e := newEnv(t, testOptions(), store.Config{})
	fc := e.conn.cluster("")
	fc.put(pod("w", "ns", "watched"))
	st := e.acquire(podKey(""))
	waitState(t, st, realtime.StateLive)

	block := make(chan struct{})
	defer close(block)
	objects := store.NewObjects(e.stores, e.proj)
	w, release, err := objects.Watch(context.Background(), realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "ns", Name: "watched"}, nil)
	testza.AssertNoError(t, err)
	defer release()
	var entered atomic.Bool
	cancelW := w.Subscribe(func() {
		entered.Store(true)
		<-block
	})
	defer cancelW()

	var calls atomic.Int32
	slow := &slowListener{delay: 20 * time.Millisecond, calls: &calls}
	_, cancelSlow := st.Subscribe(slow)
	defer cancelSlow()

	const n = 3000
	start := time.Now()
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
	elapsed := time.Since(start)
	testza.AssertTrue(t, entered.Load(), "the blocked subscriber was called")
	// One 20 ms call per commit would take a minute; merged deliveries take
	// a handful of calls.
	testza.AssertTrue(t, elapsed < 10*time.Second, "ingest took %v", elapsed)
	testza.AssertTrue(t, calls.Load() < n/4, "slow listener calls: %d", calls.Load())
}

type slowListener struct {
	delay time.Duration
	calls *atomic.Int32
}

func (s *slowListener) OnChanges([]realtime.Change) {
	s.calls.Add(1)
	time.Sleep(s.delay)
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
