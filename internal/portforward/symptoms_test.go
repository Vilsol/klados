package portforward

import (
	"errors"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

// TODO symptom: "Port forwards sometimes turn off on their own".
// A transient tunnel drop on a pod forward whose pod still exists must be
// retried, not make the forward disappear.
func TestSymptom_TransientDropDoesNotTurnForwardOff(t *testing.T) {
	h := newHarness(t, makePod("my-pod", "Running", true, time.Now()))
	h.script(tunnelStep{ready: true, err: errors.New("lost connection to pod")})
	h.save(config.SavedPortForward{ID: "fwd1", TargetKind: "pod", TargetName: "my-pod", LocalPort: 18080})

	h.m.ConnectContext("ctx1")

	h.waitCalls(2)
	h.waitStatus("fwd1", StatusActive)
	testza.AssertLen(t, h.m.ListForwards("ctx1"), 1)
}

// TODO symptom: "Port forwards don't always resume when switching contexts".
// Running the connect path again for a context whose forwards are live must
// not orphan the tunnel or lose track of the forward.
func TestSymptom_SecondConnectKeepsForwardManaged(t *testing.T) {
	h := newHarness(t, makePod("my-pod", "Running", true, time.Now()))
	h.save(config.SavedPortForward{ID: "fwd1", TargetKind: "pod", TargetName: "my-pod", LocalPort: 18080})

	h.m.ConnectContext("ctx1")
	h.waitStatus("fwd1", StatusActive)
	h.m.ConnectContext("ctx1")
	_, err := h.m.Enable("ctx1", "fwd1")
	testza.AssertNoError(t, err)

	testza.AssertEqual(t, 1, h.tun.callCount())
	testza.AssertLen(t, h.m.ListForwards("ctx1"), 1)
	testza.AssertNoError(t, h.m.StopForward("fwd1"))
	live, maxLive := h.tun.liveCount()
	testza.AssertEqual(t, 0, live)
	testza.AssertEqual(t, 1, maxLive)
}
