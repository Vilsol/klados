package core

import (
	"net/http"
	"strings"
	"sync"

	"k8s.io/client-go/openapi"
	"k8s.io/client-go/openapi/openapitest"
)

// withOpenAPI adds the OpenAPI v3 documents a real API server publishes
// (/openapi/v3 and /openapi/v3/<group-version>) to the synthetic cluster,
// which has none. They come from client-go's test data (a real Kubernetes
// release's core/v1, apps/v1, batch/v1 ... specs, embedded in
// k8s.io/client-go/openapi/openapitest), so klados' schema service
// (services.SchemaService.GetSchema) builds the editor's completion schema
// exactly as it does against a real cluster.
func withOpenAPI(next http.Handler) http.Handler {
	var once sync.Once
	var paths map[string]openapi.GroupVersion
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/openapi/v3")
		if !ok || r.Method != http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		once.Do(func() { paths, _ = openapitest.NewEmbeddedFileClient().Paths() })
		gv, found := paths[strings.Trim(rest, "/")]
		if !found {
			http.NotFound(w, r)
			return
		}
		body, err := gv.Schema("application/json")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
}
