package portforward

import (
	"sync"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// slowProvider delays GetConnection once armed, widening the window between
// ensure() reading the saved entry and inserting its supervisor.
type slowProvider struct {
	inner *fakeProvider
	mu    sync.Mutex
	armed bool
	hit   chan struct{}
	delay time.Duration
}

func (s *slowProvider) GetConnection(name string) (*cluster.Connection, error) {
	s.mu.Lock()
	armed := s.armed
	s.armed = false
	s.mu.Unlock()
	conn, err := s.inner.GetConnection(name)
	if armed {
		close(s.hit)
		time.Sleep(s.delay)
	}
	return conn, err
}

func (s *slowProvider) DisplayName(id string) string { return s.inner.DisplayName(id) }

func (s *slowProvider) arm() {
	s.mu.Lock()
	s.armed = true
	s.hit = make(chan struct{})
	s.mu.Unlock()
}

func setupSlow(t *testing.T) (*harness, *slowProvider) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	sp := &slowProvider{inner: h.prov, delay: 100 * time.Millisecond}
	h.m.connMgr = sp
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})
	return h, sp
}

func TestRemoveDuringConnectLeavesNoTunnel(t *testing.T) {
	h, sp := setupSlow(t)
	sp.arm()
	done := make(chan struct{})
	go func() { h.m.ConnectContext("ctx1"); close(done) }()
	<-sp.hit
	if err := h.m.RemoveSavedForward("ctx1", "f"); err != nil {
		t.Fatal(err)
	}
	<-done
	time.Sleep(50 * time.Millisecond)
	live, _ := h.tun.liveCount()
	t.Logf("saved=%d listed=%d liveTunnels=%d", len(h.m.ListSavedForwards("ctx1")), len(h.m.ListForwards("ctx1")), live)
	if live != 0 {
		err := h.m.StopForward("f")
		t.Errorf("orphan: removed forward still has %d live tunnel(s); StopForward(id) => %v", live, err)
	}
}

func TestDisableDuringConnectLeavesNoTunnel(t *testing.T) {
	h, sp := setupSlow(t)
	sp.arm()
	done := make(chan struct{})
	go func() { h.m.ConnectContext("ctx1"); close(done) }()
	<-sp.hit
	if err := h.m.Disable("ctx1", "f"); err != nil {
		t.Fatal(err)
	}
	<-done
	time.Sleep(50 * time.Millisecond)
	live, _ := h.tun.liveCount()
	t.Logf("enabled=%v listed=%d liveTunnels=%d", h.m.ListSavedForwards("ctx1")[0].Enabled, len(h.m.ListForwards("ctx1")), live)
	if live != 0 {
		t.Errorf("disabled forward still has %d live tunnel(s), not listed in ListForwards", live)
	}
}

func TestEditDuringConnectRunsNewSpec(t *testing.T) {
	h, sp := setupSlow(t)
	sp.arm()
	done := make(chan struct{})
	go func() { h.m.ConnectContext("ctx1"); close(done) }()
	<-sp.hit
	edited := config.SavedPortForward{ID: "f", Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 19999, RemotePort: 80, Enabled: true}
	if err := h.m.SaveForward("ctx1", edited); err != nil {
		t.Fatal(err)
	}
	<-done
	// The connect may have dialed the old spec before the edit replaced it.
	eventually(hang, func() bool { n := h.tun.callCount(); return n > 0 && h.tun.call(n-1).localPort == 19999 })
	time.Sleep(50 * time.Millisecond)
	c := h.tun.call(h.tun.callCount() - 1)
	t.Logf("tunnel localPort=%d saved localPort=%d", c.localPort, h.m.ListSavedForwards("ctx1")[0].LocalPort)
	if c.localPort != 19999 {
		t.Errorf("edited forward runs stale spec: localPort %d", c.localPort)
	}
}

func TestDisconnectDuringConnectLeavesNoSupervisor(t *testing.T) {
	h, sp := setupSlow(t)
	sp.arm()
	done := make(chan struct{})
	go func() { h.m.ConnectContext("ctx1"); close(done) }()
	<-sp.hit
	// cluster.Disconnect: connection removed, then hook runs.
	h.prov.setConnected(false)
	h.m.DisconnectContext("ctx1")
	<-done
	time.Sleep(50 * time.Millisecond)
	t.Logf("running=%v state=%+v", h.m.running("f"), h.state("f"))
	if h.m.running("f") {
		t.Errorf("supervisor running after disconnect; status %s", h.state("f").Status)
	}
}

// Concurrent operations on one ID must leave its supervisor matching the
// saved enabled flag: never enabled-but-not-running, never a hidden tunnel.
func TestConcurrentOpsKeepRunningMatchingEnabled(t *testing.T) {
	for range 20 {
		h := newHarness(t, makePod("p", "Running", true, time.Now()))
		h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})
		h.m.ConnectContext("ctx1")
		fwd := config.SavedPortForward{ID: "f", Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 18080, RemotePort: 80, Enabled: true}

		var wg sync.WaitGroup
		wg.Go(func() { _ = h.m.Disable("ctx1", "f") })
		wg.Go(func() { _ = h.m.SaveForward("ctx1", fwd) })
		wg.Go(func() { _, _ = h.m.Enable("ctx1", "f") })
		wg.Go(func() { h.m.ConnectContext("ctx1") })
		wg.Wait()

		enabled := h.m.ListSavedForwards("ctx1")[0].Enabled
		if enabled != h.m.running("f") {
			t.Fatalf("enabled=%v but running=%v", enabled, h.m.running("f"))
		}
		h.m.StopAll()
	}
}
