package portforward

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/config"
)

// A tunnel can look up while its connection is half-open; after the cluster
// recovers it must be redialed rather than trusted.
func TestRecoveryRestartsLiveTunnel(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.m.backoffMin = time.Hour
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)

	h.m.KickContext("ctx1")

	h.waitCalls(2)
	h.waitStatus("f", StatusActive)
	live, maxLive := h.tun.liveCount()
	testza.AssertEqual(t, 1, live)
	testza.AssertEqual(t, 1, maxLive)
}

// A kick that lands outside a backoff wait must not be saved up to skip the
// backoff after some later drop.
func TestKickOutsideWaitDoesNotSkipLaterBackoff(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.m.backoffMin = time.Hour
	hit, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.conn.Clientset.(interface {
		PrependReactor(verb, resource string, fn k8stesting.ReactionFunc)
	}).PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		once.Do(func() {
			close(hit)
			<-release
		})
		return false, nil, nil
	})
	drop := make(chan struct{})
	h.script(tunnelStep{ready: true, block: true, release: drop, err: errors.New("drop")})
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})

	h.m.ConnectContext("ctx1")
	<-hit
	h.m.KickContext("ctx1")
	close(release)
	h.waitStatus("f", StatusActive)
	drop <- struct{}{}

	h.waitStatus("f", StatusReconnecting)
	time.Sleep(50 * time.Millisecond)
	testza.AssertEqual(t, 1, h.tun.callCount())
	testza.AssertEqual(t, StatusReconnecting, h.state("f").Status)
}
