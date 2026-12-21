package synthetic_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// hold_full=<resource>: full lists and watches of the resource wait until
// ReleaseFull, metadata ones and single-object requests do not, and a held
// request whose client gives up ends.
func TestHoldFullRequests(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=20,namespaces=4,hold_full=pods")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "pods", cfg.HoldFull)
	testza.AssertContains(t, cfg.String(), "hold_full=pods")
	_, err = synthetic.ParseSpec("pods=1,hold_full=widgets")
	testza.AssertNotNil(t, err)

	c, srv := secretsCluster(t, cfg)
	status := func(path, accept string) int {
		return getJSON(t, srv.URL+path, accept, &map[string]any{}).StatusCode
	}
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/pods?resourceVersion=0", metadataListAccept))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/pods?fieldSelector=metadata.name%3Dpod-0000001", ""))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/namespaces/ns-001/pods/pod-0000001", ""))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/secrets?resourceVersion=0", ""))

	held := make(chan int, 2)
	for _, path := range []string{"/api/v1/pods?resourceVersion=0", "/api/v1/namespaces/ns-000/pods"} {
		go func() { held <- status(path, "") }()
	}
	select {
	case code := <-held:
		t.Fatalf("a full list was answered (%d) before the release", code)
	case <-time.After(300 * time.Millisecond):
	}
	c.ReleaseFull()
	for range 2 {
		select {
		case code := <-held:
			testza.AssertEqual(t, http.StatusOK, code)
		case <-time.After(30 * time.Second):
			t.Fatal("a held full list was not answered after the release")
		}
	}
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/pods?resourceVersion=0", ""))
}

// A held request whose client gives up ends without a release, so it cannot
// keep the server from closing.
func TestHoldFullClientGivesUp(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=20,namespaces=4,hold_full=pods")
	testza.AssertNoError(t, err)
	_, srv := secretsCluster(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/pods?watch=true&resourceVersion=1", nil)
	_, err = http.DefaultClient.Do(req)
	testza.AssertNotNil(t, err)
	closeWithin(t, srv, 30*time.Second)
}

// closeWithin fails if srv.Close, which waits for every request in flight,
// takes longer than d.
func closeWithin(t *testing.T, srv *httptest.Server, d time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		srv.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatal("the server did not close: a request is still held")
	}
}
