package realtimetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

// SecretValue is the value SecretAPI's Secret holds. Nothing the engine keeps
// or sends may contain it (section 5.3).
const SecretValue = "aHVudGVyMg=="

// SecretSpellings names core Secrets every way a caller could: the canonical
// GVR first, then case, the empty group, path tricks, a subresource, the
// singular and a version the API does not serve.
var SecretSpellings = []string{
	"core.v1.secrets",
	"core.v1.Secrets", "core.v1.SECRETS", "Core.v1.secrets", "core.V1.secrets",
	".v1.secrets", "v1.secrets", " core.v1.secrets", "core.v1.secrets ",
	"core.v1/.secrets", "core.v1.secrets/", "core.v1.secrets/status", "core.v1/../v1.secrets",
	"core.v1.secret", "core.v1beta1.secrets",
}

const secretObject = `{"kind":"Secret","apiVersion":"v1","metadata":{"name":"db","namespace":"prod","uid":"secret-uid","resourceVersion":"5"},"type":"Opaque","data":{"password":"` + SecretValue + `"},"stringData":{"token":"` + SecretValue + `"}}`

// SecretAPI is an API server that is more permissive than a real one: any
// request whose path mentions secrets, in any case or form, gets the same
// Secret in namespace "prod". A spelling the engine accepts therefore always
// reaches Secret data, whatever a real server would route.
type SecretAPI struct {
	srv *httptest.Server

	mu    sync.Mutex
	paths []string
}

func NewSecretAPI(t *testing.T) *SecretAPI {
	a := &SecretAPI{}
	a.srv = httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *SecretAPI) serve(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(strings.ToLower(r.URL.Path), "secret") {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	if !slices.Contains(a.paths, r.URL.Path) {
		a.paths = append(a.paths, r.URL.Path)
	}
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Query().Get("watch") != "true" {
		_, _ = w.Write([]byte(`{"kind":"SecretList","apiVersion":"v1","metadata":{"resourceVersion":"5"},"items":[` + secretObject + `]}`))
		return
	}
	_, _ = w.Write([]byte(`{"type":"ADDED","object":` + secretObject + "}\n"))
	_, _ = w.Write([]byte(`{"type":"BOOKMARK","object":{"kind":"Secret","apiVersion":"v1","metadata":{"resourceVersion":"5","annotations":{"k8s.io/initial-events-end":"true"}}}}` + "\n"))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

// Paths lists the distinct request paths served so far.
func (a *SecretAPI) Paths() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.paths)
}

// Connector is a source.Connector whose every context is this server. Kinds
// are not stamped from discovery, as for a GVR discovery does not know.
func (a *SecretAPI) Connector() source.Connector { return secretConnector{a} }

type secretConnector struct{ a *SecretAPI }

func (c secretConnector) API(key realtime.SourceKey) (source.API, error) {
	return source.NewRESTAPI(&rest.Config{Host: c.a.srv.URL}, key, "")
}

func (secretConnector) Changed(string) <-chan struct{} { return nil }
