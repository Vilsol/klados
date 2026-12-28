package exec

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/gorilla/websocket"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd/api"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

// site is a cluster behind a network, with klados connected to it.
type site struct {
	t      *testing.T
	Shells *podexec.Shells
	net    *clustertest.Outage
	mgr    *cluster.Manager
	m      *Manager
	id     string

	mu    sync.Mutex
	asked []string
}

// newSite has what between makes of the cluster's own handler between it and klados.
func newSite(t *testing.T, between func(http.Handler) http.Handler) *site {
	t.Helper()
	s := &site{t: t, Shells: podexec.New()}
	handler := between(s.Shells.Handler(synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1, History: 64}).Handler()))
	s.net = clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/exec") {
			s.mu.Lock()
			s.asked = append(s.asked, r.Header.Get("Upgrade"))
			s.mu.Unlock()
			testza.AssertEqual(t, "Bearer secret", r.Header.Get("Authorization"))
		}
		handler.ServeHTTP(w, r)
	}))
	s.connect(clustertest.Kubeconfig(t, "{token: secret}", map[string]string{"prod": s.net.URL()}))
	return s
}

func (s *site) connect(kubeconfig string) {
	s.t.Helper()
	ctx := slox.Into(s.t.Context(), slog.Default())
	s.mgr = cluster.NewManager(func(string, any) {}, config.DefaultConfig(), ctx)
	s.mgr.QuickMonitorForTest()
	s.t.Setenv("KUBECONFIG", kubeconfig)
	testza.AssertNoError(s.t, s.mgr.LoadKubeconfigs(nil))
	s.id = string(s.mgr.ListContexts()[0].ID)
	testza.AssertNoError(s.t, s.mgr.Connect(ctx, s.id))
	s.t.Cleanup(func() { _ = s.mgr.DisconnectAll() })
	s.m = NewManager(s.mgr, ctx)
	s.t.Cleanup(s.m.StopAll)
}

// upgrades are those that were asked for since the last call.
func (s *site) upgrades() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := s.asked
	s.asked = nil
	return asked
}

func (s *site) open() *Shell {
	s.t.Helper()
	sh, err := s.m.Open(s.t.Context(), s.id, "ns-000", "pod-0000000", "main", "sh")
	testza.AssertNoError(s.t, err)
	return sh
}

// run is all that a program wrote in a shell, and why it ended.
func (s *site) run(p podexec.Program) (string, error) {
	s.t.Helper()
	s.Shells.Run(p)
	out, err := io.ReadAll(s.open())
	return string(out), err
}

func hello(s *podexec.Shell) int { fmt.Fprint(s.Out, "hello"); return 0 }

// opens has the shell tell that it began.
func opens(t *testing.T, s *site) {
	t.Helper()
	out, err := s.run(hello)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "hello", out)
}

func asItIs(h http.Handler) http.Handler { return h }

func without(protocol string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return clustertest.Without(protocol, h) }
}

func answering(protocol string, answer http.HandlerFunc) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return clustertest.OnUpgrade(protocol, answer, h) }
}

func says(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func status(code int, reason, message string) http.HandlerFunc {
	return says(code, fmt.Sprintf(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d,"message":%q}`, reason, code, message))
}

func aborts(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

// bothProtocols are the ways a shell may go, with the one that does not pass there.
var bothProtocols = map[string]string{"WebSocket": clustertest.SPDY, "SPDY": clustertest.WebSocket}

func TestStreams_AShellIsTheSameOverBoth(t *testing.T) {
	for name, other := range bothProtocols {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, without(other))

			// Input, sizes, exit codes, and output that goes on after the input ended.
			s.Shells.Run(func(p *podexec.Shell) int {
				size := <-p.Sizes
				fmt.Fprintf(p.Out, "%dx%d ", size.Width, size.Height)
				line, _ := bufio.NewReader(p.In).ReadString('\n')
				_, _ = io.WriteString(p.Out, line)
				size = <-p.Sizes
				fmt.Fprintf(p.Out, "%dx%d", size.Width, size.Height)
				rest, err := io.ReadAll(p.In)
				fmt.Fprintf(p.Out, " %s, %v, %v", rest, err, p.Command)
				return 3
			})
			sh := s.open()
			sh.Resize(80, 25)
			_, err := sh.Write([]byte("ls\n"))
			testza.AssertNoError(t, err)
			got := make([]byte, len("80x25 ls\n"))
			_, err = io.ReadFull(sh, got)
			testza.AssertNoError(t, err)
			sh.Resize(120, 40)
			got = make([]byte, len("120x40"))
			_, err = io.ReadFull(sh, got)
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, "120x40", string(got))
			_, err = sh.Write([]byte("rest"))
			testza.AssertNoError(t, err)
			sh.stdin.Close()
			end, err := io.ReadAll(sh)
			testza.AssertEqual(t, " rest, <nil>, [env TERM=xterm-256color sh]", string(end))
			exit, ok := errors.AsType[utilexec.CodeExitError](err)
			testza.AssertTrue(t, ok && exit.Code == 3, "%v", err)

			opens(t, s)

			// Much of it, whole and in order.
			payload := testPayload(8 << 20)
			out, err := s.run(func(p *podexec.Shell) int { _ = writeAll(p.Out, payload, 40<<10); return 0 })
			testza.AssertNoError(t, err)
			testza.AssertTrue(t, bytes.Equal(payload, []byte(out)), "%d of %d bytes", len(out), len(payload))

			// The end of its container.
			waits := func(p *podexec.Shell) int { fmt.Fprint(p.Out, "x"); <-p.Ctx.Done(); return 0 }
			begun := func() *Shell {
				s.Shells.Run(waits)
				sh := s.open()
				_, err := io.ReadFull(sh, make([]byte, 1))
				testza.AssertNoError(t, err)
				return sh
			}
			sh = begun()
			s.Shells.Kill()
			_, err = io.ReadAll(sh)
			exit, ok = errors.AsType[utilexec.CodeExitError](err)
			testza.AssertTrue(t, ok && exit.Code == 137, "%v", err)

			// Closing it ends the program.
			sh = begun()
			sh.Close()
			testenv.Eventually(t, "the program to end", func() bool { return s.Shells.Running() == 0 })

			// The cluster goes away.
			sh = begun()
			s.net.Refuse()
			_, err = io.ReadAll(sh)
			testza.AssertErrorIs(t, err, ErrBroken)
		})
	}
}

// webSocketFirst turns round what the connection tries first.
func (s *site) webSocketFirst(first bool) *atomic.Bool {
	s.t.Helper()
	conn, err := s.mgr.GetConnection(s.id)
	testza.AssertNoError(s.t, err)
	conn.WebSocketFirst.Store(first)
	return &conn.WebSocketFirst
}

const (
	noGet     = `User "dev" cannot get resource "pods/exec"`
	noCreate  = `User "dev" cannot create resource "pods/exec"`
	noUpgrade = "Upgrade request required"
)

// A WebSocket follows a refused SPDY, and comes first from then on.
func TestStreams_AWebSocketWhereSPDYIsRefused(t *testing.T) {
	for name, between := range map[string]func(http.Handler) http.Handler{
		"nginx for WebSockets":       func(h http.Handler) http.Handler { return clustertest.ForWebSockets(t, h) },
		"Envoy":                      answering(clustertest.SPDY, says(403, "")),
		"a proxy with a page":        answering(clustertest.SPDY, says(200, "<html>")),
		"an API server without SPDY": answering(clustertest.SPDY, says(501, "")),
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, between)
			opens(t, s)
			testza.AssertEqual(t, []string{clustertest.SPDY, clustertest.WebSocket}, s.upgrades())
			opens(t, s)
			testza.AssertEqual(t, []string{clustertest.WebSocket}, s.upgrades())
		})
	}
	// And back, if it is the WebSocket that does not pass: here for its right to "get".
	s := newSite(t, answering(clustertest.WebSocket, status(403, "Forbidden", noGet)))
	s.webSocketFirst(true)
	opens(t, s)
	testza.AssertEqual(t, []string{clustertest.WebSocket, clustertest.SPDY}, s.upgrades())
	opens(t, s)
	testza.AssertEqual(t, []string{clustertest.SPDY}, s.upgrades())
}

// What is not SPDY's fault is the answer, as it was before there was a WebSocket.
func TestStreams_NoWebSocketForAnotherReason(t *testing.T) {
	for want, answer := range map[string]http.HandlerFunc{
		noCreate:                       status(403, "Forbidden", noCreate),
		"pod web has no host assigned": status(400, "BadRequest", "pod web has no host assigned"),
		`pods "web" not found`:         status(404, "NotFound", `pods "web" not found`),
		"error dialing backend: no":    status(500, "InternalError", "error dialing backend: no"),
		"try later":                    status(503, "ServiceUnavailable", "try later"),
		"Unauthorized":                 status(401, "Unauthorized", "Unauthorized"),
		`container not found ("main")`: says(500, `container not found ("main")`),
		"pod does not exist":           says(404, "pod does not exist"),
	} {
		t.Run(want, func(t *testing.T) {
			s := newSite(t, answering(clustertest.SPDY, answer))
			for range 2 {
				_, err := s.run(hello)
				testza.AssertEqual(t, want, fmt.Sprint(err))
				testza.AssertEqual(t, []string{clustertest.SPDY}, s.upgrades())
			}
		})
	}
	s := newSite(t, asItIs)
	opens(t, s)
	opens(t, s)
	testza.AssertEqual(t, []string{clustertest.SPDY, clustertest.SPDY}, s.upgrades())
}

// Where a shell may have begun, klados begins no second one. When the user asks for
// another one, it goes the other way first.
func TestStreams_NoSecondShellByItself(t *testing.T) {
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		says   string
	}{
		"a proxy that fails":     {says(502, "Bad Gateway"), "Bad Gateway"},
		"a proxy that waited":    {says(504, ""), "the server answered 504 Gateway Timeout"},
		"a connection that ends": {aborts, "the cluster cannot be reached: it closed the connection without an answer"},
	} {
		for protocol, other := range map[string]string{clustertest.SPDY: clustertest.WebSocket, clustertest.WebSocket: clustertest.SPDY} {
			t.Run(name+" over "+protocol, func(t *testing.T) {
				s := newSite(t, answering(protocol, c.answer))
				s.webSocketFirst(protocol == clustertest.WebSocket)
				_, err := s.run(hello)
				testza.AssertNotNil(t, err)
				testza.AssertEqual(t, c.says, cluster.Cause(err))
				testza.AssertEqual(t, []string{protocol}, s.upgrades())
				opens(t, s)
				opens(t, s)
				testza.AssertEqual(t, []string{other, other}, s.upgrades())
			})
		}
	}
}

// A SPDY that broke once may have been an accident: it is tried again after a while. One
// that breaks again does not cost a third shell.
func TestStreams_SPDYIsPardonedOnce(t *testing.T) {
	spdy, webSocket := clustertest.SPDY, clustertest.WebSocket
	var answer atomic.Pointer[http.HandlerFunc]
	set := func(h http.HandlerFunc) { answer.Store(&h) }
	s := newSite(t, func(through http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h := answer.Load(); h != nil && *h != nil {
				answering(spdy, *h)(through).ServeHTTP(w, r)
				return
			}
			through.ServeHTTP(w, r)
		})
	})
	conn, err := s.mgr.GetConnection(s.id)
	testza.AssertNoError(t, err)
	later := func() {
		testza.AssertTrue(t, conn.SPDYBroke.Load() > 0)
		conn.SPDYBroke.Store(time.Now().Add(-time.Hour).UnixNano())
	}
	breaks := func() {
		t.Helper()
		_, err := s.run(hello)
		testza.AssertNotNil(t, err)
		testza.AssertEqual(t, []string{spdy}, s.upgrades())
	}
	open := func(over ...string) {
		t.Helper()
		opens(t, s)
		testza.AssertEqual(t, over, s.upgrades())
	}

	// An accident: SPDY is back, and stays.
	set(aborts)
	breaks()
	set(nil)
	open(webSocket)
	later()
	open(spdy)
	open(spdy)

	// A proxy that refuses it by now: one request more, once.
	set(aborts)
	breaks()
	set(says(403, ""))
	later()
	open(spdy, webSocket)
	open(webSocket)
	testza.AssertEqual(t, int64(0), conn.SPDYBroke.Load())

	// A proxy that fails at it each time: one more error, and no third one.
	conn.WebSocketFirst.Store(false)
	set(says(502, ""))
	breaks()
	open(webSocket)
	later()
	breaks()
	open(webSocket)
	testza.AssertEqual(t, int64(-1), conn.SPDYBroke.Load())
	open(webSocket)
}

// What was not sent says nothing of a protocol: the order stays, and nothing else is tried.
func TestStreams_WhatWasNotSentChangesNothing(t *testing.T) {
	for _, first := range []bool{false, true} {
		// The gate: a cluster that is down, and one that takes no writes.
		s := newSite(t, asItIs)
		mark := s.webSocketFirst(first)
		s.net.Refuse()
		conn, err := s.mgr.GetConnection(s.id)
		testza.AssertNoError(t, err)
		testenv.Eventually(t, "the outage", func() bool { return conn.Usable() != nil })
		_, err = s.run(hello)
		_, down := cluster.Unavailable(err)
		testza.AssertTrue(t, down, "%v", err)
		testza.AssertEqual(t, first, mark.Load())

		s = newSite(t, asItIs)
		s.mgr.RefuseWrites()
		testza.AssertNoError(t, s.mgr.Disconnect(s.id))
		testza.AssertNoError(t, s.mgr.Connect(t.Context(), s.id))
		mark = s.webSocketFirst(first)
		_, err = s.run(hello)
		_, ok := errors.AsType[*cluster.WriteRefusedError](err)
		testza.AssertTrue(t, ok, "%v", err)
		testza.AssertEqual(t, first, mark.Load())
		testza.AssertEqual(t, 0, len(s.upgrades()))

		// Connections that come to nothing.
		closed := httptest.NewServer(http.NotFoundHandler())
		closed.Close()
		tls := httptest.NewUnstartedServer(http.NotFoundHandler())
		tls.Config.ErrorLog = log.New(io.Discard, "", 0)
		tls.StartTLS()
		defer tls.Close()
		noProxy := httptest.NewServer(says(502, ""))
		defer noProxy.Close()
		at, err := url.Parse(noProxy.URL)
		testza.AssertNoError(t, err)
		for want, cfg := range map[string]*rest.Config{
			"connection refused":           {Host: closed.URL},
			"certificate":                  {Host: tls.URL},
			http.StatusText(502):           {Host: tls.URL, Proxy: http.ProxyURL(at)},
			context.Canceled.Error():       {Host: "http://" + silentServer(t)},
			"context canceled, in TLS":     {Host: "https://" + silentServer(t)},
			"context canceled, in a proxy": {Host: tls.URL, Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: silentServer(t)})},
		} {
			clients, err := kubernetes.NewForConfig(cfg)
			testza.AssertNoError(t, err)
			conn := &cluster.Connection{Clientset: clients, Config: cfg}
			conn.WebSocketFirst.Store(first)
			sh, err := newTestManager(&fakeProvider{conn: conn}).Open(t.Context(), "ctx", "ns", "pod", "c", "sh")
			testza.AssertNoError(t, err)
			if want, in, _ := strings.Cut(want, ", in "); want == context.Canceled.Error() {
				if in != "TLS" && !first {
					continue // client-go's SPDY waits for the answer whatever comes
				}
				time.AfterFunc(50*time.Millisecond, sh.Close)
				_, err = io.ReadAll(sh)
				testza.AssertErrorIs(t, err, context.Canceled)
				waitClosed(t, sh.done, "the request")
			} else {
				_, err = io.ReadAll(sh)
				testza.AssertContains(t, fmt.Sprint(err), want)
			}
			testza.AssertEqual(t, first, conn.WebSocketFirst.Load(), want)
		}
	}
}

// silentServer takes connections, and says nothing on them.
func silentServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	return ln.Addr().String()
}

// The user reads the refusal that helps them, whichever came first.
func TestStreams_WhichRefusal(t *testing.T) {
	for name, c := range map[string]struct {
		spdy, webSocket http.HandlerFunc
		says            string
	}{
		"Envoy, and no right for a WebSocket": {says(403, ""), status(403, "Forbidden", noGet), noGet},
		"nginx, and no right for a WebSocket": {status(400, "BadRequest", noUpgrade), status(403, "Forbidden", noGet), noGet},
		"no right at all":                     {status(403, "Forbidden", noCreate), status(403, "Forbidden", noGet), noCreate},
		"a proxy that passes neither":         {status(400, "BadRequest", noUpgrade), status(400, "BadRequest", noUpgrade), noUpgrade},
		"an old API server behind a proxy":    {says(403, "no SPDY here"), says(403, "Forbidden"), "no SPDY here"},
	} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, %v", name, first), func(t *testing.T) {
				s := newSite(t, func(h http.Handler) http.Handler {
					return clustertest.OnUpgrade(clustertest.WebSocket, c.webSocket, clustertest.OnUpgrade(clustertest.SPDY, c.spdy, h))
				})
				mark := s.webSocketFirst(first)
				_, err := s.run(hello)
				testza.AssertEqual(t, c.says, fmt.Sprint(err))
				testza.AssertEqual(t, strings.Contains(c.says, "cannot"), apierrors.IsForbidden(err))
				testza.AssertEqual(t, first, mark.Load())
			})
		}
	}
}

// Read-only that is turned on while SPDY is refused stops the request for a
// WebSocket, and the shell says why.
func TestStreams_ReadOnlyBetweenTheTwo(t *testing.T) {
	var readOnly atomic.Bool
	s := newSite(t, answering(clustertest.SPDY, func(w http.ResponseWriter, _ *http.Request) {
		readOnly.Store(true)
		w.WriteHeader(http.StatusForbidden)
	}))
	s.m.SetGuard(func(string) string {
		if readOnly.Load() {
			return roReason
		}
		return ""
	})
	_, err := s.run(hello)
	ended, ok := errors.AsType[*EndedError](err)
	testza.AssertTrue(t, ok && ended.Reason == roReason, "%v", err)
	testza.AssertEqual(t, []string{clustertest.SPDY}, s.upgrades())
}

// The proxy of a kubeconfig has both, and a shell that is closed does not wait for a
// server that says nothing.
func TestStreams_ThroughTheProxyOfTheKubeconfig(t *testing.T) {
	var passed atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		passed.Add(1)
		connectTunnel(w, r)
	}))
	defer proxy.Close()
	silent := make(chan struct{})
	for name, other := range bothProtocols {
		s := newSite(t, without(other))
		data, err := os.ReadFile(os.Getenv("KUBECONFIG"))
		testza.AssertNoError(t, err)
		path := filepath.Join(t.TempDir(), "kubeconfig")
		testza.AssertNoError(t, os.WriteFile(path, bytes.Replace(data, []byte("cluster: {server"), []byte("cluster: {proxy-url: '"+proxy.URL+"', server"), 1), 0o600))
		s.connect(path)
		testenv.Eventually(t, "the cluster", func() bool { conn, err := s.mgr.GetConnection(s.id); return err == nil && conn.Usable() == nil })
		before := passed.Load()
		opens(t, s)
		testza.AssertTrue(t, passed.Load() > before, name)
	}

	s := newSite(t, answering(clustertest.WebSocket, func(_ http.ResponseWriter, r *http.Request) { silent <- struct{}{}; <-r.Context().Done() }))
	s.webSocketFirst(true)
	sh := s.open()
	<-silent
	sh.Close()
	waitClosed(t, sh.done, "the request")
}

// connectTunnel answers CONNECT, as an HTTP proxy does.
func connectTunnel(w http.ResponseWriter, r *http.Request) {
	server, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	client, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		_ = server.Close()
		return
	}
	_, _ = io.WriteString(client, "HTTP/1.1 200 OK\r\n\r\n")
	go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
	go func() { _, _ = io.Copy(client, server); _ = client.Close() }()
}

// What a server says at length is read to its end, or to where it is cut, and not as JSON.
func TestStreams_ALongRefusal(t *testing.T) {
	for _, message := range []string{
		strings.Repeat("the policy says no. ", 100),
		strings.Repeat("\"ž🐈<\n", 300),
		"short",
	} {
		body, err := json.Marshal(metav1.Status{
			TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: metav1.StatusFailure, Message: message,
			Reason: metav1.StatusReasonForbidden, Details: &metav1.StatusDetails{Name: strings.Repeat("x", 2000)}, Code: http.StatusForbidden,
		})
		testza.AssertNoError(t, err)
		s := newSite(t, func(h http.Handler) http.Handler {
			return clustertest.Without(clustertest.SPDY, clustertest.OnUpgrade(clustertest.WebSocket, says(403, string(body)), h))
		})
		_, err = s.run(hello)
		got, cut := strings.CutSuffix(cluster.Cause(err), "…")
		testza.AssertTrue(t, len(got) >= min(len(message), 400) && strings.HasPrefix(message, got), "%q", got)
		testza.AssertEqual(t, len(got) < len(message), cut)
	}
}

// A server that says something where it has nothing to say holds up neither the output nor the end.
func TestStreams_WhatNobodyReads(t *testing.T) {
	s := newSite(t, answering(clustertest.WebSocket, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for _, message := range []string{"", "\x04sizes", "\x02errors", "\x00input", "\xff\x01", "\x09x", "\x01hello", "\x03" + `{"status":"Success"}`} {
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte(message))
		}
	}))
	s.webSocketFirst(true)
	sh := s.open()
	time.AfterFunc(10*time.Second, sh.Close)
	out, err := io.ReadAll(sh)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "hello", string(out))
}

// A program that reads nothing for a while has not lost its shell, however much was typed.
func TestChannels_APingWaitsForRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		near, far := net.Pipe() // which has room for nothing
		go func() {
			req, err := http.ReadRequest(bufio.NewReader(far))
			if err != nil {
				return
			}
			key := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			_, _ = fmt.Fprintf(far, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
				base64.StdEncoding.EncodeToString(key[:]))
		}()
		ws, _, err := (&websocket.Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) { return near, nil }}).Dial("ws://cluster/", nil)
		testza.AssertNoError(t, err)
		c, err := newChannels(ws)
		testza.AssertNoError(t, err)
		time.Sleep(time.Minute)
		go func() { _, _ = io.Copy(io.Discard, far) }()
		testza.AssertNoError(t, c.(*channels).send([]byte{0}, []byte("ls\n")))
		testza.AssertNoError(t, c.Close())
		_ = far.Close()
	})
}

// A credential plugin runs once to get in and once more after a 401, as with SPDY alone.
func TestStreams_CredentialPluginRunsNoMoreOften(t *testing.T) {
	runs := map[bool]int{}
	for _, webSocketFirst := range []bool{true, false} {
		dir := t.TempDir()
		plugin, runLog := filepath.Join(dir, "login"), filepath.Join(dir, "log")
		testza.AssertNoError(t, os.WriteFile(plugin, []byte("#!/bin/sh\necho x >> "+runLog+`
echo '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"old"}}'
`), 0o755))
		srv := httptest.NewTLSServer(status(401, "Unauthorized", "Unauthorized"))
		defer srv.Close()
		cfg := &rest.Config{Host: srv.URL, TLSClientConfig: rest.TLSClientConfig{Insecure: true}, ExecProvider: &api.ExecConfig{
			APIVersion: "client.authentication.k8s.io/v1", Command: plugin, InteractiveMode: api.NeverExecInteractiveMode,
		}}
		clients, err := kubernetes.NewForConfig(cfg)
		testza.AssertNoError(t, err)
		conn := &cluster.Connection{Clientset: clients, Config: cfg}
		conn.WebSocketFirst.Store(webSocketFirst)
		m := newTestManager(&fakeProvider{conn: conn})
		sh, err := m.Open(t.Context(), "ctx", "ns", "pod", "c", "sh")
		testza.AssertNoError(t, err)
		_, err = io.ReadAll(sh)
		testza.AssertEqual(t, "Unauthorized", fmt.Sprint(err))
		data, err := os.ReadFile(runLog)
		testza.AssertNoError(t, err)
		runs[webSocketFirst] = strings.Count(string(data), "x")
	}
	testza.AssertEqual(t, 2, runs[true])
	testza.AssertEqual(t, runs[true], runs[false])
}

// What an API server says of a kubelet's refusal once the WebSocket is open reads as
// what comes over SPDY (realapi.TestShells has the real one).
func TestInPlainWords(t *testing.T) {
	for said, want := range map[string]string{
		`Internal error occurred: unable to upgrade connection: container not found ("main")`:                                                                       `container not found ("main")`,
		`Internal error occurred: error sending request: Post "https://10.0.0.1:10250/exec/a/b/c?command=sh": dial tcp 10.0.0.1:10250: connect: connection refused`: `error dialing backend: dial tcp 10.0.0.1:10250: connect: connection refused`,
		"Internal error occurred: error executing command in container: no":                                                                                         "Internal error occurred: error executing command in container: no",
	} {
		testza.AssertEqual(t, want, inPlainWords(errors.New(said)).Error())
	}
	exit := utilexec.CodeExitError{Err: errors.New("x"), Code: 3}
	testza.AssertEqual(t, error(exit), inPlainWords(exit))
	testza.AssertNil(t, inPlainWords(nil))
}

// A server that closes the connection in good order, and did not say how the program
// ended, did not say that it ended well.
func TestStreams_AnEndWithoutAStatusIsBroken(t *testing.T) {
	s := newSite(t, answering(clustertest.WebSocket, func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{Subprotocols: []string{"v5.channel.k8s.io"}}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = ws.WriteMessage(websocket.BinaryMessage, []byte("\x01hello"))
		_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		_, _, _ = ws.ReadMessage()
		_ = ws.Close()
	}))
	s.webSocketFirst(true)
	out, err := s.run(hello)
	testza.AssertEqual(t, "hello", out)
	testza.AssertErrorIs(t, err, ErrBroken)
}
