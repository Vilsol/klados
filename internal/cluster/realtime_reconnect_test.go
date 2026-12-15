package cluster

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// endpoints serve one synthetic cluster at several URLs, one per kubeconfig
// generation, and count pod lists and open pod watches per URL: which
// connection a request came from.
type endpoints struct {
	cluster *synthetic.Cluster

	mu      sync.Mutex
	lists   map[string]int
	open    map[string]int
	servers []*httptest.Server
}

// newEndpoints closes its servers in a cleanup registered first, so it runs
// after the cleanups that stop the clients.
func newEndpoints(t *testing.T) *endpoints {
	e := &endpoints{
		cluster: synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 10}, Namespaces: 2, History: 1024}),
		lists:   map[string]int{},
		open:    map[string]int{},
	}
	t.Cleanup(func() {
		for _, srv := range e.servers {
			srv.Close()
		}
	})
	return e
}

func (e *endpoints) serve(name string) string {
	h := e.cluster.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/pods" {
			h.ServeHTTP(w, r)
			return
		}
		watching := r.URL.Query().Get("watch") == "true"
		e.mu.Lock()
		if watching {
			e.open[name]++
		} else {
			e.lists[name]++
		}
		e.mu.Unlock()
		if watching {
			defer func() {
				e.mu.Lock()
				e.open[name]--
				e.mu.Unlock()
			}()
		}
		h.ServeHTTP(w, r)
	}))
	e.servers = append(e.servers, srv)
	return srv.URL
}

func (e *endpoints) counts(name string) (lists, watches int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lists[name], e.open[name]
}

// reconnectSink records what a Source delivers: its state, the objects of
// its last snapshot and changes, and how many snapshots it completed.
type reconnectSink struct {
	mu      sync.Mutex
	state   realtime.SourceState
	objs    map[string]bool
	pending map[string]bool
	snaps   int
}

func (k *reconnectSink) BeginReplace() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.pending = map[string]bool{}
}

func (k *reconnectSink) Upsert(obj *unstructured.Unstructured) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.objs[string(obj.GetUID())] = true
	if k.pending != nil {
		k.pending[string(obj.GetUID())] = true
	}
}

func (k *reconnectSink) Delete(uid, _ string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.objs, uid)
}

func (k *reconnectSink) EndReplace(string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.pending == nil {
		return
	}
	k.objs, k.pending = k.pending, nil
	k.snaps++
}

func (k *reconnectSink) SetStatus(st realtime.Status) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.state = st.State
}

func (k *reconnectSink) await(t *testing.T, what string, cond func(state realtime.SourceState, objs, snaps int) bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		k.mu.Lock()
		ok := cond(k.state, len(k.objs), k.snaps)
		k.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitWatching waits until only the endpoint named has a pod watch open.
func (e *endpoints) awaitWatching(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		e.mu.Lock()
		only := e.open[name] > 0
		for n, open := range e.open {
			if n != name && open > 0 {
				only = false
			}
		}
		e.mu.Unlock()
		if only {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the watch to move to %s", name)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A realtime Source on the Manager's RealtimeConnector follows the Manager's
// connection: when a kubeconfig change or re-import replaces the connection,
// the Source drops every request of the old one, shows DISCONNECTED while
// there is none, and relists on the new one, so a change made at the cluster
// meanwhile shows up. A health recovery relists as well.
func TestRealtimeSourceRelistsWhenTheConnectionIsReplaced(t *testing.T) {
	api := newEndpoints(t)
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("kind", "default", api.serve("first"), "admin", "token-1"))

	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{a}))
	kind := onlyID(t, m, "kind")
	testza.AssertNoError(t, m.Connect(context.Background(), string(kind)))
	t.Cleanup(func() { _ = m.DisconnectAll() })

	opts := source.DefaultOptions()
	opts.Backoff = wait.Backoff{Duration: 10 * time.Millisecond, Factor: 2, Steps: 1 << 20, Cap: 100 * time.Millisecond}
	src := source.New(m.RealtimeConnector(), realtime.SourceKey{Context: string(kind), GVR: synthetic.GVRPods}, opts)
	sink := &reconnectSink{objs: map[string]bool{}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		src.Run(ctx, sink)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	live := func(objs, snaps int) func(realtime.SourceState, int, int) bool {
		return func(state realtime.SourceState, o, s int) bool {
			return state == realtime.StateLive && o == objs && s >= snaps
		}
	}
	disconnected := func(state realtime.SourceState, _, _ int) bool { return state == realtime.StateDisconnected }
	sink.await(t, "the first list", live(10, 1))
	api.awaitWatching(t, "first")

	// The context's entry changed in its own file (server and credentials):
	// the reload reports it, and AppService.reconnectChangedContexts
	// disconnects and connects it.
	second := api.serve("second")
	writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("kind", "default", second, "admin", "token-2"))
	testza.AssertEqual(t, []string{string(kind)}, m.ReloadKubeconfigs([]string{a}))
	testza.AssertNoError(t, m.Disconnect(string(kind)))
	sink.await(t, "disconnected", disconnected)
	testza.AssertNoError(t, api.cluster.Delete(synthetic.GVRPods, 0))
	testza.AssertNoError(t, m.Connect(context.Background(), string(kind)))
	sink.await(t, "a relist on the new connection", live(9, 2))
	api.awaitWatching(t, "second")
	lists, _ := api.counts("second")
	testza.AssertTrue(t, lists > 0, "the relist did not use the new connection")

	// The file moved (same name, server and user, so the context keeps its
	// id): the reload disconnects it itself, since its credentials now come
	// from another file; connecting again uses that file.
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("kind", "default", second, "admin", "token-3"))
	testza.AssertLen(t, m.ReloadKubeconfigs([]string{b}), 0)
	testza.AssertEqual(t, kind, onlyID(t, m, "kind"), "re-homed")
	_, err := m.GetConnection(string(kind))
	testza.AssertNotNil(t, err, "the move kept the old connection")
	sink.await(t, "disconnected by the move", disconnected)
	testza.AssertNoError(t, api.cluster.Delete(synthetic.GVRPods, 1))
	moved, _ := api.counts("second")
	testza.AssertNoError(t, m.Connect(context.Background(), string(kind)))
	sink.await(t, "a relist on the moved file", live(8, 3))
	relisted, _ := api.counts("second")
	testza.AssertTrue(t, relisted > moved, "the relist did not use the moved file's connection")

	// The health monitor's recovery hook relists too.
	before, _ := api.counts("second")
	m.runHooks(m.onRecovery, kind)
	sink.await(t, "a relist after a recovery", live(8, 4))
	after, _ := api.counts("second")
	testza.AssertTrue(t, after > before, "a recovery did not list again")
}

// A reconnect leaves the connector holding REST clients of the new
// connection only: the old connection's cached clients go with it.
func TestRealtimeConnectorDropsTheOldConnectionsClients(t *testing.T) {
	api := newEndpoints(t)
	a := writeKubeconfigFile(t, t.TempDir(), "a.yaml", tokenKubeconfig("kind", "default", api.serve("first"), "admin", "token-1"))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{a}))
	kind := onlyID(t, m, "kind")
	t.Cleanup(func() { _ = m.DisconnectAll() })
	c := m.RealtimeConnector()
	key := realtime.SourceKey{Context: string(kind), GVR: synthetic.GVRPods}
	cached := func() []*Connection {
		c.mu.Lock()
		defer c.mu.Unlock()
		var conns []*Connection
		for conn := range c.apis {
			conns = append(conns, conn)
		}
		return conns
	}

	for range 3 {
		testza.AssertNoError(t, m.Connect(context.Background(), string(kind)))
		conn, err := m.GetConnection(string(kind))
		testza.AssertNoError(t, err)
		_, err = c.API(key)
		testza.AssertNoError(t, err)
		got := cached()
		testza.AssertTrue(t, len(got) == 1 && got[0] == conn, "only the live connection's clients: %d cached", len(got))
		testza.AssertNoError(t, m.Disconnect(string(kind)))
		testza.AssertTrue(t, len(cached()) == 0, "a disconnect drops its clients")
	}
}
