package synthetic_test

import (
	"net/http"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// fail_full=<resource>: full lists and watches of the resource fail with
// 500, metadata ones and single-object requests work, so a metadata-first
// list shows details trouble.
func TestFailFullRequests(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=20,namespaces=4,fail_full=pods")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "pods", cfg.FailFull)
	testza.AssertContains(t, cfg.String(), "fail_full=pods")
	_, err = synthetic.ParseSpec("pods=1,fail_full=widgets")
	testza.AssertNotNil(t, err)

	_, srv := secretsCluster(t, cfg)
	status := func(path, accept string) int {
		return getJSON(t, srv.URL+path, accept, &map[string]any{}).StatusCode
	}
	testza.AssertEqual(t, http.StatusInternalServerError, status("/api/v1/pods?resourceVersion=0", ""))
	testza.AssertEqual(t, http.StatusInternalServerError, status("/api/v1/namespaces/ns-000/pods?resourceVersion=0", ""))
	testza.AssertEqual(t, http.StatusInternalServerError, status("/api/v1/pods?watch=true&resourceVersion=1", ""))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/pods?resourceVersion=0", metadataListAccept))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/pods?fieldSelector=metadata.name%3Dpod-0000001", ""))
	testza.AssertEqual(t, http.StatusOK, status("/api/v1/secrets?resourceVersion=0", ""))
}
