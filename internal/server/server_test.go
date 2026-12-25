package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/gorilla/websocket"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

var testAssets = fstest.MapFS{
	"index.html": {Data: []byte("<html>klados</html>")},
}

func startTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	opts.Addr = "127.0.0.1:0"
	srv := New(ctx, NewHub(ctx), Deps{App: services.NewAppService(config.DefaultConfig(), nil, ctx, nil, nil)}, opts)
	testza.AssertNoError(t, srv.Start(ctx))
	t.Cleanup(func() {
		cancel()
		_ = srv.Stop()
	})
	return srv
}

const testToken = "test-token"

func desktopOptions() Options {
	return Options{Assets: testAssets, LoopbackOnly: true, AuthToken: testToken}
}

func tokenCookie(srv *Server) string {
	return fmt.Sprintf("klados_token_%d=%s", srv.Port(), testToken)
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
	{http.MethodPost, "/klados.v1.EventService/Publish", `{"event":{"name":"panel:x"}}`},
	{http.MethodPost, "/log", "hello"},
	{http.MethodGet, "/plugins/p/index.js", ""},
	{http.MethodGet, "/", ""},
	{http.MethodGet, "/c/ctx", ""},
	{http.MethodGet, "/download/logs?context=c&namespace=n&pod=p", ""},
	{http.MethodPost, "/save/logs?context=c&namespace=n&pod=p", ""},
	{http.MethodPost, "/save/text?filename=x.log", "x"},
	{http.MethodGet, "/download/view?format=json&query=%7B%7D", ""},
	{http.MethodPost, "/save/view?format=json&query=%7B%7D", ""},
	{http.MethodPost, "/bulk/delete", "{}"},
}

var wsPaths = []string{"/ws/podlogs", "/ws/manifest", "/ws/events", "/ws/logs/stream-1", "/ws/exec/session-1", "/websocket"}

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
	resp, err := http.DefaultTransport.RoundTrip(req) // follows no redirect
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
	header := http.Header{"Host": {foreignHost(srv)}, "Cookie": {tokenCookie(srv)}}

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
		"Cookie": {tokenCookie(srv)},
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
	resp := doRequest(t, srv, httpProbes[0], http.Header{"Host": {"127.0.0.1:1"}, "Cookie": {tokenCookie(srv)}})
	testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode)
}

func TestDesktop_AllowsOwnHost(t *testing.T) {
	srv := startTestServer(t, desktopOptions())

	for _, host := range []string{fmt.Sprintf("127.0.0.1:%d", srv.Port()), fmt.Sprintf("LocalHost:%d", srv.Port())} {
		header := http.Header{"Host": {host}, "Origin": {"http://" + host}, "Cookie": {tokenCookie(srv)}}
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

	resp := doRequest(t, srv, probe{http.MethodGet, "/src/main.ts", ""}, http.Header{"Host": {foreignHost(srv)}, "Cookie": {tokenCookie(srv)}})
	testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode)
	testza.AssertEqual(t, int32(0), proxied.Load())

	resp = doRequest(t, srv, probe{http.MethodGet, "/src/main.ts", ""}, nil)
	testza.AssertEqual(t, http.StatusUnauthorized, resp.StatusCode)
	testza.AssertEqual(t, int32(0), proxied.Load())

	resp = doRequest(t, srv, probe{http.MethodGet, "/?" + TokenParam + "=" + testToken, ""}, nil)
	testza.AssertEqual(t, http.StatusSeeOther, resp.StatusCode)
	testza.AssertEqual(t, int32(0), proxied.Load())
	testza.AssertEqual(t, 1, len(resp.Cookies()))

	resp = doRequest(t, srv, probe{http.MethodGet, "/src/main.ts", ""}, http.Header{"Cookie": {tokenCookie(srv)}})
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

// klados serve on loopback: a page of evil.example that points its name at
// 127.0.0.1 could import a kubeconfig whose credential plugin is any command.
func TestServe_OnLoopbackRejectsDNSRebinding(t *testing.T) {
	opts := serveOptions()
	opts.KnownHostsOnly = true
	opts.AllowedOrigins = []string{"https://klados.example"}
	srv := startTestServer(t, opts)
	status := func(host, origin string) int {
		return doRequest(t, srv, httpProbes[1], http.Header{"Host": {host}, "Origin": {origin}}).StatusCode
	}

	for _, p := range httpProbes {
		resp := doRequest(t, srv, p, http.Header{"Host": {foreignHost(srv)}, "Origin": {"http://" + foreignHost(srv)}})
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, p.path)
	}
	for _, path := range wsPaths {
		resp, err := dialWS(srv, path, http.Header{"Host": {foreignHost(srv)}, "Origin": {"http://" + foreignHost(srv)}})
		testza.AssertNotNil(t, err, path)
		testza.AssertEqual(t, http.StatusForbidden, resp.StatusCode, path)
	}
	for _, host := range []string{"localhost:9000", "127.0.0.1:9000", "[::1]:9000", "klados.example"} {
		testza.AssertEqual(t, http.StatusOK, status(host, "http://"+host), host)
	}
	testza.AssertEqual(t, http.StatusForbidden, status("localhost.evil.example", "http://localhost.evil.example"))
	testza.AssertEqual(t, http.StatusForbidden, status("", "http://evil.example"))
}

// Behind Docker's -p 127.0.0.1:8080:8080 or kubectl port-forward klados listens on every
// address, and cannot tell that only this computer reaches it. AllowedHosts says so.
func TestServe_AllowedHostsRejectDNSRebinding(t *testing.T) {
	opts := serveOptions()
	opts.AllowedHosts = []string{"klados.internal"}
	opts.AllowedOrigins = []string{"https://klados.example"}
	srv := startTestServer(t, opts)
	from := func(host string) http.Header {
		return http.Header{"Host": {host}, "Origin": {"http://" + host}}
	}
	for host, want := range map[string]int{
		"evil.example": http.StatusForbidden, "evil.example:8080": http.StatusForbidden,
		"klados.internal.evil.example": http.StatusForbidden, "evil.klados.internal:8080": http.StatusForbidden,
		"klados.internal": http.StatusOK, "Klados.Internal:8080": http.StatusOK, "klados.example": http.StatusOK,
		"localhost": http.StatusOK, "localhost:8080": http.StatusOK, "127.0.0.1": http.StatusOK, "127.0.0.1:8080": http.StatusOK,
		"[::1]": http.StatusOK, "[::1]:8080": http.StatusOK, "10.0.0.7:8080": http.StatusOK, // of a pod, for its probe
	} {
		for _, p := range []probe{httpProbes[0], httpProbes[1], httpProbes[5]} {
			testza.AssertEqual(t, want, doRequest(t, srv, p, from(host)).StatusCode, host+p.path)
		}
		for _, path := range wsPaths {
			resp, err := dialWS(srv, path, from(host))
			testza.AssertEqual(t, want == http.StatusOK, err == nil, host+path)
			testza.AssertEqual(t, map[int]int{http.StatusOK: http.StatusSwitchingProtocols, http.StatusForbidden: http.StatusForbidden}[want], resp.StatusCode, host+path)
		}
	}
	for _, p := range httpProbes {
		testza.AssertEqual(t, http.StatusForbidden, doRequest(t, srv, p, from("evil.example:8080")).StatusCode, p.path)
	}
}

func TestServe_IsNotFramedByOtherSites(t *testing.T) {
	srv := startTestServer(t, serveOptions())
	for _, path := range []string{"/", "/c/ctx"} {
		resp := doRequest(t, srv, probe{method: http.MethodGet, path: path}, nil)
		testza.AssertEqual(t, "SAMEORIGIN", resp.Header.Get("X-Frame-Options"), path)
	}
}

func TestDesktop_RequiresToken(t *testing.T) {
	srv := startTestServer(t, desktopOptions())

	for _, header := range []http.Header{
		nil,
		{"Cookie": {fmt.Sprintf("klados_token_%d=wrong", srv.Port())}},
		{"Cookie": {"klados_token_1=" + testToken}},
	} {
		for _, p := range httpProbes {
			resp := doRequest(t, srv, p, header)
			testza.AssertEqual(t, http.StatusUnauthorized, resp.StatusCode, p.method+" "+p.path)
		}
		for _, path := range wsPaths {
			resp, err := dialWS(srv, path, header)
			testza.AssertNotNil(t, err, path)
			testza.AssertEqual(t, http.StatusUnauthorized, resp.StatusCode, path)
		}
	}

	resp := doRequest(t, srv, probe{http.MethodGet, "/?" + TokenParam + "=wrong", ""}, nil)
	testza.AssertEqual(t, http.StatusUnauthorized, resp.StatusCode)
	testza.AssertEqual(t, 0, len(resp.Cookies()))
}

func TestDesktop_TokenQuerySetsCookie(t *testing.T) {
	srv := startTestServer(t, desktopOptions())

	resp := doRequest(t, srv, probe{http.MethodGet, "/?panel=p1&" + TokenParam + "=" + testToken, ""}, nil)
	testza.AssertEqual(t, http.StatusSeeOther, resp.StatusCode)
	testza.AssertEqual(t, "/?panel=p1", resp.Header.Get("Location"))
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want one cookie, got %d", len(cookies))
	}
	testza.AssertEqual(t, fmt.Sprintf("klados_token_%d", srv.Port()), cookies[0].Name)
	testza.AssertEqual(t, testToken, cookies[0].Value)
	testza.AssertEqual(t, "/", cookies[0].Path)
	testza.AssertTrue(t, cookies[0].HttpOnly)
	testza.AssertEqual(t, http.SameSiteLaxMode, cookies[0].SameSite)

	header := http.Header{"Cookie": {tokenCookie(srv)}}
	want := map[string]int{
		"/healthz":                              http.StatusOK,
		"/klados.v1.AppService/GetCapabilities": http.StatusOK,
		"/klados.v1.EventService/Publish":       http.StatusOK,
		"/log":                                  http.StatusNoContent,
		"/plugins/p/index.js":                   http.StatusNotFound,
		"/":                                     http.StatusOK,
		"/c/ctx":                                http.StatusOK,
		"/download/logs?context=c&namespace=n&pod=p": http.StatusServiceUnavailable,
		"/save/logs?context=c&namespace=n&pod=p":     http.StatusServiceUnavailable,
		"/save/text?filename=x.log":                  http.StatusNotImplemented,
		"/download/view?format=json&query=%7B%7D":    http.StatusBadRequest,
		"/save/view?format=json&query=%7B%7D":        http.StatusNotImplemented,
		"/bulk/delete":                               http.StatusBadRequest,
	}
	for _, p := range httpProbes {
		resp := doRequest(t, srv, p, header)
		testza.AssertEqual(t, want[p.path], resp.StatusCode, p.method+" "+p.path)
	}
	for _, path := range wsPaths {
		resp, err := dialWS(srv, path, header)
		testza.AssertNoError(t, err, path)
		testza.AssertEqual(t, http.StatusSwitchingProtocols, resp.StatusCode, path)
	}
}

// Quitting the app closes the server: a page's event stream, which never ends
// by itself, does not hold that up.
func TestStop_EndsEventStreams(t *testing.T) {
	srv := startTestServer(t, Options{})
	events := kladosv1connect.NewEventServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: &http.Transport{}}, fmt.Sprintf("http://127.0.0.1:%d", srv.Port()))))
	stream, err := events.Subscribe(t.Context(), &kladosv1.SubscribeRequest{Topics: []string{AllTopics}})
	testza.AssertNoError(t, err)
	_, err = stream.Receive()
	testza.AssertNoError(t, err)

	testza.AssertNoError(t, srv.Stop())
	_, err = stream.Receive()
	testza.AssertErrorIs(t, err, io.EOF) // not cut off when Shutdown gave up
}

func TestStart_RefusesHalfATLSPair(t *testing.T) {
	for _, opts := range []Options{{TLSCertFile: "cert.pem"}, {TLSKeyFile: "key.pem"}, {TLSCertFile: "missing.pem", TLSKeyFile: "missing.pem"}} {
		opts.Addr = "127.0.0.1:0"
		srv := New(t.Context(), NewHub(t.Context()), Deps{App: &services.AppService{}}, opts)
		testza.AssertNotNil(t, srv.Start(t.Context()))
	}
}

// The page's console keeps its levels, and a message without an end ends the
// connection of a shell or a log.
func TestLog_HasTheLevelOfTheConsole(t *testing.T) {
	var said bytes.Buffer
	srv := startTestServer(t, serveOptions())
	srv.ctx = slox.Into(srv.ctx, slog.New(slog.NewTextHandler(&said, nil)))
	for _, query := range []string{"", "?level=warn", "?level=error", "?level=none"} {
		testza.AssertEqual(t, http.StatusNoContent, doRequest(t, srv, probe{http.MethodPost, "/log" + query, "hello"}, nil).StatusCode)
	}
	levels := regexp.MustCompile(`level=\w+ msg=frontend msg=hello`).FindAllString(said.String(), -1)
	testza.AssertEqual(t, []string{"level=INFO msg=frontend msg=hello", "level=WARN msg=frontend msg=hello", "level=ERROR msg=frontend msg=hello", "level=INFO msg=frontend msg=hello"}, levels)
}

// A name with a hash never has other content. index.html, which names them, is
// asked for each time.
func TestStatic_OnlyHashedFilesAreKept(t *testing.T) {
	srv := startTestServer(t, Options{Assets: fstest.MapFS{"index.html": {Data: []byte("page")}, "assets/app-BcN17HiY.js": {Data: []byte("app")}}})
	for path, kept := range map[string]bool{"/assets/app-BcN17HiY.js": true, "/assets/gone-BcN17HiY.js": false, "/": false, "/c/id": false} {
		cache := doRequest(t, srv, probe{http.MethodGet, path, ""}, nil).Header.Get("Cache-Control")
		testza.AssertEqual(t, kept, strings.Contains(cache, "immutable"), path)
	}
}
