package portforward

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// A local port is that of the first forward that was started for it, until the user
// stops that one or disconnects its cluster. It never goes to another cluster by
// itself: who uses the port would not know.
func TestLocalPort_StaysThatOfTheFirst(t *testing.T) {
	h := newHarness(t, makePod("a", "Running", true, time.Now()), makePod("b", "Running", true, time.Now()))
	h.m.portGrace = time.Hour // that of a disconnected cluster, however slow the machine is
	answered, fails, broken := make(chan struct{}), atomic.Bool{}, make(chan error)
	h.m.tunnel = func(ctx context.Context, conn *cluster.Connection, namespace, pod string, local endpoint, port int, onReady func(uint16)) error {
		if pod != "a" {
			return h.tun.run(ctx, conn, namespace, pod, local, port, onReady)
		}
		if <-answered; fails.Load() {
			return errors.New("no route to host")
		}
		onReady(uint16(local.port))
		select {
		case <-ctx.Done():
			return nil
		case err := <-broken:
			return err
		}
	}
	h.save(config.SavedPortForward{ID: "first", TargetKind: "pod", TargetName: "a", LocalPort: 18080})
	h.save(config.SavedPortForward{ID: "other address", TargetKind: "pod", TargetName: "b", LocalPort: 18080, Address: "127.0.0.2"})
	testza.AssertNoError(t, h.m.cfg.Update(func(c *config.Config) {
		c.PortForwards["ctx2"] = []config.SavedPortForward{{ID: "second", Namespace: "default", TargetKind: "pod", TargetName: "b", LocalPort: 18080, RemotePort: 80, Enabled: true}}
	}))
	second := func() ForwardSpec { return h.m.get("ctx2", "second") }
	const kept = "local port 18080 is not available: it is kept for the port-forward of a on ctx1, which does not run now (stop that one to use the port here); waiting for it to be free"
	waits := func(says string) {
		t.Helper()
		testza.AssertTrue(t, eventually(hang, func() bool { return second().Error == says }), second().Error)
		for end := time.Now().Add(150 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
			testza.AssertEqual(t, StatusFailed, second().Status, "the port went to another cluster")
		}
	}
	h.m.ConnectContext("ctx1")
	h.m.ConnectContext("ctx2")
	h.waitStatus("other address", StatusActive)
	waits(kept) // however late the first one's cluster answers
	close(answered)
	h.waitStatus("first", StatusActive)
	waits("local port 18080 is not available: the port-forward of a on ctx1 has it; waiting for it to be free")

	fails.Store(true)
	broken <- errors.New("connection reset")
	h.waitStatus("first", StatusReconnecting)
	waits(kept)
	_, err := h.m.Start(ForwardSpec{ContextName: "ctx2", Namespace: "default", TargetKind: TargetKindPod, TargetName: "b", LocalPort: 18080, RemotePort: 80})
	testza.AssertNotNil(t, err)
	fails.Store(false)
	h.waitStatus("first", StatusActive)

	// A changed kubeconfig or setting connects a cluster anew.
	h.m.DisconnectContext("ctx1")
	waits(kept)
	h.m.ConnectContext("ctx1")
	h.waitStatus("first", StatusActive)

	testza.AssertNoError(t, h.m.Disable("ctx1", "first"))
	testza.AssertTrue(t, eventually(hang, func() bool { return second().Status == StatusActive }), second().Error)
	_, err = h.m.Enable("ctx1", "first")
	testza.AssertEqual(t, "local port 18080 is not available: the port-forward of b on ctx2 has it", err.Error())

	// The user disconnected the cluster.
	testza.AssertNoError(t, h.m.Disable("ctx2", "second"))
	_, err = h.m.Enable("ctx1", "first")
	testza.AssertNoError(t, err)
	h.waitStatus("first", StatusActive)
	_, err = h.m.Enable("ctx2", "second")
	testza.AssertNotNil(t, err)
	testza.AssertNoError(t, h.m.cfg.Update(func(c *config.Config) { c.PortForwards["ctx2"][0].Enabled = true }))
	h.m.ConnectContext("ctx2")
	waits("local port 18080 is not available: the port-forward of a on ctx1 has it; waiting for it to be free")
	h.m.portGrace = 300 * time.Millisecond
	h.m.DisconnectContext("ctx1")
	testza.AssertTrue(t, eventually(hang, func() bool { return second().Status == StatusActive }), second().Error)
}
