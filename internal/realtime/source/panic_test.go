package source_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// A Source that panics says so, and goes on when it can.
func TestAPanicOfASourceIsItsStatus(t *testing.T) {
	caught.Expect(t)
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testOptions(), store.Config{})
		fc := e.conn.cluster("")
		fc.put(pod("a", "ns", "a"))
		fc.setListErr(func(int, metav1.ListOptions) error { panic("on purpose") })
		st := e.acquire(podKey(""))
		realtimetest.Eventually(t, "error state", func() bool {
			return st.Status().State == realtime.StateError && st.Status().Message == caught.Err.Error()
		})
		fc.setListErr(nil)
		waitState(t, st, realtime.StateLive)
		testza.AssertNotNil(t, st.Get("a"))
	})
}

// So does what takes in the objects of a list, which other goroutines do.
func TestAPanicOverAListIsItsError(t *testing.T) {
	count := caught.Expect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[{"metadata":{"name":"a"}},{"metadata":{"name":"b"}},{"metadata":{"name":"c"}}]}`))
	}))
	defer srv.Close()
	api, err := source.NewRESTAPI(&rest.Config{Host: srv.URL}, realtime.SourceKey{GVR: "core.v1.pods"}, "Pod")
	testza.AssertNoError(t, err)
	seen := 0
	_, err = api.List(context.Background(), metav1.ListOptions{}, func(*unstructured.Unstructured) {
		if seen++; seen == 2 {
			panic("on purpose")
		}
	})
	testza.AssertErrorIs(t, err, caught.Err)
	testza.AssertEqual(t, 1, count())
}
