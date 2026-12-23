package portforward

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// stuckTunnel reports on entered and cancelled and then ignores ctx, like a
// SPDY dial that never returns, until unblock closes.
type stuckTunnel struct {
	entered, cancelled, unblock chan struct{}
}

func newStuckTunnel(t *testing.T) *stuckTunnel {
	s := &stuckTunnel{entered: make(chan struct{}, 5), cancelled: make(chan struct{}, 5), unblock: make(chan struct{})}
	t.Cleanup(s.release)
	return s
}

func (s *stuckTunnel) run(ctx context.Context, _ *cluster.Connection, _, _ string, _ endpoint, _ int, _ func(uint16)) error {
	s.entered <- struct{}{}
	<-ctx.Done()
	s.cancelled <- struct{}{}
	<-s.unblock
	return nil
}

func (s *stuckTunnel) release() {
	select {
	case <-s.unblock:
	default:
		close(s.unblock)
	}
}

// receive waits for n values on ch and reports whether they all came.
func receive(ch <-chan struct{}, n int) bool {
	deadline := time.After(hang)
	for range n {
		select {
		case <-ch:
		case <-deadline:
			return false
		}
	}
	return true
}

func TestStuckForwardsStopInParallel(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(m *Manager)
	}{
		{"disconnect", func(m *Manager) { m.DisconnectContext("ctx1") }},
		{"shutdown", func(m *Manager) { m.StopAll() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, makePod("p", "Running", true, time.Now()))
			tun := newStuckTunnel(t)
			h.m.tunnel = tun.run
			// No forward may use up its timeout before the next one is stopped.
			h.m.stopTimeout = 10 * hang
			for i := range 5 {
				h.save(config.SavedPortForward{ID: fmt.Sprintf("f%d", i), TargetKind: "pod", TargetName: "p"})
			}
			h.m.ConnectContext("ctx1")
			testza.AssertTrue(t, receive(tun.entered, 5), "forwards did not reach the tunnel")

			stopped := make(chan struct{})
			go func() { tc.stop(h.m); close(stopped) }()
			// All five are told to stop while none of them has stopped.
			if !receive(tun.cancelled, 5) {
				tun.release()
				t.Fatal("a stuck forward held up stopping the others")
			}
			tun.release()
			testza.AssertTrue(t, receive(stopped, 1), "stopping did not return")
			for i := range 5 {
				testza.AssertFalse(t, h.m.running(fmt.Sprintf("f%d", i)))
			}
		})
	}
}

func TestStopGivesUpOnAStuckForward(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	tun := newStuckTunnel(t)
	h.m.tunnel = tun.run
	h.m.stopTimeout = 50 * time.Millisecond
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	testza.AssertTrue(t, receive(tun.entered, 1), "the forward did not reach the tunnel")

	stopped := make(chan struct{})
	go func() { h.m.DisconnectContext("ctx1"); close(stopped) }()
	testza.AssertTrue(t, receive(stopped, 1), "a stuck forward held up the disconnect")
	testza.AssertFalse(t, h.m.running("f"))
}

// acceptAndHang accepts TCP connections and never answers, so a TLS
// handshake against it blocks until the client gives up. accepted reports
// each connection.
func acceptAndHang(t *testing.T) (addr string, accepted <-chan struct{}) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	got := make(chan struct{}, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			got <- struct{}{}
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return l.Addr().String(), got
}

func TestTunnelDialHonoursCancel(t *testing.T) {
	addr, accepted := acceptAndHang(t)
	cfg := &rest.Config{Host: "https://" + addr, TLSClientConfig: rest.TLSClientConfig{Insecure: true}}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn := &cluster.Connection{Clientset: cs, Config: cfg}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- defaultRunTunnel(ctx, conn, "default", "p", endpoint{}, 80, func(uint16) {})
	}()
	testza.AssertTrue(t, receive(accepted, 1), "the tunnel did not dial")
	cancel()

	select {
	case err := <-done:
		testza.AssertNotNil(t, err)
	case <-time.After(hang):
		t.Fatal("tunnel dial ignored cancellation")
	}
}
