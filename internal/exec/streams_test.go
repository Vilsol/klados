package exec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/gorilla/websocket"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
	handler := between(s.Shells.Handler(synthetic.New(synthetic.Config{Namespaces: 1, History: 64}).Handler()))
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

// A WebSocket that is certainly refused is followed by SPDY at once.
func TestStreams_SPDYWhereAWebSocketIsRefused(t *testing.T) {
	forbidden := status(403, "Forbidden", `pods "x" is forbidden: User "dev" cannot get resource "pods/exec"`)
	for name, between := range map[string]func(http.Handler) http.Handler{
		"a proxy that does not know it": without(clustertest.WebSocket),
		"an API server before 1.30":     answering(clustertest.WebSocket, says(403, "")),
		"no right to get":               answering(clustertest.WebSocket, forbidden),
		"an API server that fails":      answering(clustertest.WebSocket, status(500, "InternalError", "no")),
		"a page":                        answering(clustertest.WebSocket, says(200, "<html>")),
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, between)
			for range 2 {
				opens(t, s)
				testza.AssertEqual(t, []string{clustertest.WebSocket, clustertest.SPDY}, s.upgrades())
			}
		})
	}
	s := newSite(t, asItIs)
	opens(t, s)
	testza.AssertEqual(t, []string{clustertest.WebSocket}, s.upgrades())
}

// Where a shell may have begun, klados begins no second one. When the user asks for
// another one, it goes the other way first.
func TestStreams_NoSecondShellByItself(t *testing.T) {
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		says   string
	}{
		"a proxy that fails":        {says(502, "Bad Gateway"), "Bad Gateway"},
		"a connection that ends":    {aborts, "the cluster cannot be reached: it closed the connection without an answer"},
		"credentials that are bad":  {status(401, "Unauthorized", "Unauthorized"), "Unauthorized"},
		"a kubelet's refusal":       {says(500, `container not found ("main")`), `container not found ("main")`},
		"another WebSocket than it": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(101) }, "the cluster cannot be reached: websocket: bad handshake"},
	} {
		for name, protocol := range map[string]string{name: clustertest.WebSocket, name + ", over SPDY": clustertest.SPDY} {
			t.Run(name, func(t *testing.T) {
				if protocol == clustertest.SPDY && strings.HasPrefix(name, "another") {
					t.Skip("SPDY has no such check")
				}
				s := newSite(t, answering(protocol, c.answer))
				conn, err := s.mgr.GetConnection(s.id)
				testza.AssertNoError(t, err)
				conn.SPDYFirst.Store(protocol == clustertest.SPDY)

				_, err = s.run(hello)
				testza.AssertNotNil(t, err)
				testza.AssertEqual(t, c.says, cluster.Cause(err))
				testza.AssertEqual(t, []string{protocol}, s.upgrades())
				opens(t, s)
				opens(t, s)
				again := s.upgrades()
				testza.AssertEqual(t, 2, len(again))
				testza.AssertFalse(t, slices.Contains(again, protocol))
			})
		}
	}
}

// The user reads the refusal that helps them.
func TestStreams_WhichRefusal(t *testing.T) {
	noGet, noCreate := `User "dev" cannot get resource "pods/exec"`, `User "dev" cannot create resource "pods/exec"`
	for name, c := range map[string]struct {
		webSocket, spdy http.HandlerFunc
		says            string
	}{
		"neither right": {status(403, "Forbidden", noGet), status(403, "Forbidden", noCreate), noCreate},
		"SPDY does not pass, and the right for a WebSocket is missing": {status(403, "Forbidden", noGet), status(400, "BadRequest", "Upgrade request required"), noGet},
		"an old API server": {says(403, "Forbidden"), says(500, `container not found ("main")`), `container not found ("main")`},
		"no such pod":       {status(404, "NotFound", `pods "x" not found`), status(404, "NotFound", `pods "x" not found`), `pods "x" not found`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, func(h http.Handler) http.Handler {
				return clustertest.OnUpgrade(clustertest.WebSocket, c.webSocket, clustertest.OnUpgrade(clustertest.SPDY, c.spdy, h))
			})
			_, err := s.run(hello)
			testza.AssertNotNil(t, err)
			testza.AssertEqual(t, c.says, err.Error())
			testza.AssertEqual(t, strings.Contains(c.says, "cannot"), apierrors.IsForbidden(err))
		})
	}
}

// Read-only that is turned on while the WebSocket is refused stops the request over
// SPDY, and the shell says why.
func TestStreams_ReadOnlyBetweenTheTwo(t *testing.T) {
	var readOnly atomic.Bool
	s := newSite(t, answering(clustertest.WebSocket, func(w http.ResponseWriter, _ *http.Request) {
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
	testza.AssertEqual(t, []string{clustertest.WebSocket}, s.upgrades())

	// Nor does anything of it go out while the gate refuses writes.
	s = newSite(t, asItIs)
	s.mgr.RefuseWrites()
	testza.AssertNoError(t, s.mgr.Disconnect(s.id))
	testza.AssertNoError(t, s.mgr.Connect(t.Context(), s.id))
	for _, spdyFirst := range []bool{false, true} {
		conn, err := s.mgr.GetConnection(s.id)
		testza.AssertNoError(t, err)
		conn.SPDYFirst.Store(spdyFirst)
		_, err = s.run(hello)
		_, ok = errors.AsType[*cluster.WriteRefusedError](err)
		testza.AssertTrue(t, ok, "%v", err)
	}
	testza.AssertEqual(t, 0, len(s.upgrades()))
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

// A credential plugin runs once to get in and once more after a 401, as with SPDY alone.
func TestStreams_CredentialPluginRunsNoMoreOften(t *testing.T) {
	runs := map[bool]int{}
	for _, spdyFirst := range []bool{true, false} {
		dir := t.TempDir()
		plugin, log := filepath.Join(dir, "login"), filepath.Join(dir, "log")
		testza.AssertNoError(t, os.WriteFile(plugin, []byte("#!/bin/sh\necho x >> "+log+`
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
		conn.SPDYFirst.Store(spdyFirst)
		m := newTestManager(&fakeProvider{conn: conn})
		sh, err := m.Open(t.Context(), "ctx", "ns", "pod", "c", "sh")
		testza.AssertNoError(t, err)
		_, err = io.ReadAll(sh)
		testza.AssertEqual(t, "Unauthorized", fmt.Sprint(err))
		data, err := os.ReadFile(log)
		testza.AssertNoError(t, err)
		runs[spdyFirst] = strings.Count(string(data), "x")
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
	out, err := s.run(hello)
	testza.AssertEqual(t, "hello", out)
	testza.AssertErrorIs(t, err, ErrBroken)
	testza.AssertFalse(t, errors.Is(err, context.Canceled))
}
