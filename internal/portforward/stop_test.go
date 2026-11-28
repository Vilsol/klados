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

// stuckTunnel ignores ctx, like a SPDY dial that never returns.
func stuckTunnel(t *testing.T) tunnelFunc {
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	return func(context.Context, *cluster.Connection, string, string, int, int, func(uint16)) error {
		<-unblock
		return nil
	}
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
			h.m.tunnel = stuckTunnel(t)
			h.m.stopTimeout = 200 * time.Millisecond
			for i := range 5 {
				h.save(config.SavedPortForward{ID: fmt.Sprintf("f%d", i), TargetKind: "pod", TargetName: "p"})
			}
			h.m.ConnectContext("ctx1")
			if !eventually(time.Second, func() bool { return h.state("f4").PodName == "p" }) {
				t.Fatal("forwards did not reach the tunnel")
			}

			start := time.Now()
			tc.stop(h.m)
			elapsed := time.Since(start)
			testza.AssertTrue(t, elapsed < 3*h.m.stopTimeout, "stopping 5 stuck forwards took %s", elapsed)
			for i := range 5 {
				testza.AssertFalse(t, h.m.running(fmt.Sprintf("f%d", i)))
			}
		})
	}
}

// acceptAndHang accepts TCP connections and never answers, so a TLS
// handshake against it blocks until the client gives up.
func acceptAndHang(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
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
	return l.Addr().String()
}

func TestTunnelDialHonoursCancel(t *testing.T) {
	cfg := &rest.Config{Host: "https://" + acceptAndHang(t), TLSClientConfig: rest.TLSClientConfig{Insecure: true}}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn := &cluster.Connection{Clientset: cs, Config: cfg}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- defaultRunTunnel(ctx, conn, "default", "p", 0, 80, func(uint16) {})
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		testza.AssertNotNil(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("tunnel dial ignored cancellation")
	}
}
