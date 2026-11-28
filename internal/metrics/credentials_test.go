package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/metrics"
)

const proxyPath = "/api/v1/namespaces/monitoring/services/http:prometheus:9090/proxy"

type authRecorder struct {
	mu    sync.Mutex
	auths []string
}

func (a *authRecorder) handler(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.auths = append(a.auths, r.Header.Get("Authorization"))
		a.mu.Unlock()
		if next != nil {
			next(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func (a *authRecorder) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.auths
	a.auths = nil
	return out
}

func TestPrometheusProvider_ClusterCredentialsOnlyReachAPIServer(t *testing.T) {
	other := &authRecorder{}
	otherSrv := httptest.NewServer(other.handler(nil))
	defer otherSrv.Close()

	api := &authRecorder{}
	apiSrv := httptest.NewServer(api.handler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect/-/ready" {
			http.Redirect(w, r, otherSrv.URL+"/-/ready", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer apiSrv.Close()

	const bearer = "Bearer cluster-token"
	tests := []struct {
		name      string
		host      string
		baseURL   string
		wantAPI   []string
		wantOther []string
	}{
		{name: "api server service proxy", host: apiSrv.URL, baseURL: apiSrv.URL + proxyPath, wantAPI: []string{bearer}},
		{name: "api server with path prefix", host: apiSrv.URL + "/k8s/clusters/c1", baseURL: apiSrv.URL + "/k8s/clusters/c1" + proxyPath, wantAPI: []string{bearer}},
		{name: "manual url on another host", host: apiSrv.URL, baseURL: otherSrv.URL, wantOther: []string{""}},
		{name: "manual url on api host outside its path", host: apiSrv.URL + "/k8s/clusters/c1", baseURL: apiSrv.URL + "/elsewhere", wantAPI: []string{""}},
		{name: "api server redirecting to another host", host: apiSrv.URL, baseURL: apiSrv.URL + "/redirect", wantAPI: []string{bearer}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider, err := metrics.NewPrometheusProvider(tt.baseURL, &rest.Config{Host: tt.host, BearerToken: "cluster-token"})
			testza.AssertNoError(t, err)

			provider.Available()

			testza.AssertEqual(t, tt.wantAPI, api.take())
			testza.AssertEqual(t, tt.wantOther, other.take())
		})
	}
}
