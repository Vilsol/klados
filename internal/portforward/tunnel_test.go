package portforward

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/podforward"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// site is a cluster whose pods listen, behind a network, with klados connected to it.
type site struct {
	net  *clustertest.Outage
	conn *cluster.Connection

	mu    sync.Mutex
	asked []string
}

func newSite(t testing.TB, serve podforward.Server, between func(http.Handler) http.Handler) *site {
	t.Helper()
	s := &site{}
	handler := between(podforward.HandlerOf(serve, synthetic.New(synthetic.Config{Namespaces: 1, History: 64}).Handler()))
	s.net = clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/portforward") {
			s.mu.Lock()
			s.asked = append(s.asked, r.Header.Get("Upgrade"))
			s.mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	}))
	ctx := slox.Into(context.Background(), slog.Default())
	mgr := cluster.NewManager(func(string, any) {}, config.DefaultConfig(), ctx)
	mgr.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: secret}", map[string]string{"prod": s.net.URL()}))
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	conn, err := mgr.GetConnection(id)
	testza.AssertNoError(t, err)
	s.conn = conn
	return s
}

func (s *site) upgrades() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	asked := s.asked
	s.asked = nil
	return asked
}

// tunnel is a running one: its local address, how to stop it, and why it ended.
func (s *site) tunnel(t testing.TB) (addr string, stop func(), ended <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(cluster.Writing(cluster.FailFast(context.Background()), nil))
	t.Cleanup(cancel)
	ready, over := make(chan uint16, 1), make(chan error, 1)
	go func() {
		over <- defaultRunTunnel(ctx, s.conn, "ns-000", "pod-0000000", endpoint{address: "127.0.0.1"}, 80, func(port uint16) { ready <- port })
	}()
	select {
	case port := <-ready:
		return fmt.Sprintf("127.0.0.1:%d", port), cancel, over
	case err := <-over:
		over <- err
		return "", cancel, over
	}
}

var bothProtocols = map[string]string{"WebSocket": clustertest.SPDY, "SPDY": clustertest.WebSocket}

func without(protocol string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return clustertest.Without(protocol, h) }
}

// echoAtTheEnd answers once nothing more comes, which only a server that hears of the
// end of what it is sent can do.
func echoAtTheEnd(conn io.ReadWriter, _, _ string) {
	all, _ := io.ReadAll(conn)
	_, _ = conn.Write(all)
}

func exchange(t *testing.T, addr string, payload []byte) []byte {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	testza.AssertNoError(t, err)
	defer conn.Close()
	_, err = conn.Write(payload)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, conn.(*net.TCPConn).CloseWrite())
	got, err := io.ReadAll(conn)
	testza.AssertNoError(t, err)
	return got
}

func TestTunnel_IsTheSameOverBoth(t *testing.T) {
	ends := map[string]string{}
	for name, other := range bothProtocols {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, echoAtTheEnd, without(other))
			addr, stop, ended := s.tunnel(t)

			// Several connections at once, each half-closed, of several megabytes.
			var wg sync.WaitGroup
			for i := range 4 {
				payload := make([]byte, 3<<20)
				random := rand.New(rand.NewPCG(1, uint64(i)))
				for j := range payload {
					payload[j] = byte(random.Uint32())
				}
				wg.Go(func() { testza.AssertTrue(t, bytes.Equal(payload, exchange(t, addr, payload)), "of connection %d", i) })
			}
			wg.Wait()
			stop()
			testza.AssertNoError(t, <-ended)
			_, err := net.Dial("tcp", addr)
			testza.AssertNotNil(t, err)

			_, _, ended = s.tunnel(t)
			s.net.Refuse()
			err = <-ended
			testza.AssertNotNil(t, err)
			ends[name] = fmt.Sprint(err)
		})
	}
	testza.AssertEqual(t, "lost connection to pod", ends["SPDY"])
	testza.AssertEqual(t, ends["SPDY"], ends["WebSocket"])
}

func TestTunnel_AWebSocketWhereSPDYIsRefused(t *testing.T) {
	answer := func(protocol string, code int, body string) func(http.Handler) http.Handler {
		return func(h http.Handler) http.Handler {
			return clustertest.OnUpgrade(protocol, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
				_, _ = io.WriteString(w, body)
			}, h)
		}
	}
	works := func(t *testing.T, s *site, asked ...string) {
		t.Helper()
		addr, _, _ := s.tunnel(t)
		testza.AssertEqual(t, "x", string(exchange(t, addr, []byte("x"))))
		testza.AssertEqual(t, asked, s.upgrades())
	}
	for name, between := range map[string]func(http.Handler) http.Handler{
		"nginx for WebSockets": func(h http.Handler) http.Handler { return clustertest.ForWebSockets(t, h) },
		"Envoy":                answer(clustertest.SPDY, 403, ""),
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, echoAtTheEnd, between)
			works(t, s, clustertest.SPDY, clustertest.WebSocket)
			works(t, s, clustertest.WebSocket)
		})
	}
	s := newSite(t, echoAtTheEnd, func(h http.Handler) http.Handler { return h })
	works(t, s, clustertest.SPDY)

	fails := func(s *site, protocol, why string) {
		t.Helper()
		_, _, ended := s.tunnel(t)
		testza.AssertEqual(t, "error upgrading connection: "+why, fmt.Sprint(<-ended))
		testza.AssertEqual(t, []string{protocol}, s.upgrades())
	}
	// A proxy that fails is asked for the other by the supervisor's next try.
	s = newSite(t, echoAtTheEnd, answer(clustertest.SPDY, 502, "Bad Gateway"))
	fails(s, clustertest.SPDY, "Bad Gateway")
	works(t, s, clustertest.WebSocket)

	// The user's rights are the API server's to judge.
	s = newSite(t, echoAtTheEnd, answer(clustertest.SPDY, 403, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"you may not"}`))
	fails(s, clustertest.SPDY, "you may not")
	fails(s, clustertest.SPDY, "you may not")

	// What a kubelet says is the same over both.
	for _, protocol := range bothProtocols {
		s := newSite(t, echoAtTheEnd, answer(protocol, 500, "no such pod"))
		s.conn.WebSocketFirst.Store(protocol == clustertest.WebSocket)
		fails(s, protocol, "no such pod")
	}
}

// Long transfers, for how much slower a WebSocket is than SPDY alone:
// go test ./internal/portforward -run - -bench Tunnel
func BenchmarkTunnel(b *testing.B) {
	const size = 256 << 20
	chunk := make([]byte, 32<<10)
	send := func(conn io.Writer) {
		for range size / len(chunk) {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
		}
	}
	download := func(conn io.ReadWriter, _, _ string) {
		_, _ = io.ReadFull(conn, make([]byte, 1))
		send(conn)
	}
	upload := func(conn io.ReadWriter, _, _ string) {
		n, _ := io.Copy(io.Discard, conn)
		_, _ = fmt.Fprint(conn, n)
	}
	for _, name := range []string{"SPDY", "WebSocket"} {
		run := func(serve podforward.Server, transfer func(b *testing.B, conn *net.TCPConn)) func(b *testing.B) {
			return func(b *testing.B) {
				addr, _, _ := newSite(b, serve, without(bothProtocols[name])).tunnel(b)
				b.SetBytes(size)
				for b.Loop() {
					conn, err := net.Dial("tcp", addr)
					testza.AssertNoError(b, err)
					transfer(b, conn.(*net.TCPConn))
					_ = conn.Close()
				}
			}
		}
		b.Run(name+"/download", run(download, func(b *testing.B, conn *net.TCPConn) {
			_, _ = conn.Write([]byte("x"))
			n, err := io.Copy(io.Discard, conn)
			testza.AssertNoError(b, err)
			testza.AssertEqual(b, int64(size), n)
		}))
		b.Run(name+"/upload", run(upload, func(b *testing.B, conn *net.TCPConn) {
			send(conn)
			_ = conn.CloseWrite()
			said, err := io.ReadAll(conn)
			testza.AssertNoError(b, err)
			testza.AssertEqual(b, fmt.Sprint(size), string(said))
		}))
	}
}
