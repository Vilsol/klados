package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

func routeRequest(t *testing.T, srv *Server, method, path, body string, header http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", srv.Port(), path), strings.NewReader(body))
	testza.AssertNoError(t, err)
	req.Header = header.Clone()
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// The export and bulk routes are registered on the real server, behind its
// middleware, with the save route desktop-only and bulk refused read-only.
func TestViewExportAndBulkRoutes(t *testing.T) {
	// It turns read-only on: in a config of its own.
	freshState(t)
	writeKubeconfigs(t, []string{"c1"}, "https://c1.invalid:6443")
	srv := bootstrapServer(t)
	testza.AssertNoError(t, srv.Start(srv.ctx))
	t.Cleanup(func() { _ = srv.Stop() })
	ok := http.Header{"Cookie": {tokenCookie(srv)}}
	query := url.QueryEscape(`{"context":"nowhere","gvr":"core.v1.pods"}`)

	code, _ := routeRequest(t, srv, http.MethodGet, "/download/view?format=json&query="+query, "", http.Header{})
	testza.AssertEqual(t, http.StatusUnauthorized, code, "export without the token")
	code, body := routeRequest(t, srv, http.MethodGet, "/download/view?format=json&query="+query, "", ok)
	testza.AssertEqual(t, http.StatusNotFound, code, "an unknown kind is a 404 from the export, not the mux: %s", body)
	code, _ = routeRequest(t, srv, http.MethodGet, "/download/view?format=xml&query="+query, "", ok)
	testza.AssertEqual(t, http.StatusBadRequest, code)
	code, _ = routeRequest(t, srv, http.MethodPost, "/save/view?format=json&query="+query, "", ok)
	testza.AssertEqual(t, http.StatusNotImplemented, code, "saving is desktop-only")

	c1 := firstID(t, srv.deps.App.ClusterManager(), "c1")
	bulk := `{"context":"` + c1 + `","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns","name":"p"}]}`
	code, _ = routeRequest(t, srv, http.MethodPost, "/bulk/delete", bulk, http.Header{})
	testza.AssertEqual(t, http.StatusUnauthorized, code, "bulk without the token")
	foreign := ok.Clone()
	foreign.Set("Origin", "http://evil.example")
	code, _ = routeRequest(t, srv, http.MethodPost, "/bulk/delete", bulk, foreign)
	testza.AssertEqual(t, http.StatusForbidden, code, "bulk from a foreign origin")
	code, _ = routeRequest(t, srv, http.MethodPost, "/bulk/delete", `{"context":"`+c1+`","gvr":"core.v1.pods","targets":[{"namespace":"ns","name":"p"}]}`, ok)
	testza.AssertEqual(t, http.StatusBadRequest, code, "a target without a UID")
	code, body = routeRequest(t, srv, http.MethodPost, "/bulk/delete", strings.Replace(bulk, `"`+c1+`"`, `"nowhere"`, 1), ok)
	testza.AssertEqual(t, http.StatusNotFound, code, "a context that is not loaded")
	testza.AssertContains(t, body, `context "nowhere" is not loaded`)
	code, _ = routeRequest(t, srv, http.MethodPost, "/bulk/delete", bulk, ok)
	testza.AssertEqual(t, http.StatusBadGateway, code, "reaches the service; not connected")

	testza.AssertNoError(t, srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	code, body = routeRequest(t, srv, http.MethodPost, "/bulk/delete", bulk, ok)
	testza.AssertEqual(t, http.StatusForbidden, code, "read-only refuses bulk mutations: %s", body)
	testza.AssertContains(t, body, "read-only")
}
