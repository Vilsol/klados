package source_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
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
	// Items are decoded in parallel and arrive in completion order.
	if items[0].GetName() != "a" {
		items[0], items[1] = items[1], items[0]
	}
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
	dyn, err := dynamic.NewForConfig(cfg)
	testza.AssertNoError(t, err)

	api, err := source.NewRESTAPI(cfg, dyn, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "ns", FieldSelector: "spec.nodeName=n1"}, "Pod")
	testza.AssertNoError(t, err)
	var names []string
	meta, err := api.List(context.Background(), metav1.ListOptions{Limit: 500, ResourceVersion: "0"}, func(u *unstructured.Unstructured) { names = append(names, u.GetName()) })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "9", meta.ResourceVersion)
	testza.AssertEqual(t, []string{"a"}, names)
	testza.AssertContains(t, gotQuery, "fieldSelector=spec.nodeName%3Dn1")
	testza.AssertContains(t, gotQuery, "limit=500")

	denied, err := source.NewRESTAPI(cfg, dyn, realtime.SourceKey{GVR: "core.v1.pods", Namespace: "denied"}, "Pod")
	testza.AssertNoError(t, err)
	_, err = denied.List(context.Background(), metav1.ListOptions{}, func(*unstructured.Unstructured) {})
	testza.AssertTrue(t, apierrors.IsForbidden(err), "error %v", err)
}

func TestParseGVR(t *testing.T) {
	gvr, err := source.ParseGVR("networking.k8s.io.v1.ingresses")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "networking.k8s.io", gvr.Group)
	testza.AssertEqual(t, "v1", gvr.Version)
	testza.AssertEqual(t, "ingresses", gvr.Resource)
	gvr, err = source.ParseGVR("core.v1.pods")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", gvr.Group)
	for _, bad := range []string{"pods", "v1.pods", ".v1.pods", "core..pods", "core.v1."} {
		_, err := source.ParseGVR(bad)
		testza.AssertNotNil(t, err, bad)
	}
}
