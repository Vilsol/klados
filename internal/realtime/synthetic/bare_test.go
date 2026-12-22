package synthetic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// The kinds with a detail panel are served on request, and lists give them the
// body that a PUT brought.
func TestBareKinds(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=1,bare_kinds=2")
	testza.AssertNoError(t, err)
	srv := httptest.NewServer(synthetic.New(cfg).Handler())
	defer srv.Close()
	do := func(method, path, contentType, body string) string {
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		testza.AssertNoError(t, err)
		req.Header.Set("Content-Type", contentType)
		res, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, http.StatusOK, res.StatusCode, string(b))
		return string(b)
	}
	testza.AssertContains(t, do("GET", "/apis", "", ""), "autoscaling/v2")
	testza.AssertContains(t, do("GET", "/apis/policy/v1", "", ""), "poddisruptionbudgets")
	list := "/apis/autoscaling/v2/horizontalpodautoscalers"
	testza.AssertEqual(t, 2, strings.Count(do("GET", list, "", ""), `"kind":"HorizontalPodAutoscaler",`))
	do("PATCH", "/apis/autoscaling/v2/namespaces/ns-000/horizontalpodautoscalers/scaler-0000000", "application/merge-patch+json", `{"spec":{"maxReplicas":7}}`)
	testza.AssertContains(t, do("GET", list, "", ""), `"maxReplicas":7`)

	none, err := synthetic.ParseSpec("pods=1")
	testza.AssertNoError(t, err)
	bare := httptest.NewServer(synthetic.New(none).Handler())
	defer bare.Close()
	res, err := http.Get(bare.URL + list)
	testza.AssertNoError(t, err)
	_ = res.Body.Close()
	testza.AssertEqual(t, http.StatusNotFound, res.StatusCode)
}
