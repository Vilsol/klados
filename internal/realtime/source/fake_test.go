package source_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func pod(uid, ns, name string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"spec":       map[string]any{"n": int64(1)},
	}}
	o.SetUID(types.UID(uid))
	o.SetNamespace(ns)
	o.SetName(name)
	return o
}

// fakeCluster is one collection behind a scriptable ListerWatcher: lists see
// the current objects at the current resourceVersion, watches get the events
// the test emits, and errors can be scripted per call.
type fakeCluster struct {
	mu       sync.Mutex
	objs     map[string]*unstructured.Unstructured
	rv       int
	watchers []*watch.RaceFreeFakeWatcher

	lists     atomic.Int32
	watches   atomic.Int32
	listErr   func(call int, opts metav1.ListOptions) error
	watchErr  func(call int, opts metav1.ListOptions) error
	watchOpts []metav1.ListOptions
	listOpts  []metav1.ListOptions
	watchList bool
	pageLimit int
}

func newFakeCluster() *fakeCluster {
	return &fakeCluster{objs: map[string]*unstructured.Unstructured{}, rv: 1}
}

func (c *fakeCluster) bump(o *unstructured.Unstructured) {
	c.rv++
	o.SetResourceVersion(strconv.Itoa(c.rv))
}

// put changes the cluster without telling any watch, as if it happened while
// the watch was down.
func (c *fakeCluster) put(objs ...*unstructured.Unstructured) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, o := range objs {
		c.bump(o)
		c.objs[string(o.GetUID())] = o
	}
}

func (c *fakeCluster) removeSilently(uid string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rv++
	delete(c.objs, uid)
}

// emit sends to the open watches. It waits for one: a Store is LIVE, and a
// watch call counted, a moment before the watch is open, and an event sent
// in between would be lost.
func (c *fakeCluster) emit(t watch.EventType, o runtime.Object) {
	var ws []*watch.RaceFreeFakeWatcher
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		c.mu.Lock()
		ws = slices.Clone(c.watchers)
		c.mu.Unlock()
		if slices.ContainsFunc(ws, func(w *watch.RaceFreeFakeWatcher) bool { return !w.IsStopped() }) {
			break
		}
	}
	for _, w := range ws {
		if !w.IsStopped() {
			w.Action(t, o.DeepCopyObject())
		}
	}
}

// add creates or updates o and tells the watch.
func (c *fakeCluster) add(o *unstructured.Unstructured) {
	c.mu.Lock()
	_, exists := c.objs[string(o.GetUID())]
	c.bump(o)
	c.objs[string(o.GetUID())] = o
	c.mu.Unlock()
	if exists {
		c.emit(watch.Modified, o)
	} else {
		c.emit(watch.Added, o)
	}
}

func (c *fakeCluster) remove(uid string) {
	c.mu.Lock()
	o := c.objs[uid]
	delete(c.objs, uid)
	c.rv++
	c.mu.Unlock()
	if o != nil {
		c.emit(watch.Deleted, o)
	}
}

func (c *fakeCluster) bookmark(rv string) {
	b := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Pod"}}
	b.SetResourceVersion(rv)
	c.emit(watch.Bookmark, b)
}

// closeWatches ends every open watch, as the server does on a timeout.
func (c *fakeCluster) closeWatches() {
	c.mu.Lock()
	ws := c.watchers
	c.watchers = nil
	c.mu.Unlock()
	for _, w := range ws {
		w.Stop()
	}
}

func (c *fakeCluster) watchError(code int32, reason metav1.StatusReason) {
	c.emit(watch.Error, &metav1.Status{Status: metav1.StatusFailure, Code: code, Reason: reason, Message: string(reason)})
}

func (c *fakeCluster) list(_ context.Context, opts metav1.ListOptions) (runtime.Object, error) {
	n := int(c.lists.Add(1))
	c.mu.Lock()
	c.listOpts = append(c.listOpts, opts)
	errFn := c.listErr
	c.mu.Unlock()
	if errFn != nil {
		if err := errFn(n, opts); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	uids := make([]string, 0, len(c.objs))
	for uid := range c.objs {
		uids = append(uids, uid)
	}
	slices.Sort(uids)
	start := 0
	if opts.Continue != "" {
		start, _ = strconv.Atoi(opts.Continue)
	}
	end := len(uids)
	list := &unstructured.UnstructuredList{Object: map[string]any{"apiVersion": "v1", "kind": "PodList"}}
	if c.pageLimit > 0 && opts.Limit > 0 && start+c.pageLimit < end {
		end = start + c.pageLimit
		list.SetContinue(strconv.Itoa(end))
		remaining := int64(len(uids) - end)
		list.SetRemainingItemCount(&remaining)
	}
	for _, uid := range uids[start:end] {
		list.Items = append(list.Items, *c.objs[uid].DeepCopy())
	}
	list.SetResourceVersion(strconv.Itoa(c.rv))
	return list, nil
}

func (c *fakeCluster) watch(_ context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	n := int(c.watches.Add(1))
	c.mu.Lock()
	c.watchOpts = append(c.watchOpts, opts)
	errFn := c.watchErr
	c.mu.Unlock()
	if errFn != nil {
		if err := errFn(n, opts); err != nil {
			return nil, err
		}
	}
	streaming := opts.SendInitialEvents != nil && *opts.SendInitialEvents
	if streaming && !c.watchList {
		return nil, apierrors.NewBadRequest("sendInitialEvents is not supported")
	}
	w := watch.NewRaceFreeFake()
	c.mu.Lock()
	c.watchers = append(c.watchers, w)
	var initial []*unstructured.Unstructured
	if streaming {
		for _, o := range c.objs {
			initial = append(initial, o.DeepCopy())
		}
	}
	rv := strconv.Itoa(c.rv)
	c.mu.Unlock()
	if streaming {
		go func() {
			for _, o := range initial {
				w.Add(o)
			}
			end := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Pod"}}
			end.SetResourceVersion(rv)
			end.SetAnnotations(map[string]string{metav1.InitialEventsAnnotationKey: "true"})
			w.Action(watch.Bookmark, end)
		}()
	}
	return w, nil
}

func (c *fakeCluster) lastWatchOpts() metav1.ListOptions {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.watchOpts[len(c.watchOpts)-1]
}

func (c *fakeCluster) setListErr(fn func(int, metav1.ListOptions) error) {
	c.mu.Lock()
	c.listErr = fn
	c.mu.Unlock()
}

func (c *fakeCluster) setWatchErr(fn func(int, metav1.ListOptions) error) {
	c.mu.Lock()
	c.watchErr = fn
	c.mu.Unlock()
}

// lw is the cluster as a client-go ListerWatcher, the way client-go's own
// reflector tests fake one.
func (c *fakeCluster) lw() cache.ListerWatcher {
	return &cache.ListWatch{ListWithContextFunc: c.list, WatchFuncWithContext: c.watch}
}

// fakeConn is a Connector serving fake clusters by namespace.
type fakeConn struct {
	mu           sync.Mutex
	clusters     map[string]*fakeCluster
	disconnected bool
	changed      chan struct{}
}

func newFakeConn() *fakeConn {
	return &fakeConn{clusters: map[string]*fakeCluster{}, changed: make(chan struct{})}
}

func (c *fakeConn) cluster(ns string) *fakeCluster {
	c.mu.Lock()
	defer c.mu.Unlock()
	fc := c.clusters[ns]
	if fc == nil {
		fc = newFakeCluster()
		c.clusters[ns] = fc
	}
	return fc
}

func (c *fakeConn) API(key realtime.SourceKey) (source.API, error) {
	c.mu.Lock()
	disconnected := c.disconnected
	c.mu.Unlock()
	if disconnected {
		return nil, source.ErrDisconnected
	}
	return source.FromListerWatcher(c.cluster(key.Namespace).lw()), nil
}

func (c *fakeConn) Changed(string) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changed
}

func (c *fakeConn) setConnected(connected bool) {
	c.mu.Lock()
	c.disconnected = !connected
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
}

func testOptions() source.Options {
	opts := source.DefaultOptions()
	opts.WatchList = false
	opts.Backoff = wait.Backoff{Duration: 20 * time.Millisecond, Factor: 2, Jitter: 0.1, Steps: 1 << 30, Cap: 200 * time.Millisecond}
	opts.PollInterval = 50 * time.Millisecond
	opts.ProgressInterval = 0
	return opts
}

// env is Stores over fake clusters, with the scripted Projector.
type env struct {
	t      *testing.T
	conn   *fakeConn
	info   *realtimetest.ClusterInfo
	proj   *realtimetest.Projector
	stores *store.Stores
}

func newEnv(t *testing.T, opts source.Options, cfg store.Config) *env {
	e := &env{t: t, conn: newFakeConn(), info: realtimetest.NewClusterInfo(), proj: realtimetest.NewProjector()}
	cfg.Info, cfg.Projector = e.info, e.proj
	cfg.Sources = source.NewFactory(e.conn, opts, nil)
	if cfg.Grace == 0 {
		cfg.Grace = time.Minute
	}
	e.stores = store.New(context.Background(), cfg)
	t.Cleanup(e.stores.Close)
	return e
}

func podKey(ns string) realtime.SourceKey {
	return realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: ns}
}

func (e *env) acquire(key realtime.SourceKey) realtime.Store {
	e.t.Helper()
	st, release, err := e.stores.Acquire(context.Background(), key)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(release)
	return st
}

func waitState(t *testing.T, st realtime.Store, state realtime.SourceState) {
	t.Helper()
	realtimetest.Eventually(t, fmt.Sprintf("state %v (now %v)", state, st.Status()), func() bool { return st.Status().State == state })
}

func hasUIDs(st realtime.Store, want ...string) bool {
	for _, u := range want {
		if st.Get(u) == nil {
			return false
		}
	}
	return true
}
