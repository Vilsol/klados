package source_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// watchBody is a watch stream with every event type, numbers of every
// shape, escapes, nulls and nesting, an initial-events bookmark and a 410.
func watchBody(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, `{"type":"ADDED","object":{"apiVersion":"v1","kind":"Pod","metadata":{"name":"p%d","namespace":"ns","uid":"u%d","resourceVersion":"%d","labels":{"a\"b":"c\\ndé"},"annotations":null},"spec":{"n":%d,"f":1.5,"e":1e3,"big":9007199254740993,"neg":-7,"list":[1,2.5,{"x":[true,false,null]}],"empty":{},"none":[]},"status":{"phase":"Running"}}}`+"\n", i, i, 100+i, i)
	}
	b.WriteString(`{"type":"MODIFIED","object":{"apiVersion":"v1","kind":"Pod","metadata":{"name":"p0","namespace":"ns","uid":"u0","resourceVersion":"900"},"spec":{"n":-1}}}` + "\n")
	b.WriteString(`{"type":"BOOKMARK","object":{"apiVersion":"v1","kind":"Pod","metadata":{"resourceVersion":"901","annotations":{"k8s.io/initial-events-end":"true"}}}}` + "\n")
	b.WriteString(`{"type":"DELETED","object":{"apiVersion":"v1","kind":"Pod","metadata":{"name":"p1","namespace":"ns","uid":"u1","resourceVersion":"902"}}}`)
	b.WriteString(`{"type":"ERROR","object":{"kind":"Status","apiVersion":"v1","metadata":{},"status":"Failure","message":"too old resource version: 1 (900)","reason":"Expired","code":410}}` + "\n")
	return b.String()
}

func collectEvents(t *testing.T, w watch.Interface) []watch.Event {
	t.Helper()
	var out []watch.Event
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-w.ResultChan():
			if !ok {
				return out
			}
			out = append(out, ev)
		case <-timeout:
			t.Fatal("watch did not end")
		}
	}
}

// The one-pass decoder yields what client-go's dynamic watch yields for the
// same bytes: types, objects (numbers as int64 and float64), bookmarks and
// errors (compared as the API errors the reflector derives from them).
func TestWatchDecodesLikeClientGo(t *testing.T) {
	body := watchBody(300)
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if strings.Contains(r.URL.Path, "/namespaces/denied/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods is forbidden"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	cfg := &rest.Config{Host: srv.URL}
	dyn, err := dynamic.NewForConfig(cfg)
	testza.AssertNoError(t, err)
	opts := metav1.ListOptions{ResourceVersion: "5", AllowWatchBookmarks: true}

	ref, err := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace("ns").Watch(context.Background(), opts)
	testza.AssertNoError(t, err)
	want := collectEvents(t, ref)
	api, err := source.NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "ns", FieldSelector: "spec.nodeName=n1"}, "Pod")
	testza.AssertNoError(t, err)
	w, err := api.Watch(context.Background(), opts)
	testza.AssertNoError(t, err)
	got := collectEvents(t, w)

	testza.AssertEqual(t, 304, len(want), "client-go's events")
	testza.AssertEqual(t, len(want), len(got))
	for i := range want {
		testza.AssertEqual(t, want[i].Type, got[i].Type, "event %d", i)
		if want[i].Type == watch.Error {
			we, ge := apierrors.FromObject(want[i].Object), apierrors.FromObject(got[i].Object)
			testza.AssertTrue(t, apierrors.IsResourceExpired(ge), "event %d: %v", i, ge)
			testza.AssertEqual(t, we.Error(), ge.Error())
			testza.AssertEqual(t, apierrors.ReasonForError(we), apierrors.ReasonForError(ge))
			continue
		}
		testza.AssertEqual(t, want[i].Object.(*unstructured.Unstructured).Object, got[i].Object.(*unstructured.Unstructured).Object, "event %d", i)
	}
	q := queries[len(queries)-1]
	testza.AssertContains(t, q, "watch=true")
	testza.AssertContains(t, q, "allowWatchBookmarks=true")
	testza.AssertContains(t, q, "resourceVersion=5")
	testza.AssertContains(t, q, "fieldSelector=spec.nodeName%3Dn1")

	denied, err := source.NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "denied"}, "Pod")
	testza.AssertNoError(t, err)
	_, err = denied.Watch(context.Background(), metav1.ListOptions{})
	testza.AssertTrue(t, apierrors.IsForbidden(err), "error %v", err)
}

// A frame that does not decode ends the watch with an Error event; a stream
// cut inside a frame ends it quietly, so the reflector resumes; Stop ends it
// at once.
func TestWatchEndsOnBadFramesAndStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("resourceVersion") {
		case "bad":
			_, _ = w.Write([]byte(`{"type":"ADDED","object":{"metadata":{"name":"a"}}}` + "\n" + `{"type":"ADDED","object":{"metadata":}}` + "\n"))
			return
		case "cut":
			_, _ = w.Write([]byte(`{"type":"ADDED","object":{"metadata":{"name":"a"}}}` + "\n" + `{"type":"ADDED","object":{"metadata":`))
			return
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	api, err := source.NewRESTAPI(&rest.Config{Host: srv.URL}, realtime.SourceKey{GVR: "core.v1.pods"}, "Pod")
	testza.AssertNoError(t, err)

	w, err := api.Watch(context.Background(), metav1.ListOptions{ResourceVersion: "bad"})
	testza.AssertNoError(t, err)
	events := collectEvents(t, w)
	testza.AssertEqual(t, 2, len(events))
	testza.AssertEqual(t, watch.Added, events[0].Type)
	testza.AssertEqual(t, watch.Error, events[1].Type)

	w, err = api.Watch(context.Background(), metav1.ListOptions{ResourceVersion: "cut"})
	testza.AssertNoError(t, err)
	events = collectEvents(t, w)
	testza.AssertEqual(t, 1, len(events))
	testza.AssertEqual(t, watch.Added, events[0].Type)

	w, err = api.Watch(context.Background(), metav1.ListOptions{ResourceVersion: "1"})
	testza.AssertNoError(t, err)
	w.Stop()
	testza.AssertEqual(t, 0, len(collectEvents(t, w)))
}

// BenchmarkWatchDecode streams 20,000 appendix pods (synthetic, about 7.6 KB
// each) through client-go's watch decoder and through RESTAPI's, end to end
// over HTTP, and reports events per second for one watch.
func BenchmarkWatchDecode(b *testing.B) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1, synthetic.GVRNodes: 1}, Namespaces: 1})
	podSrv := httptest.NewServer(c.Handler())
	defer podSrv.Close()
	resp, err := http.Get(podSrv.URL + "/api/v1/namespaces/ns-000/pods/pod-0000000")
	if err != nil {
		b.Fatal(err)
	}
	pod, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	const n = 20_000
	var body strings.Builder
	for range n {
		body.WriteString(`{"type":"MODIFIED","object":`)
		body.Write(pod)
		body.WriteString("}\n")
	}
	payload := body.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()
	cfg := &rest.Config{Host: srv.URL}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		b.Fatal(err)
	}
	api, err := source.NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods"}, "Pod")
	if err != nil {
		b.Fatal(err)
	}
	for _, d := range []struct {
		name  string
		watch func() (watch.Interface, error)
	}{
		{"client-go", func() (watch.Interface, error) {
			return dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Watch(context.Background(), metav1.ListOptions{})
		}},
		{"klados", func() (watch.Interface, error) { return api.Watch(context.Background(), metav1.ListOptions{}) }},
	} {
		b.Run(d.name, func(b *testing.B) {
			for b.Loop() {
				w, err := d.watch()
				if err != nil {
					b.Fatal(err)
				}
				got := 0
				for range w.ResultChan() {
					got++
				}
				if got != n {
					b.Fatalf("%d events", got)
				}
			}
			b.ReportMetric(float64(n*b.N)/b.Elapsed().Seconds(), "events/s")
		})
	}
}
