package engine_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"google.golang.org/protobuf/encoding/protojson"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
)

// Load plans end to end (docs/REALTIME_REDESIGN.md, section 22): the real
// reflector over the synthetic cluster's HTTP API (metadata requests take
// the REST path), the app's Plans over the built-in descriptors, the real
// Session.

// gatedCluster is a synthetic cluster behind an HTTP server that can hold
// or fail the pod lists of one fidelity.
type gatedCluster struct {
	*synthetic.Cluster
	url string

	mu       sync.Mutex
	holdFull chan struct{}
	holdMeta chan struct{}
	failFull bool
	// Cluster-wide pod lists and watches answer 403; namespaced ones work.
	denyClusterWide bool
	// Lists that waited for a hold.
	held atomic.Int64
}

func newGatedCluster(t *testing.T, cfg synthetic.Config) *gatedCluster {
	t.Helper()
	g := &gatedCluster{Cluster: synthetic.New(cfg)}
	inner := g.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pods := strings.HasSuffix(r.URL.Path, "/pods") && !strings.Contains(r.URL.Query().Get("fieldSelector"), "metadata.name="); pods {
			meta := strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadata")
			list := r.URL.Query().Get("watch") == ""
			g.mu.Lock()
			hold, fail := g.holdMeta, false
			if !meta {
				hold, fail = g.holdFull, g.failFull
			}
			denied := g.denyClusterWide && r.URL.Path == "/api/v1/pods"
			g.mu.Unlock()
			if denied {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","message":"pods is forbidden","reason":"Forbidden","code":403}`))
				return
			}
			if fail {
				http.Error(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"synthetic outage","code":500}`, http.StatusInternalServerError)
				return
			}
			if hold != nil && list {
				g.held.Add(1)
				select {
				case <-hold:
				case <-r.Context().Done():
					return
				}
			}
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	g.url = srv.URL
	return g
}

// hold makes full (or metadata) lists of pods wait; the returned func lets
// them through.
func (g *gatedCluster) hold(full bool) (release func()) {
	ch := make(chan struct{})
	g.mu.Lock()
	if full {
		g.holdFull = ch
	} else {
		g.holdMeta = ch
	}
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if full {
				g.holdFull = nil
			} else {
				g.holdMeta = nil
			}
			g.mu.Unlock()
			close(ch)
		})
	}
}

func (g *gatedCluster) setFailFull(fail bool) {
	g.mu.Lock()
	g.failFull = fail
	g.mu.Unlock()
}

func (g *gatedCluster) served(kind string) synthetic.RequestStats { return g.Stats()[kind] }

// planStack is the stack over a gated cluster with the app's Plans over the
// built-in descriptors (d) and settings.
type planStack struct {
	*stack
	g     *gatedCluster
	d     *descriptors
	plans *engine.Plans
}

func newPlanStack(t *testing.T, cfg synthetic.Config, settings config.LoadingSettings, autoLimit int) *planStack {
	t.Helper()
	return newPlanStackWith(t, cfg, settings, stackOptions{autoLimit: autoLimit})
}

// newPlanStackWith takes the descriptors and Plans from newPlanStack, the
// rest from o.
func newPlanStackWith(t *testing.T, cfg synthetic.Config, settings config.LoadingSettings, o stackOptions) *planStack {
	t.Helper()
	g := newGatedCluster(t, cfg)
	conn, err := synthetic.HTTPConnector(g.url)
	testza.AssertNoError(t, err)
	d := builtinDescriptors()
	plans := engine.NewPlans(context.Background(), d.get, nil, settings)
	o.descriptors, o.plans = d, plans
	s := newStackWith(t, conn, o)
	s.cluster = g.Cluster
	return &planStack{stack: s, g: g, d: d, plans: plans}
}

func metadataFirst(sweep string) config.LoadingSettings { return global(on(true), sweep) }

func pods(n int) synthetic.Config {
	return synthetic.Config{Count: map[string]int{synthetic.GVRPods: n}, Namespaces: 4, History: 4096}
}

const (
	podStatus   = 3 // podsQuery's Status column
	podRestarts = 2
)

func pending(r *kladosv1.Row, i int) bool {
	return r.GetCells()[i].GetState() == kladosv1.CellState_CELL_STATE_PENDING
}

// every reports whether the window holds n rows, all received, each
// satisfying cond.
func every(v *view, n int, cond func(*kladosv1.Row) bool) bool {
	if len(v.ids) != n {
		return false
	}
	for _, id := range v.ids {
		r := v.rows[id]
		if r == nil || !cond(r) {
			return false
		}
	}
	return true
}

// detailsDone: the last status is of the window's query, LIVE, with no
// details missing, and no row waits for details.
func detailsDone(v *view) bool {
	st := v.last()
	return st.GetQueryRev() == v.rev && live(v) && st.GetDetailsPending() == 0 && !st.GetDetailsOnDemand() &&
		every(v, len(v.ids), func(r *kladosv1.Row) bool { return !pending(r, podStatus) })
}

// at is cond for the window of query rev.
func at(rev uint32, cond func(*view) bool) func(*view) bool {
	return func(v *view) bool { return v.rev == rev && cond(v) }
}

func TestSecretsLoadWithoutHelmPayloads(t *testing.T) {
	cfg := synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 60}, Namespaces: 2, HelmSecrets: 40, HelmPayloadBytes: 4096}
	s := newPlanStack(t, cfg, config.LoadingSettings{}, 0)
	c := s.dial(true, 0)
	c.open(1, &kladosv1.ViewQuery{Context: ctxName, Gvr: synthetic.GVRSecrets, Sort: &kladosv1.Sort{ColumnId: "Name"}, ColumnIds: []string{"Name", "Type", "Keys"}}, 100)
	c.wait(1, "every Secret, Helm rows with Type and one key", func(v *view) bool {
		helm := 0
		ok := live(v) && every(v, 60, func(r *kladosv1.Row) bool {
			if !strings.HasPrefix(r.GetName(), "sh.helm.release.v1.") {
				k, isInt := cell(r, 2).(int64)
				return isInt && k > 0 && cell(r, 1) != "helm.sh/release.v1"
			}
			helm++
			return cell(r, 1) == "helm.sh/release.v1" && cell(r, 2) == int64(1)
		})
		return ok && helm == 40 && v.last().GetDetailsPending() == 0
	})
	stats := s.g.Stats()
	var payload int64
	for _, st := range stats {
		payload += st.PayloadBytes
	}
	testza.AssertEqual(t, int64(0), payload, "Helm payload bytes served for the list: %v", stats)
	testza.AssertEqual(t, int64(40), stats["secrets list metadata"].Objects)
	testza.AssertEqual(t, int64(20), stats["secrets list full"].Objects)

	// The drawer: a single-object Store fetches the whole Secret.
	var helmName, ns string
	for i := range 60 {
		if n := s.g.Name(synthetic.GVRSecrets, i); strings.HasPrefix(n, "sh.helm.release.v1.") {
			helmName, ns = n, s.g.Namespace(synthetic.GVRSecrets, i)
			break
		}
	}
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 7, Context: ctxName, Gvr: synthetic.GVRSecrets, Namespace: ns, Name: helmName, IncludeObject: true,
	}}})
	c.waitObject(7, "the whole Helm release Secret", func(o *kladosv1.ObjectState) bool {
		if !o.GetExists() || o.GetFidelity() != kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL {
			return false
		}
		var obj struct {
			Type string            `json:"type"`
			Data map[string]string `json:"data"`
		}
		_ = json.Unmarshal(o.GetObjectJson(), &obj)
		_, ok := obj.Data["release"]
		return ok && obj.Type == "helm.sh/release.v1" && len(obj.Data) == 1
	})
	var served int64
	for _, st := range s.g.Stats() {
		served += st.PayloadBytes
	}
	testza.AssertTrue(t, served > 0 && served <= 4096, "the drawer served %d payload bytes, want that Secret's once", served)
}

func TestMetadataFirstPodsEndToEnd(t *testing.T) {
	s := newPlanStack(t, pods(120), metadataFirst(config.FullSweepAlways), 0)
	release := s.g.hold(true)
	defer release()
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "rows complete, sorted, details pending", func(v *view) bool {
		st := v.last()
		return live(v) && v.total == 120 && st.GetDetailsPending() == 120 && !st.GetDetailsOnDemand() &&
			slicesEqual(v.names(), podNames(s.cluster, span(0, 120)...)) && every(v, 120, func(r *kladosv1.Row) bool { return pending(r, podStatus) && pending(r, podRestarts) })
	})
	testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests)
	realtimetest.Eventually(t, "the full list asked for", func() bool { return s.g.held.Load() == 1 })

	release()
	c.wait(1, "details complete", detailsDone)
	c.mu.Lock()
	statuses := c.views[1].statuses
	c.mu.Unlock()
	started, ended := false, false
	for _, st := range statuses {
		p := st.GetDetailsPending()
		if ended && p > 0 {
			t.Fatalf("details_pending rose after it ended: %v", statuses)
		}
		started = started || p > 0
		ended = started && p == 0
	}
	st := s.podStore()
	realtimetest.Eventually(t, "the first sweep retired", func() bool { d := st.Status().Details; return d == realtime.Details{} })
	testza.AssertEqual(t, 120, st.(*store.Store).Len())
	testza.AssertFalse(t, st.Get(s.cluster.UID(synthetic.GVRPods, 3)).MetadataOnly)

	// Steady state: one full watch.
	testza.AssertNoError(t, s.cluster.Update(synthetic.GVRPods, 5))
	c.wait(1, "a change", func(v *view) bool { return cell(v.row("pod-0000005"), podRestarts) == int64(1) })
	testza.AssertNoError(t, s.cluster.Delete(synthetic.GVRPods, 6))
	c.wait(1, "a delete", func(v *view) bool { return v.total == 119 && v.row("pod-0000006") == nil })
	testza.AssertEqual(t, int64(1), s.g.served("pods list metadata").Requests)
	testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// onDemandStack is pods loaded metadata first with the full sweep on
// demand, the view open and waiting for demand.
func onDemandStack(t *testing.T) (*planStack, *client) {
	s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepOnDemand), 0)
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	c.wait(1, "rows complete, details on demand", func(v *view) bool {
		st := v.last()
		return live(v) && v.total == 60 && st.GetDetailsOnDemand() && st.GetDetailsPending() == 60 && every(v, 60, func(r *kladosv1.Row) bool { return pending(r, podStatus) })
	})
	testza.AssertEqual(t, int64(0), s.g.served("pods list full").Requests, "a full list without demand")
	return s, c
}

func TestOnDemandStartsTheFullSweepOnlyOnDemand(t *testing.T) {
	demanded := func(t *testing.T, s *planStack, c *client, rev uint32) {
		t.Helper()
		c.wait(1, "details after demand", at(rev, func(v *view) bool { return v.total == 60 && detailsDone(v) }))
		testza.AssertEqual(t, int64(1), s.g.served("pods list full").Requests)
	}
	t.Run("Load details", func(t *testing.T) {
		s, c := onDemandStack(t)
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_LoadDetails{LoadDetails: &kladosv1.LoadDetails{ViewId: 1}}})
		demanded(t, s, c, 1)
	})
	t.Run("sort by a detail column", func(t *testing.T) {
		s, c := onDemandStack(t)
		q := podsQuery()
		q.Sort = &kladosv1.Sort{ColumnId: "Restarts"}
		c.update(1, q, 500)
		demanded(t, s, c, 2)
	})
	t.Run("CEL filter on a detail column", func(t *testing.T) {
		s, c := onDemandStack(t)
		q := podsQuery()
		q.Filter = &kladosv1.Filter{Cel: `status.phase != ""`}
		c.update(1, q, 500)
		demanded(t, s, c, 2)
	})
	t.Run("export", func(t *testing.T) {
		s, c := onDemandStack(t)
		code, partial := export(t, s.stack, podsQuery())
		testza.AssertEqual(t, http.StatusOK, code)
		testza.AssertEqual(t, "0", partial, "objects exported as metadata")
		demanded(t, s, c, 1)
	})
	t.Run("not the drawer", func(t *testing.T) {
		s, c := onDemandStack(t)
		ns := s.cluster.Namespace(synthetic.GVRPods, 4)
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
			WatchId: 3, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: ns, Name: "pod-0000004", IncludeObject: true, CellIds: []string{"Status"},
		}}})
		c.waitObject(3, "the whole pod", func(o *kladosv1.ObjectState) bool {
			return o.GetExists() && o.GetFidelity() == kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL && o.GetCells()[0].GetS() != ""
		})
		realtimetest.Never(t, "the full sweep started by the drawer", 300*time.Millisecond, func() bool {
			return !s.podStore().Status().Details.OnDemand || s.g.served("pods list full").Objects > 1
		})
	})
}

// export runs the app's view export (GET /download/view) on q and returns
// the status code and the count of objects written as metadata.
func export(t *testing.T, s *stack, q *kladosv1.ViewQuery) (int, string) {
	t.Helper()
	raw, err := protojson.Marshal(q)
	testza.AssertNoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "/download/view?format=json&query="+url.QueryEscape(string(raw)), nil)
	rec := httptest.NewRecorder()
	server.NewViewExport(context.Background(), s.eng.Views, nil).Download(rec, req)
	return rec.Code, rec.Result().Trailer.Get("X-Klados-Export-Partial")
}
