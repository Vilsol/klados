package source_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

func collect(t *testing.T, body string, apiVersion, kind string) ([]*unstructured.Unstructured, metav1.ListMeta) {
	t.Helper()
	var items []*unstructured.Unstructured
	meta, err := source.DecodeList(strings.NewReader(body), apiVersion, kind, func(u *unstructured.Unstructured) { items = append(items, u) })
	testza.AssertNoError(t, err)
	return items, meta
}

func TestDecodeListBuiltin(t *testing.T) {
	body := `{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"42","continue":"next"},
		"items":[{"metadata":{"name":"a","uid":"u1"},"spec":{"n":3,"f":1.5,"big":9007199254740993}},{"metadata":{"name":"b","uid":"u2"}}]}`
	items, meta := collect(t, body, "", "")
	testza.AssertEqual(t, "42", meta.ResourceVersion)
	testza.AssertEqual(t, "next", meta.Continue)
	testza.AssertLen(t, items, 2)
	testza.AssertEqual(t, "a", items[0].GetName())
	testza.AssertEqual(t, "Pod", items[0].GetKind())
	testza.AssertEqual(t, "v1", items[0].GetAPIVersion())
	n, _, _ := unstructured.NestedInt64(items[0].Object, "spec", "n")
	testza.AssertEqual(t, int64(3), n)
	big, _, _ := unstructured.NestedInt64(items[0].Object, "spec", "big")
	testza.AssertEqual(t, int64(9007199254740993), big)
	f, _, _ := unstructured.NestedFloat64(items[0].Object, "spec", "f")
	testza.AssertEqual(t, 1.5, f)
}

// Custom resource lists are encoded as maps, so items come before kind and
// metadata; the items carry their own kind.
func TestDecodeListCustomResource(t *testing.T) {
	body := `{"apiVersion":"example.com/v1","items":[{"apiVersion":"example.com/v1","kind":"Widget","metadata":{"name":"w","uid":"u"}}],"kind":"WidgetList","metadata":{"resourceVersion":"7"}}`
	items, meta := collect(t, body, "example.com/v1", "Widget")
	testza.AssertEqual(t, "7", meta.ResourceVersion)
	testza.AssertLen(t, items, 1)
	testza.AssertEqual(t, "Widget", items[0].GetKind())
}

// Items are decoded on several goroutines but handed on in the order they
// arrived. Sizes vary a lot, so a large item finishes after the small ones
// queued behind it.
func TestDecodeListKeepsArrivalOrder(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[`)
	const n = 3000
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		pad := strings.Repeat(`{"k":"v"},`, (i%7)*(i%7)*40)
		fmt.Fprintf(&b, `{"metadata":{"name":"p%05d","uid":"u%d"},"spec":{"pad":[%s{}]}}`, i, i, pad)
	}
	b.WriteString(`]}`)
	items, _ := collect(t, b.String(), "", "")
	testza.AssertLen(t, items, n)
	for i, it := range items {
		if want := fmt.Sprintf("p%05d", i); it.GetName() != want {
			t.Fatalf("item %d is %s, want %s", i, it.GetName(), want)
		}
	}
}

// apiConn serves one API for every key and never changes.
type apiConn struct{ api source.API }

func (c apiConn) API(realtime.SourceKey) (source.API, error) { return c.api, nil }
func (apiConn) Changed(string) <-chan struct{}                { return nil }

// The first load of a kind is committed in the order the server listed it,
// through the parallel list decode and the Store's parallel ingest workers.
func TestFirstLoadIsCommittedInArrivalOrder(t *testing.T) {
	const n = 2000
	var order []string
	var b strings.Builder
	b.WriteString(`{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"5"},"items":[`)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		uid := fmt.Sprintf("u%04d", (i*7919)%n)
		order = append(order, uid)
		pad := strings.Repeat("x", (i%5)*2000)
		fmt.Fprintf(&b, `{"metadata":{"namespace":"ns%02d","name":"p%04d","uid":%q,"resourceVersion":"3"},"spec":{"pad":%q}}`, i/100, i, uid, pad)
	}
	b.WriteString(`]}`)
	body := b.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("watch") != "" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	api, err := source.NewRESTAPI(&rest.Config{Host: srv.URL}, podKey(""), "Pod")
	testza.AssertNoError(t, err)
	stores := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
		Sources: source.NewFactory(apiConn{api}, testOptions(), nil), Grace: time.Minute})
	defer stores.Close()
	st, release, err := stores.Acquire(context.Background(), podKey(""))
	testza.AssertNoError(t, err)
	defer release()
	rec := realtimetest.NewRecorder(t)
	snap, cancel := st.Subscribe(rec)
	defer cancel()
	testza.AssertLen(t, snap, 0)
	waitState(t, st, realtime.StateLive)
	// Store.Status can be LIVE before the last batch reached the listener;
	// the listener's own LIVE comes after it.
	realtimetest.Eventually(t, "listener live", func() bool { return rec.LastStatus().State == realtime.StateLive })
	var got []string
	for _, c := range rec.Changes() {
		got = append(got, c.New.UID)
	}
	testza.AssertEqual(t, order, got)
}

// A busy API server refuses some requests and says when to come back. The page of
// a long list that it refuses is asked for again, and not the whole list, which
// would never end where one of a hundred pages is refused each time.
func TestARefusedPageDoesNotBeginTheListAgain(t *testing.T) {
	const pages = 12
	var mu sync.Mutex
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		if q.Get("watch") != "" {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		page := q.Get("continue")
		mu.Lock()
		asked[page]++
		first := asked[page] == 1
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"TooManyRequests","code":429,"message":"too many requests"}`))
			return
		}
		n, _ := strconv.Atoi(page)
		next := ""
		if n+1 < pages {
			next = strconv.Itoa(n + 1)
		}
		fmt.Fprintf(w, `{"kind":"EventList","apiVersion":"v1","metadata":{"resourceVersion":"5","continue":%q},"items":[{"metadata":{"namespace":"a","name":"e%d","uid":"u%d","resourceVersion":"3"}}]}`, next, n, n)
	}))
	defer srv.Close()
	key := realtime.SourceKey{Context: "c", GVR: "core.v1.events"}
	api, err := source.NewRESTAPI(&rest.Config{Host: srv.URL}, key, "Event")
	testza.AssertNoError(t, err)
	stores := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
		Sources: source.NewFactory(apiConn{api}, testOptions(), nil)})
	defer stores.Close()
	st, release, err := stores.Acquire(context.Background(), key)
	testza.AssertNoError(t, err)
	defer release()
	waitState(t, st, realtime.StateLive)
	mu.Lock()
	defer mu.Unlock()
	testza.AssertLen(t, asked, pages)
	for page, n := range asked {
		testza.AssertEqual(t, 2, n, "page %q", page)
	}
}

func TestDecodeListNullItems(t *testing.T) {
	items, meta := collect(t, `{"kind":"PodList","metadata":{"resourceVersion":"1"},"items":null}`, "v1", "Pod")
	testza.AssertLen(t, items, 0)
	testza.AssertEqual(t, "1", meta.ResourceVersion)
}

func TestRESTAPIStreamsListsAndMapsErrors(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if strings.Contains(r.URL.Path, "/namespaces/denied/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods is forbidden"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"9"},"items":[{"metadata":{"name":"a","uid":"u1"}}]}`))
	}))
	defer srv.Close()
	cfg := &rest.Config{Host: srv.URL}

	api, err := source.NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "ns", FieldSelector: "spec.nodeName=n1"}, "Pod")
	testza.AssertNoError(t, err)
	var names []string
	meta, err := api.List(context.Background(), metav1.ListOptions{Limit: 500, ResourceVersion: "0"}, func(u *unstructured.Unstructured) { names = append(names, u.GetName()) })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "9", meta.ResourceVersion)
	testza.AssertEqual(t, []string{"a"}, names)
	testza.AssertContains(t, gotQuery, "fieldSelector=spec.nodeName%3Dn1")
	testza.AssertContains(t, gotQuery, "limit=500")

	denied, err := source.NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "denied"}, "Pod")
	testza.AssertNoError(t, err)
	_, err = denied.List(context.Background(), metav1.ListOptions{}, func(*unstructured.Unstructured) {})
	testza.AssertTrue(t, apierrors.IsForbidden(err), "error %v", err)
}
