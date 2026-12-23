package portforward

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/config"
)

func busyPort(h *harness) *atomic.Bool {
	var busy atomic.Bool
	busy.Store(true)
	h.m.checkPort = func(endpoint) error {
		if busy.Load() {
			return errors.New("local port 18080 is not available: address already in use")
		}
		return nil
	}
	return &busy
}

func TestLocalPortInUseFailsWithoutDialing(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	busy := busyPort(h)
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})

	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusFailed)
	time.Sleep(5 * h.m.backoffMax)
	testza.AssertEqual(t, StatusFailed, h.state("f").Status)
	testza.AssertContains(t, h.state("f").Error, "18080")
	testza.AssertEqual(t, 0, h.tun.callCount())
	testza.AssertLen(t, h.conn.Clientset.(*fake.Clientset).Actions(), 0)

	busy.Store(false)
	h.waitStatus("f", StatusActive)
	testza.AssertEqual(t, 1, h.tun.callCount())
}

func TestLocalPortInUseRetryRechecksAtOnce(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.m.backoffMin = time.Hour
	h.m.backoffMax = time.Hour
	busy := busyPort(h)
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusFailed)

	busy.Store(false)
	_, err := h.m.Enable("ctx1", "f")
	testza.AssertNoError(t, err)
	h.waitStatus("f", StatusActive)
}
