package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/services"
)

var testAssets = fstest.MapFS{
	"index.html": {Data: []byte("<html>klados</html>")},
}

func startTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	opts.Addr = "127.0.0.1:0"
	srv := New(ctx, NewHub(ctx), Deps{App: &services.AppService{}}, opts)
	testza.AssertNoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		cancel()
		_ = srv.Stop()
	})
	return srv
}

func desktopOptions() Options {
	return Options{Assets: testAssets, LoopbackOnly: true}
}

func serveOptions() Options {
	return Options{Assets: testAssets}
}

type probe struct {
	method string
	path   string
	body   string
}

var httpProbes = []probe{
	{http.MethodGet, "/healthz", ""},
	{http.MethodPost, "/klados.v1.AppService/GetCapabilities", "{}"},
	{http.MethodPost, "/klados.v1.EventService/Publish", `{"topic":"x"}`},
	{http.MethodPost, "/log", "hello"},
	{http.MethodGet, "/plugins/p/index.js", ""},
	{http.MethodGet, "/", ""},
	{http.MethodGet, "/c/ctx", ""},
}

var wsPaths = []string{"/ws/logs/stream-1", "/ws/exec/session-1"}

func doRequest(t *testing.T, srv *Server, p probe, header http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequest(p.method, fmt.Sprintf("http://127.0.0.1:%d%s", srv.Port(), p.path), strings.NewReader(p.body))
	testza.AssertNoError(t, err)
	if p.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if h := header.Get("Host"); h != "" {
		req.Host = h
	}
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	_ = resp.Body.Close()
	return resp
}

func dialWS(srv *Server, path string, header http.Header) (*http.Response, error) {
	conn, resp, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d%s", srv.Port(), path), header)
	if conn != nil {
		_ = conn.Close()
	}
	return resp, err
}

func foreignHost(srv *Server) string {
	return fmt.Sprintf("evil.example:%d", srv.Port())
}

func TestDesktop_RejectsForeignHost(t *testing.T) {
	srv := startTestServer(t, desktopOptions())
	header := http.Header{"Host": {foreignHost(srv)}}

	for _, p := range httpProbes {
		resp := doRequest(t, srv, p, header)
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, p.method+" "+p.path)
	}
	for _, path := range wsPaths {
		resp, err := dialWS(srv, path, header)
		testza.AssertNotNil(t, err, path)
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, path)
	}
}

func TestDesktop_RejectsDNSRebinding(t *testing.T) {
	srv := startTestServer(t, desktopOptions())
	header := http.Header{
		"Host":   {foreignHost(srv)},
		"Origin": {"http://" + foreignHost(srv)},
	}

	for _, p := range httpProbes {
		resp := doRequest(t, srv, p, header)
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, p.method+" "+p.path)
	}
	for _, path := range wsPaths {
		resp, err := dialWS(srv, path, header)
		testza.AssertNotNil(t, err, path)
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, path)
	}
}

func TestDesktop_RejectsLoopbackOnOtherPort(t *testing.T) {
	srv := startTestServer(t, desktopOptions())
	resp := doRequest(t, srv, httpProbes[0], http.Header{"Host": {"127.0.0.1:1"}})
	testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode)
}

func TestDesktop_AllowsOwnHost(t *testing.T) {
	srv := startTestServer(t, desktopOptions())

	for _, host := range []string{fmt.Sprintf("127.0.0.1:%d", srv.Port()), fmt.Sprintf("LocalHost:%d", srv.Port())} {
		header := http.Header{"Host": {host}, "Origin": {"http://" + host}}
		for _, p := range []probe{httpProbes[0], httpProbes[1], httpProbes[5]} {
			resp := doRequest(t, srv, p, header)
			testza.AssertEqual(t, http.StatusOK, resp.StatusCode, host+" "+p.path)
		}
		for _, path := range wsPaths {
			resp, err := dialWS(srv, path, header)
			testza.AssertNoError(t, err, host+" "+path)
			testza.AssertEqual(t, http.StatusSwitchingProtocols, resp.StatusCode, host+" "+path)
		}
	}
}

func TestDesktop_DevProxyRejectsForeignHost(t *testing.T) {
	var proxied atomic.Int32
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		_, _ = w.Write([]byte("vite"))
	}))
	t.Cleanup(vite.Close)

	opts := desktopOptions()
	opts.Assets = nil
	opts.DevServerURL = vite.URL
	srv := startTestServer(t, opts)

	resp := doRequest(t, srv, probe{http.MethodGet, "/src/main.ts", ""}, http.Header{"Host": {foreignHost(srv)}})
	testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode)
	testza.AssertEqual(t, int32(0), proxied.Load())

	resp = doRequest(t, srv, probe{http.MethodGet, "/src/main.ts", ""}, nil)
	testza.AssertEqual(t, http.StatusOK, resp.StatusCode)
	testza.AssertEqual(t, int32(1), proxied.Load())
}

// klados serve is reached through arbitrary public hostnames; its Host and
// Origin handling must stay exactly as before.
func TestServe_HostUnrestricted(t *testing.T) {
	srv := startTestServer(t, serveOptions())
	header := http.Header{
		"Host":   {foreignHost(srv)},
		"Origin": {"http://" + foreignHost(srv)},
	}

	for _, p := range []probe{httpProbes[0], httpProbes[1], httpProbes[5]} {
		resp := doRequest(t, srv, p, header)
		testza.AssertEqual(t, http.StatusOK, resp.StatusCode, p.path)
	}
	for _, path := range wsPaths {
		resp, err := dialWS(srv, path, header)
		testza.AssertNoError(t, err, path)
		testza.AssertEqual(t, http.StatusSwitchingProtocols, resp.StatusCode, path)
	}

	resp := doRequest(t, srv, httpProbes[1], http.Header{"Origin": {"http://other.example"}})
	testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode)
}
