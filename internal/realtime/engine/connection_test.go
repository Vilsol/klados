package engine_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/rest"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// apiServer serves a synthetic cluster over HTTP and counts what the real
// reflector does against it: lists, and watches open per bearer token.
type apiServer struct {
	cluster *synthetic.Cluster
	url     string
	lists   atomic.Int64

	mu   sync.Mutex
	open map[string]int
	// While cuts < limit, every watch connection is dropped at its second
	// write after arming, mid-frame when mid is set.
	cuts, limit int
	mid         bool
}

func newAPIServer(t *testing.T) *apiServer {
	a := &apiServer{cluster: synthetic.New(small()), open: map[string]int{}}
	h := a.cluster.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/pods" {
			h.ServeHTTP(w, r)
			return
		}
		if r.URL.Query().Get("watch") != "true" {
			a.lists.Add(1)
			h.ServeHTTP(w, r)
			return
		}
		token := r.Header.Get("Authorization")
		a.mu.Lock()
		a.open[token]++
		a.mu.Unlock()
		w = &cutWriter{ResponseWriter: w, api: a}
		defer func() {
			a.mu.Lock()
			a.open[token]--
			a.mu.Unlock()
		}()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	a.url = srv.URL
	return a
}

func (a *apiServer) watching(token string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open["Bearer "+token]
}

// conn is a Connector like cluster.RealtimeConnector: an API per connection
// built from that connection's rest.Config, ErrDisconnected while there is
// none, and Changed closed at every connect and disconnect.
type conn struct {
	url string

	mu      sync.Mutex
	token   string
	changed chan struct{}
}

func (c *conn) API(key realtime.SourceKey) (source.API, error) {
	c.mu.Lock()
	token := c.token
	c.mu.Unlock()
	if token == "" {
		return nil, source.ErrDisconnected
	}
	return source.NewRESTAPI(&rest.Config{Host: c.url, BearerToken: token, QPS: 1000, Burst: 1000}, key, "Pod")
}

func (c *conn) Changed(string) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changed == nil {
		c.changed = make(chan struct{})
	}
	return c.changed
}

// connect switches to token; "" disconnects (a removed context stays so).
func (c *conn) connect(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
	if c.changed != nil {
		close(c.changed)
		c.changed = nil
	}
}

func state(want kladosv1.SourceState) func(*view) bool {
	return func(v *view) bool { return v.state == want }
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// cutWriter lets one write of a watch response through once the server is
// armed, then drops the connection on the next: before it (a cut between
// frames) or halfway through it (a cut mid-frame).
type cutWriter struct {
	http.ResponseWriter
	api    *apiServer
	writes int
}

func (w *cutWriter) Write(p []byte) (int, error) {
	a := w.api
	a.mu.Lock()
	if a.cuts >= a.limit {
		a.mu.Unlock()
		return w.ResponseWriter.Write(p)
	}
	w.writes++
	if w.writes < 2 {
		a.mu.Unlock()
		return w.ResponseWriter.Write(p)
	}
	a.cuts++
	mid := a.mid
	a.mu.Unlock()
	if mid {
		_, _ = w.ResponseWriter.Write(p[:len(p)/2])
	}
	w.ResponseWriter.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func (w *cutWriter) Flush() { w.ResponseWriter.(http.Flusher).Flush() }

// A watch connection that breaks is resumed from the last resourceVersion,
// as client-go's own watcher does: no relist, and the view stays LIVE. Only
// a 410 relists (TestPodDeletedWhileTheWatchIsDownDisappearsAfterTheRelist).
func TestABrokenWatchResumesWithoutRelisting(t *testing.T) {
	for _, mid := range []bool{false, true} {
		name := "between frames"
		if mid {
			name = "mid-frame"
		}
		t.Run(name, func(t *testing.T) {
			api := newAPIServer(t)
			s := newStackOver(t, &conn{url: api.url, token: "alice"})
			s.cluster = api.cluster
			c := s.dial(true, 0)
			c.open(1, podsQuery(), 500)
			c.wait(1, "live", func(v *view) bool { return live(v) && v.total == 120 })
			lists := api.lists.Load()
			c.mu.Lock()
			seen := len(c.views[1].states)
			c.mu.Unlock()

			api.mu.Lock()
			api.limit, api.mid = 3, mid
			api.mu.Unlock()
			// Events go on until every cut was made: how many of them one
			// write carries, and how long a resume takes, is up to the
			// machine.
			i := 0
			waitFor(t, "the watch to be cut", func() bool {
				testza.AssertNoError(t, api.cluster.Update(synthetic.GVRPods, i%40))
				i++
				api.mu.Lock()
				defer api.mu.Unlock()
				return api.cuts == api.limit
			})
			testza.AssertNoError(t, api.cluster.Delete(synthetic.GVRPods, 50))
			c.wait(1, "delete seen", func(v *view) bool { return v.total == 119 })
			testza.AssertEqual(t, lists, api.lists.Load(), "a broken watch relisted")
			c.mu.Lock()
			testza.AssertFalse(t, slices.Contains(c.views[1].states[seen:], kladosv1.SourceState_SOURCE_STATE_ERROR), "a routine reconnect showed ERROR: %v", c.views[1].states[seen:])
			c.mu.Unlock()
		})
	}
}

// Section 5.4: on disconnect the Sources of the context stop and their Views
// report DISCONNECTED, keeping their rows; on reconnect they relist with the
// new connection. A credential change (kubeconfig rotated, the Manager
// reconnects) stops every watch made with the old credentials at once.
func TestConnectionChangesStopAndRestartSources(t *testing.T) {
	api := newAPIServer(t)
	cn := &conn{url: api.url, token: "alice"}
	s := newStackOver(t, cn)
	s.cluster = api.cluster
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "live", func(v *view) bool { return live(v) && v.total == 120 })

	cn.connect("")
	c.wait(1, "disconnected, rows kept", func(v *view) bool {
		return v.state == kladosv1.SourceState_SOURCE_STATE_DISCONNECTED && v.total == 120
	})
	waitFor(t, "no watch outlives the disconnect", func() bool { return api.watching("alice") == 0 })
	testza.AssertNoError(t, api.cluster.Delete(synthetic.GVRPods, 0))
	time.Sleep(200 * time.Millisecond)
	c.mu.Lock()
	testza.AssertEqual(t, uint32(120), c.views[1].total, "a disconnected view still followed the cluster")
	c.mu.Unlock()

	cn.connect("bob")
	c.wait(1, "live again with the change", func(v *view) bool { return live(v) && v.total == 119 })
	testza.AssertEqual(t, 0, api.watching("alice"))

	// Credentials rotated while connected: the Manager reconnects, which
	// signals the context once.
	cn.connect("carol")
	waitFor(t, "old credentials dropped", func() bool { return api.watching("bob") == 0 && api.watching("carol") > 0 })
	c.wait(1, "live on the new credentials", func(v *view) bool { return live(v) && v.total == 119 })

	// Context removed from the kubeconfig: it never comes back.
	cn.connect("")
	c.wait(1, "disconnected for good", state(kladosv1.SourceState_SOURCE_STATE_DISCONNECTED))
	waitFor(t, "no watch outlives the removal", func() bool { return api.watching("carol") == 0 })
}
