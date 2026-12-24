package source_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

var (
	secretsKey = realtime.SourceKey{Context: "c", GVR: "core.v1.secrets", Namespace: "ns"}
	helmStep   = realtime.LoadStep{FieldSelector: realtimetest.HelmStep, Fidelity: realtime.FidelityMetadata}
)

const helmPayload = "H4sIAAAAAAAA-a-release-payload"

// secretServer is an API server for Secrets. It honours metadata requests
// unless ignoreMetadata is set, then answers with full objects as an
// aggregated API without metadata support does. Every Secret is a Helm
// release Secret with a payload.
type secretServer struct {
	t              *testing.T
	srv            *httptest.Server
	ignoreMetadata bool
	// Answer every request with 400 when its field selector contains this.
	badField string

	mu      sync.Mutex
	accepts []string
	queries []string
	lists   atomic.Int32
}

func newSecretServer(t *testing.T, ignoreMetadata bool) *secretServer {
	s := &secretServer{t: t, ignoreMetadata: ignoreMetadata}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

func secretMeta(name, rv string) map[string]any {
	return map[string]any{
		"name": name, "namespace": "ns", "uid": "uid-" + name, "resourceVersion": rv,
		"labels":        map[string]any{"owner": "helm", "status": "deployed"},
		"managedFields": []any{map[string]any{"manager": "helm", "operation": "Update"}},
	}
}

func (s *secretServer) object(name, rv string, metadata bool) map[string]any {
	if metadata {
		return map[string]any{"kind": "PartialObjectMetadata", "apiVersion": "meta.k8s.io/v1", "metadata": secretMeta(name, rv)}
	}
	return map[string]any{"kind": "Secret", "apiVersion": "v1", "metadata": secretMeta(name, rv), "type": realtimetest.HelmType,
		"data": map[string]any{"release": helmPayload}}
}

func (s *secretServer) serve(w http.ResponseWriter, r *http.Request) {
	accept, query := r.Header.Get("Accept"), r.URL.Query()
	s.mu.Lock()
	s.accepts = append(s.accepts, accept)
	s.queries = append(s.queries, query.Get("fieldSelector"))
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if s.badField != "" && strings.Contains(query.Get("fieldSelector"), s.badField) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400,"message":"field label not supported: %s"}`, s.badField)
		return
	}
	if query.Get("watch") != "" {
		metadata := !s.ignoreMetadata && strings.Contains(accept, "as=PartialObjectMetadata;")
		enc := jsonLine(w)
		enc(map[string]any{"type": "ADDED", "object": s.object("b", "12", metadata)})
		enc(map[string]any{"type": "DELETED", "object": s.object("b", "13", metadata)})
		<-r.Context().Done()
		return
	}
	s.lists.Add(1)
	metadata := !s.ignoreMetadata && strings.Contains(accept, "as=PartialObjectMetadataList")
	list := map[string]any{"kind": "SecretList", "apiVersion": "v1", "metadata": map[string]any{"resourceVersion": "10"}}
	if metadata {
		list["kind"], list["apiVersion"] = "PartialObjectMetadataList", "meta.k8s.io/v1"
	}
	item := s.object("a", "5", metadata)
	if !metadata {
		// Built-in lists leave kind and apiVersion out of their items.
		delete(item, "kind")
		delete(item, "apiVersion")
	}
	list["items"] = []any{item}
	jsonLine(w)(list)
}

func jsonLine(w http.ResponseWriter) func(any) {
	return func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		_, _ = w.Write(append(raw, '\n'))
		w.(http.Flusher).Flush()
	}
}

func (s *secretServer) api(t *testing.T, key realtime.SourceKey) *source.RESTAPI {
	api, err := source.NewRESTAPI(&rest.Config{Host: s.srv.URL}, key, "Secret")
	testza.AssertNoError(t, err)
	return api
}

func (s *secretServer) last() (accept, selector string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepts[len(s.accepts)-1], s.queries[len(s.queries)-1]
}

// assertHelmMetadata checks what a metadata step yields for a Helm release
// Secret: the kind's own apiVersion and kind, metadata as sent, the type the
// selector fixes, and nothing else.
func assertHelmMetadata(t *testing.T, u *unstructured.Unstructured, name string) {
	t.Helper()
	testza.AssertEqual(t, "v1", u.GetAPIVersion())
	testza.AssertEqual(t, "Secret", u.GetKind())
	testza.AssertEqual(t, name, u.GetName())
	testza.AssertEqual(t, "helm", u.GetLabels()["owner"])
	testza.AssertEqual(t, realtimetest.HelmType, u.Object["type"])
	_, hasData := u.Object["data"]
	testza.AssertFalse(t, hasData, "a metadata object holds no data")
	testza.AssertLen(t, u.Object, 4, "apiVersion, kind, metadata and type only: %v", u.Object)
}

func listAll(t *testing.T, api source.API) []*unstructured.Unstructured {
	t.Helper()
	var items []*unstructured.Unstructured
	_, err := api.List(context.Background(), metav1.ListOptions{ResourceVersion: "0"}, func(u *unstructured.Unstructured) { items = append(items, u) })
	testza.AssertNoError(t, err)
	return items
}

func watchTwo(t *testing.T, api source.API) []watch.Event {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := api.Watch(ctx, metav1.ListOptions{ResourceVersion: "10"})
	testza.AssertNoError(t, err)
	defer w.Stop()
	var events []watch.Event
	for len(events) < 2 {
		select {
		case e := <-w.ResultChan():
			events = append(events, e)
		case <-time.After(30 * time.Second):
			t.Fatal("watch events did not arrive")
		}
	}
	return events
}

func TestMetadataStepRequestsPartialObjectMetadata(t *testing.T) {
	s := newSecretServer(t, false)
	api := s.api(t, secretsKey).ForStep(helmStep)

	items := listAll(t, api)
	accept, selector := s.last()
	testza.AssertEqual(t, "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1, application/json", accept)
	testza.AssertEqual(t, realtimetest.HelmStep, selector)
	testza.AssertLen(t, items, 1)
	assertHelmMetadata(t, items[0], "a")

	events := watchTwo(t, api)
	accept, selector = s.last()
	testza.AssertEqual(t, "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1, application/json", accept)
	testza.AssertEqual(t, realtimetest.HelmStep, selector)
	testza.AssertEqual(t, watch.Added, events[0].Type)
	assertHelmMetadata(t, events[0].Object.(*unstructured.Unstructured), "b")
	testza.AssertEqual(t, watch.Deleted, events[1].Type)
	assertHelmMetadata(t, events[1].Object.(*unstructured.Unstructured), "b")
}

func TestMetadataStepCutsDownFullResponses(t *testing.T) {
	s := newSecretServer(t, true)
	api := s.api(t, secretsKey).ForStep(helmStep)
	items := listAll(t, api)
	testza.AssertLen(t, items, 1)
	assertHelmMetadata(t, items[0], "a")
	for _, e := range watchTwo(t, api) {
		assertHelmMetadata(t, e.Object.(*unstructured.Unstructured), "b")
	}
}

func TestFullStepsKeepTheirRequests(t *testing.T) {
	s := newSecretServer(t, false)
	base := s.api(t, realtime.SourceKey{Context: "c", GVR: "core.v1.secrets", Namespace: "ns", FieldSelector: "metadata.name=a"})
	testza.AssertEqual(t, source.API(base), base.ForStep(realtime.DefaultPlan().Steps[0]), "the default step is the key's API")
	api := base.ForStep(realtime.LoadStep{FieldSelector: realtimetest.NonHelmStep, Fidelity: realtime.FidelityFull})
	testza.AssertEqual(t, api, base.ForStep(realtime.LoadStep{FieldSelector: realtimetest.NonHelmStep, Fidelity: realtime.FidelityFull}), "a step's API is built once")

	items := listAll(t, api)
	accept, selector := s.last()
	testza.AssertEqual(t, "application/json", accept)
	testza.AssertEqual(t, "metadata.name=a,"+realtimetest.NonHelmStep, selector)
	testza.AssertEqual(t, helmPayload, items[0].Object["data"].(map[string]any)["release"])
	watchTwo(t, api)
	_, selector = s.last()
	testza.AssertEqual(t, "metadata.name=a,"+realtimetest.NonHelmStep, selector)
}

// An API that knows nothing of steps (in-process fakes) gets the step's
// selector in its options and has its objects cut down on the client.
func TestStepsOverAPlainAPI(t *testing.T) {
	fc := newFakeCluster()
	o := pod("a", "ns", "a")
	o.Object["type"] = "ignored"
	fc.put(o)
	conn := newFakeConn()
	conn.clusters[""] = fc
	step := realtime.LoadStep{FieldSelector: "type=x", Fidelity: realtime.FidelityMetadata}
	sink := newRecordingSink()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		source.NewStep(conn, podKey(""), step, testOptions()).Run(ctx, sink)
	}()
	realtimetest.Eventually(t, "listed", func() bool { return len(sink.objects()) == 1 })
	got := sink.objects()[0]
	testza.AssertEqual(t, "Pod", got.GetKind())
	testza.AssertEqual(t, "x", got.Object["type"], "the selector's field is filled in")
	_, hasSpec := got.Object["spec"]
	testza.AssertFalse(t, hasSpec)
	fc.mu.Lock()
	testza.AssertEqual(t, "type=x", fc.listOpts[0].FieldSelector)
	fc.mu.Unlock()
	cancel()
	<-done
}

// A watch DELETED event's resourceVersion reaches the Sink.
func TestWatchDeleteCarriesItsResourceVersion(t *testing.T) {
	conn := newFakeConn()
	fc := conn.cluster("")
	a := pod("a", "ns", "a")
	fc.put(a)
	sink := newRecordingSink()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		source.New(conn, podKey(""), testOptions()).Run(ctx, sink)
	}()
	realtimetest.Eventually(t, "live", func() bool { return sink.state() == realtime.StateLive })
	realtimetest.Eventually(t, "watching", func() bool { return fc.watches.Load() > 0 })
	fc.remove("a")
	realtimetest.Eventually(t, "deleted", func() bool { return len(sink.deletes()) == 1 })
	testza.AssertEqual(t, [2]string{"a", a.GetResourceVersion()}, sink.deletes()[0])
	cancel()
	<-done
}

// A request the API server refuses as malformed is INVALID_QUERY, not
// retried on a timer.
func TestBadRequestIsInvalidQuery(t *testing.T) {
	s := newSecretServer(t, false)
	s.badField = "type"
	stores := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
		Sources: source.NewFactory(apiConn{s.api(t, secretsKey).ForStep(realtime.LoadStep{FieldSelector: "type=x", Fidelity: realtime.FidelityFull})}, testOptions(), nil),
		Grace:   time.Minute})
	t.Cleanup(stores.Close)
	st, release, err := stores.Acquire(context.Background(), secretsKey)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	waitState(t, st, realtime.StateInvalidQuery)
	testza.AssertContains(t, st.Status().Message, "field label not supported: type")
	before := s.lists.Load()
	time.Sleep(200 * time.Millisecond)
	testza.AssertEqual(t, before, s.lists.Load(), "a 400 is not retried on a timer")
}

// The Secrets plan end to end over a server that cannot select on type: the
// refused step makes the Store fall back to the default plan.
func TestARefusedStepFallsBackToTheDefaultPlan(t *testing.T) {
	s := newSecretServer(t, false)
	s.badField = "type"
	plans := realtimetest.NewPlans()
	plans.Set("c", secretsKey.GVR, realtimetest.SecretsPlan(false, realtime.FullSweepAlways))
	// Requests are recorded as the client sends them: a request of a refused
	// step sent before the restart may reach the server after the default
	// plan's, which says nothing about who still sends.
	sent := &sentRequests{}
	api, err := source.NewRESTAPI(&rest.Config{Host: s.srv.URL, WrapTransport: sent.wrap}, secretsKey, "Secret")
	testza.AssertNoError(t, err)
	runs := &stepRuns{}
	factory := source.NewFactory(apiConn{api}, testOptions(), nil)
	stores := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
		Sources: runs.wrap(factory), Plans: plans, Grace: time.Minute})
	t.Cleanup(stores.Close)
	st, release, err := stores.Acquire(context.Background(), secretsKey)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	realtimetest.Eventually(t, "loaded in full by the default plan", func() bool {
		r := st.Get("uid-a")
		return r != nil && !r.MetadataOnly && st.Status().State == realtime.StateLive
	})
	realtimetest.Eventually(t, "the refused steps' Sources ended", func() bool { return runs.running(true) == 0 })
	ended := len(sent.selectors())
	realtimetest.Never(t, "a request with a selector after the refused steps ended", 100*time.Millisecond, func() bool {
		for _, sel := range sent.selectors()[ended:] {
			if sel != "" {
				return true
			}
		}
		return false
	})
	testza.AssertEqual(t, 1, runs.running(false), "the default step's Source runs")
	testza.AssertContains(t, sent.selectors(), "", "the default plan lists without a selector")
}

// sentRequests records the field selector of every request as the client
// sends it.
type sentRequests struct {
	mu   sync.Mutex
	sels []string
}

func (r *sentRequests) wrap(next http.RoundTripper) http.RoundTripper {
	return roundTripper(func(req *http.Request) (*http.Response, error) {
		r.mu.Lock()
		r.sels = append(r.sels, req.URL.Query().Get("fieldSelector"))
		r.mu.Unlock()
		return next.RoundTrip(req)
	})
}

func (r *sentRequests) selectors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sels...)
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stepRuns counts the Sources running, by whether their step has a
// selector.
type stepRuns struct {
	mu          sync.Mutex
	withSel, no int
}

func (c *stepRuns) wrap(f realtime.SourceFactory) realtime.SourceFactory {
	return func(key realtime.SourceKey, step realtime.LoadStep) (realtime.Source, error) {
		src, err := f(key, step)
		if err != nil {
			return nil, err
		}
		return countedRun{src, c, step.FieldSelector != ""}, nil
	}
}

func (c *stepRuns) add(sel bool, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if sel {
		c.withSel += n
	} else {
		c.no += n
	}
}

func (c *stepRuns) running(sel bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if sel {
		return c.withSel
	}
	return c.no
}

type countedRun struct {
	inner realtime.Source
	c     *stepRuns
	sel   bool
}

func (r countedRun) Run(ctx context.Context, sink realtime.Sink) {
	r.c.add(r.sel, 1)
	defer r.c.add(r.sel, -1)
	r.inner.Run(ctx, sink)
}

// A metadata step through the reflector and a Store: metadata Records, and
// the page line says whether the server honoured the request.
func TestMetadataStepLoadsMetadataRecords(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		t.Run(fmt.Sprintf("server ignores metadata: %t", ignore), func(t *testing.T) {
			logs := &syncBuffer{}
			ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			s := newSecretServer(t, ignore)
			plans := realtimetest.NewPlans()
			plans.Set("c", secretsKey.GVR, realtime.LoadPlan{Steps: []realtime.LoadStep{{Fidelity: realtime.FidelityMetadata}}})
			stores := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
				Sources: source.NewFactory(apiConn{s.api(t, secretsKey)}, testOptions(), nil), Plans: plans, Grace: time.Minute})
			t.Cleanup(stores.Close)
			st, release, err := stores.Acquire(ctx, secretsKey)
			testza.AssertNoError(t, err)
			t.Cleanup(release)
			realtimetest.Eventually(t, "a metadata Record", func() bool {
				r := st.Get("uid-a")
				return r != nil && r.MetadataOnly && st.Status().State == realtime.StateLive
			})
			r := st.Get("uid-a")
			testza.AssertNotContains(t, string(r.Object.JSON()), helmPayload)
			testza.AssertContains(t, string(r.Object.JSON()), `"kind":"Secret"`)
			realtimetest.Eventually(t, "page line", func() bool { return strings.Contains(logs.String(), "msg=rt.source.page ") })
			page := ""
			for l := range strings.SplitSeq(logs.String(), "\n") {
				if strings.Contains(l, "msg=rt.source.page ") {
					page = l
				}
			}
			testza.AssertContains(t, page, "step=0 fidelity=metadata")
			testza.AssertContains(t, page, fmt.Sprintf("partial=%t", !ignore))
			testza.AssertNotContains(t, logs.String(), helmPayload)
		})
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// recordingSink records what a Source writes.
type recordingSink struct {
	mu   sync.Mutex
	objs []*unstructured.Unstructured
	dels [][2]string
	last realtime.Status
}

func newRecordingSink() *recordingSink { return &recordingSink{} }

func (s *recordingSink) BeginReplace() {}
func (s *recordingSink) Upsert(o *unstructured.Unstructured) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objs = append(s.objs, o)
}

func (s *recordingSink) Delete(uid, rv string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dels = append(s.dels, [2]string{uid, rv})
}
func (s *recordingSink) EndReplace(string) {}
func (s *recordingSink) SetStatus(st realtime.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = st
}

func (s *recordingSink) objects() []*unstructured.Unstructured {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*unstructured.Unstructured(nil), s.objs...)
}

func (s *recordingSink) deletes() [][2]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][2]string(nil), s.dels...)
}

func (s *recordingSink) state() realtime.SourceState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last.State
}
