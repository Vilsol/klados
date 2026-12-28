package portforward

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/Vilsol/slox"
	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
)

type TargetKind string

const (
	// TargetKindPod is a pod with a generated name: it is never replaced by a
	// pod of the same name, so once it is gone the forward stops for good.
	TargetKindPod TargetKind = "pod"
	// TargetKindStatefulPod is a pod with a stable name (StatefulSet member)
	// that comes back under the same name after it is recreated.
	TargetKindStatefulPod TargetKind = "statefulpod"
	// TargetKindSelector is a Service or workload, re-resolved to its best pod
	// on every connect.
	TargetKindSelector TargetKind = "selector"
)

type ForwardStatus string

const (
	StatusConnecting   ForwardStatus = "connecting"
	StatusActive       ForwardStatus = "active"
	StatusReconnecting ForwardStatus = "reconnecting"
	// StatusWaiting: enabled, but its cluster is not connected.
	StatusWaiting ForwardStatus = "waiting"
	// StatusTargetGone: the generated-name pod it pointed at no longer exists.
	StatusTargetGone ForwardStatus = "target-gone"
	// StatusFailed: the forward cannot work as configured; not retried. A
	// taken local port is the exception: it is rechecked locally, without
	// contacting the cluster, and the forward resumes once the port is free.
	StatusFailed  ForwardStatus = "failed"
	StatusStopped ForwardStatus = "stopped"
)

type ForwardSpec struct {
	ID          string     `json:"id"`
	ContextName string     `json:"contextName"`
	Namespace   string     `json:"namespace"`
	TargetKind  TargetKind `json:"targetKind"`
	TargetName  string     `json:"targetName"`
	TargetGVR   string     `json:"targetGVR,omitempty"`
	LocalPort   int        `json:"localPort"`
	// Address is the local one it listens on, "" for the loopback ones.
	Address    string        `json:"address,omitempty"`
	RemotePort int           `json:"remotePort"`
	Enabled    bool          `json:"enabled"`
	Status     ForwardStatus `json:"status"`
	PodName    string        `json:"podName,omitempty"`
	PodPort    int           `json:"podPort,omitempty"`
	Error      string        `json:"error,omitempty"`
}

type ConnectionProvider interface {
	GetConnection(contextName string) (*cluster.Connection, error)
	DisplayName(contextName string) string
}

// endpoint is where a forward listens.
type endpoint struct {
	address string // "" for the loopback ones
	port    int    // 0 for any that is free
}

func (s ForwardSpec) local() endpoint { return endpoint{s.Address, s.LocalPort} }

// tunnelFunc runs one port-forward tunnel: it calls onReady with the bound
// local port once listening, then blocks until the tunnel drops or ctx ends.
type tunnelFunc func(ctx context.Context, conn *cluster.Connection, namespace, podName string, local endpoint, remotePort int, onReady func(uint16)) error

type supervisor struct {
	cancel context.CancelFunc
	done   chan struct{}
	kick   chan struct{}
}

type forward struct {
	spec        ForwardSpec
	sup         *supervisor
	attempt     int
	activeSince time.Time
	// restart ends the tunnel attempt in flight, if any, so it is redialed.
	restart context.CancelFunc
}

// claim is that of a forward to its local port. until is for when its cluster is
// disconnected: zero before.
type claim struct {
	spec  ForwardSpec
	until time.Time
}

type Manager struct {
	mu       deadlock.Mutex
	forwards map[string]*forward
	// ports has whose each local port is (holderLocked).
	ports map[endpoint]claim
	// idLocks serialize "change the saved forward, then halt or ensure" per
	// ID, so a concurrent operation never acts on a half-applied change. One is
	// here while somebody holds or awaits it.
	idLocks map[string]*idLock
	// emitMu orders snapshot publication so subscribers never see an older
	// snapshot after a newer one.
	emitMu deadlock.Mutex

	connMgr   ConnectionProvider
	cfg       *config.Config
	emitEvent func(string, any)
	ctx       context.Context

	tunnel      tunnelFunc
	checkPort   func(local endpoint) error
	backoffMin  time.Duration
	backoffMax  time.Duration
	stableAfter time.Duration
	stopTimeout time.Duration
	// portGrace is how long a port stays that of a forward whose cluster was
	// disconnected: a changed kubeconfig or setting connects it again at once.
	portGrace time.Duration
	// onlyAsked is OnlyWhenAsked.
	onlyAsked bool
	// ended is why a stopped forward no longer runs (EndContext).
	ended map[string]string
}

// OnlyWhenAsked has a forward run only from the moment a user starts it until its
// cluster is disconnected: a connect starts none, and a disconnect disables them.
// Call it before the first connect.
func (m *Manager) OnlyWhenAsked() { m.onlyAsked = true }

func NewManager(connMgr ConnectionProvider, cfg *config.Config, emitEvent func(string, any), ctx context.Context) *Manager {
	return &Manager{
		forwards:    make(map[string]*forward),
		ports:       make(map[endpoint]claim),
		idLocks:     make(map[string]*idLock),
		ended:       make(map[string]string),
		connMgr:     connMgr,
		cfg:         cfg,
		emitEvent:   emitEvent,
		ctx:         ctx,
		tunnel:      defaultRunTunnel,
		checkPort:   localPortFree,
		backoffMin:  time.Second,
		backoffMax:  30 * time.Second,
		stableAfter: 15 * time.Second,
		stopTimeout: 3 * time.Second,
		portGrace:   10 * time.Second,
	}
}

// Start creates a new saved, enabled forward and starts it.
func (m *Manager) Start(spec ForwardSpec) (ForwardSpec, error) {
	conn, err := m.connMgr.GetConnection(spec.ContextName)
	if err != nil {
		return ForwardSpec{}, fmt.Errorf("getting connection: %w", err)
	}
	if err := validate(spec); err != nil {
		return ForwardSpec{}, err
	}
	if spec.TargetKind == TargetKindPod || spec.TargetKind == TargetKindStatefulPod {
		stable, err := classifyPodTarget(cluster.FailFast(m.ctx), conn, spec.Namespace, spec.TargetName)
		if err != nil {
			return ForwardSpec{}, err
		}
		if stable {
			spec.TargetKind = TargetKindStatefulPod
		}
	}
	if spec.ID == "" {
		if spec.ID, err = newForwardID(); err != nil {
			return ForwardSpec{}, err
		}
	}
	if spec.LocalPort != 0 {
		if err := m.portFree(spec.ID, spec.local()); err != nil {
			return ForwardSpec{}, err
		}
	}
	if err := m.SaveForward(spec.ContextName, config.SavedPortForward{
		ID:         spec.ID,
		Namespace:  spec.Namespace,
		Resource:   spec.TargetName,
		TargetKind: string(spec.TargetKind),
		TargetName: spec.TargetName,
		TargetGVR:  spec.TargetGVR,
		LocalPort:  spec.LocalPort,
		Address:    spec.Address,
		RemotePort: spec.RemotePort,
		Enabled:    true,
	}); err != nil {
		return ForwardSpec{}, fmt.Errorf("saving forward: %w", err)
	}
	return m.get(spec.ContextName, spec.ID), nil
}

// Enable marks a saved forward as wanted and starts it if its cluster is
// connected. Enabling a forward that is already running only cuts a pending
// backoff short, so Retry on a forward waiting for its local port rechecks it.
func (m *Manager) Enable(ctxID, id string) (ForwardSpec, error) {
	defer m.lockID(id)()
	saved, ok := m.saved(ctxID, id)
	if !ok {
		return ForwardSpec{}, fmt.Errorf("saved forward %q not found", id)
	}
	if !m.running(id) && saved.LocalPort != 0 {
		if _, err := m.connMgr.GetConnection(ctxID); err == nil {
			if err := m.portFree(id, specFromSaved(ctxID, saved).local()); err != nil {
				return ForwardSpec{}, err
			}
		}
	}
	if err := m.updateSaved(ctxID, id, func(f *config.SavedPortForward) { f.Enabled = true }); err != nil {
		return ForwardSpec{}, err
	}
	m.mu.Lock()
	delete(m.ended, id)
	m.mu.Unlock()
	m.ensure(ctxID, id)
	m.retryNow(id)
	m.publish(ctxID, id)
	return m.get(ctxID, id), nil
}

// Disable marks a saved forward as not wanted and stops it. It stays saved.
func (m *Manager) Disable(ctxID, id string) error {
	defer m.lockID(id)()
	if _, ok := m.saved(ctxID, id); !ok {
		return fmt.Errorf("saved forward %q not found", id)
	}
	if err := m.updateSaved(ctxID, id, func(f *config.SavedPortForward) { f.Enabled = false }); err != nil {
		return err
	}
	m.halt(id)
	m.publish(ctxID, id)
	return nil
}

// StopForward disables the forward with the given ID in whichever context
// it belongs to.
func (m *Manager) StopForward(id string) error {
	ctxID, ok := m.contextOf(id)
	if !ok {
		return fmt.Errorf("forward %q not found", id)
	}
	return m.Disable(ctxID, id)
}

// SaveForward creates or replaces a saved forward and reconciles it: a
// running supervisor is restarted with the new spec, or stopped if disabled.
func (m *Manager) SaveForward(ctxID string, fwd config.SavedPortForward) error {
	if fwd.ID == "" {
		id, err := newForwardID()
		if err != nil {
			return err
		}
		fwd.ID = id
	}
	defer m.lockID(fwd.ID)()
	err := m.writeSaved(ctxID, fwd.ID, func(c *config.Config, key string) {
		if c.PortForwards == nil {
			c.PortForwards = make(map[string][]config.SavedPortForward)
		}
		forwards := c.PortForwards[key]
		for i, f := range forwards {
			if f.ID == fwd.ID {
				forwards[i] = fwd
				return
			}
		}
		c.PortForwards[key] = append(forwards, fwd)
	})
	if err != nil {
		return err
	}
	m.halt(fwd.ID)
	m.ensure(ctxID, fwd.ID)
	m.publish(ctxID, fwd.ID)
	return nil
}

func (m *Manager) RemoveSavedForward(ctxID, id string) error {
	defer m.lockID(id)()
	err := m.writeSaved(ctxID, id, func(c *config.Config, key string) {
		forwards := slices.DeleteFunc(c.PortForwards[key], func(f config.SavedPortForward) bool { return f.ID == id })
		setForwards(c, key, forwards)
	})
	if err != nil {
		return err
	}
	m.halt(id)
	m.publish(ctxID, id)
	return nil
}

func (m *Manager) SetForwardEnabled(ctxID, id string, enabled bool) error {
	if enabled {
		_, err := m.Enable(ctxID, id)
		return err
	}
	return m.Disable(ctxID, id)
}

func (m *Manager) ListSavedForwards(ctxID string) []config.SavedPortForward {
	var result []config.SavedPortForward
	m.cfg.Read(func(c *config.Config) {
		forwards := c.PortForwards[ctxID]
		result = make([]config.SavedPortForward, len(forwards))
		copy(result, forwards)
	})
	return result
}

// ListForwards returns the live state of every enabled forward in the
// context, in saved order. Disabled forwards are omitted.
func (m *Manager) ListForwards(ctxID string) []ForwardSpec {
	saved := m.ListSavedForwards(ctxID)
	_, connErr := m.connMgr.GetConnection(ctxID)

	m.mu.Lock()
	defer m.mu.Unlock()
	result := []ForwardSpec{}
	for _, s := range saved {
		if !s.Enabled {
			continue
		}
		result = append(result, m.stateLocked(ctxID, s, connErr))
	}
	return result
}

// ForwardStates is ListForwards with those that are stopped.
func (m *Manager) ForwardStates(ctxID string) []ForwardSpec {
	saved := m.ListSavedForwards(ctxID)
	_, connErr := m.connMgr.GetConnection(ctxID)
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ForwardSpec, len(saved))
	for i, s := range saved {
		out[i] = m.stateLocked(ctxID, s, connErr)
	}
	return out
}

func (m *Manager) stateLocked(ctxID string, s config.SavedPortForward, connErr error) ForwardSpec {
	if f, ok := m.forwards[s.ID]; ok && f.spec.ContextName == ctxID {
		spec := f.spec
		spec.Enabled = s.Enabled
		return spec
	}
	spec := specFromSaved(ctxID, s)
	switch {
	case !s.Enabled:
		spec.Status, spec.Error = StatusStopped, m.ended[s.ID]
	case connErr != nil:
		spec.Status = StatusWaiting
		spec.Error = "cluster not connected"
	default:
		spec.Status = StatusConnecting
	}
	return spec
}

func (m *Manager) get(ctxID, id string) ForwardSpec {
	s, _ := m.saved(ctxID, id)
	_, connErr := m.connMgr.GetConnection(ctxID)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked(ctxID, s, connErr)
}

// ConnectContext starts a supervisor for every enabled saved forward of a
// context that just connected.
func (m *Manager) ConnectContext(ctxID string) {
	if m.onlyAsked {
		m.publish(ctxID)
		return
	}
	for _, s := range m.ListSavedForwards(ctxID) {
		if s.Enabled {
			m.ensure(ctxID, s.ID)
		}
	}
	m.publish(ctxID)
}

// DisconnectContext stops every supervisor of a context that disconnected.
// Saved forwards keep their enabled flag so the next connect restores them.
func (m *Manager) DisconnectContext(ctxID string) {
	m.mu.Lock()
	var ids []string
	for id, f := range m.forwards {
		if f.spec.ContextName != ctxID {
			continue
		}
		ids = append(ids, id)
		if local := f.spec.local(); m.ports[local].spec.ID == id {
			spec := f.spec
			spec.Status = StatusStopped
			m.ports[local] = claim{spec, time.Now().Add(m.portGrace)}
		}
	}
	m.mu.Unlock()
	if m.onlyAsked {
		_ = m.cfg.Update(func(c *config.Config) {
			for i := range c.PortForwards[ctxID] {
				c.PortForwards[ctxID][i].Enabled = false
			}
		})
	}
	m.haltAll(ids)
	m.publish(ctxID)
}

// EndContext is for a context that klados is about to connect anew: under
// OnlyWhenAsked its forwards end with that, and each says why. Otherwise they start
// again with the connection.
func (m *Manager) EndContext(ctxID, why string) {
	if !m.onlyAsked {
		return
	}
	m.mu.Lock()
	for id, f := range m.forwards {
		if f.spec.ContextName == ctxID && f.sup != nil {
			m.ended[id] = why
		}
	}
	m.mu.Unlock()
	m.DisconnectContext(ctxID)
}

// KickContext runs when the cluster recovers from a failed health check.
// Supervisors waiting out a backoff retry immediately, and tunnels in flight
// are redialed: one that looks up may be half-open after the outage, and
// client-go only notices that when the kernel gives up on the socket.
func (m *Manager) KickContext(ctxID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.forwards {
		if f.spec.ContextName != ctxID || f.sup == nil {
			continue
		}
		if f.restart != nil {
			f.restart()
			continue
		}
		nudge(f.sup)
	}
}

// retryNow cuts a pending backoff short; a tunnel in flight is left alone.
func (m *Manager) retryNow(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f, ok := m.forwards[id]; ok && f.sup != nil && f.restart == nil {
		nudge(f.sup)
	}
}

func nudge(sup *supervisor) {
	select {
	case sup.kick <- struct{}{}:
	default:
	}
}

// StopAll stops every supervisor without touching saved state (shutdown).
func (m *Manager) StopAll() {
	slox.Info(m.ctx, "stopping all port forwards")
	m.mu.Lock()
	var ids []string
	for id := range m.forwards {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	m.haltAll(ids)
}

// keepsForwards says whether the saved forwards are this klados'. Those of a second
// klados are the first one's, and those of OnlyWhenAsked are not in the config.
func (m *Manager) keepsForwards() bool { return !m.onlyAsked && !m.cfg.Second() }

// dropTimeout is how long quitting may wait for what DropGone asks.
const dropTimeout = 2 * time.Second

// DropGone removes the saved forwards that ended because their pod is gone. It is
// for the end of klados, before StopAll. Each cluster is asked again first, as a
// pod of that name may have come back: without its answer the forward stays.
func (m *Manager) DropGone() {
	if !m.keepsForwards() {
		return
	}
	m.mu.Lock()
	var ended []ForwardSpec
	for _, f := range m.forwards {
		if f.spec.Status == StatusTargetGone {
			ended = append(ended, f.spec)
		}
	}
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(cluster.ReadsOnly(cluster.FailFast(m.ctx)), dropTimeout)
	defer cancel()
	answers := make(chan *ForwardSpec, len(ended))
	for _, f := range ended {
		go func() {
			if conn, err := m.connMgr.GetConnection(f.ContextName); err == nil && podGone(ctx, conn, f.Namespace, f.TargetName) {
				answers <- &f
				return
			}
			answers <- nil
		}()
	}
	var gone []*ForwardSpec
	for range ended {
		// Not only by ctx: a call that waits for a credential plugin outlasts it.
		select {
		case f := <-answers:
			if f != nil {
				gone = append(gone, f)
			}
		case <-ctx.Done():
		}
	}
	if len(gone) == 0 {
		return
	}
	if err := m.cfg.Update(func(c *config.Config) {
		for _, f := range gone {
			setForwards(c, f.ContextName, slices.DeleteFunc(c.PortForwards[f.ContextName], func(s config.SavedPortForward) bool {
				return s.ID == f.ID && s.Enabled && s.Namespace == f.Namespace && s.TargetName == f.TargetName
			}))
		}
	}); err != nil {
		slox.Warn(m.ctx, "port-forwards whose pods are gone could not be removed", "error", err)
		return
	}
	for _, f := range gone {
		slox.Info(m.ctx, "port-forward removed, its pod is gone", "id", f.ID, "context", f.ContextName, "target", f.TargetName)
	}
}

func (m *Manager) Cfg() *config.Config {
	return m.cfg
}

// ensure starts a supervisor for an enabled saved forward unless one is
// already running for its ID, so it is safe to call any number of times.
// The saved entry and the connection are checked under m.mu, so a Disable,
// Remove or DisconnectContext either sees the new supervisor or ensure sees
// their change.
func (m *Manager) ensure(ctxID, id string) {
	m.mu.Lock()
	if f, ok := m.forwards[id]; ok && f.sup != nil {
		m.mu.Unlock()
		return
	}
	saved, ok := m.saved(ctxID, id)
	if !ok || !saved.Enabled {
		m.mu.Unlock()
		return
	}
	if _, err := m.connMgr.GetConnection(ctxID); err != nil {
		m.mu.Unlock()
		return
	}
	// The supervisor reports a refusal and tries again.
	ctx, cancel := context.WithCancel(cluster.Writing(cluster.FailFast(m.ctx), nil))
	sup := &supervisor{cancel: cancel, done: make(chan struct{}), kick: make(chan struct{}, 1)}
	spec := specFromSaved(ctxID, saved)
	spec.Status = StatusConnecting
	m.forwards[id] = &forward{spec: spec, sup: sup}
	if _, taken := m.holderLocked(id, spec.local()); !taken {
		m.ports[spec.local()] = claim{spec: spec}
	}
	m.mu.Unlock()

	slox.Info(m.ctx, "port-forward starting", "id", id, "context", ctxID, "kind", spec.TargetKind, "target", spec.TargetName)
	go m.supervise(ctx, sup, id)
}

// halt stops the supervisor for id (if any) and forgets its live state.
func (m *Manager) halt(id string) {
	m.mu.Lock()
	f, ok := m.forwards[id]
	delete(m.forwards, id)
	if ok {
		if c := m.ports[f.spec.local()]; c.spec.ID == id && c.until.IsZero() {
			delete(m.ports, f.spec.local())
		}
	}
	m.mu.Unlock()
	if !ok || f.sup == nil {
		return
	}
	slox.Info(m.ctx, "port-forward stopping", "id", id)
	f.sup.cancel()
	select {
	case <-f.sup.done:
	case <-time.After(m.stopTimeout):
		slox.Warn(m.ctx, "port-forward did not stop in time", "id", id)
	}
}

// haltAll stops the supervisors in parallel, so stuck tunnels share one
// stopTimeout instead of adding up.
func (m *Manager) haltAll(ids []string) {
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { m.halt(id) })
	}
	wg.Wait()
}

type idLock struct {
	deadlock.Mutex
	users int // under Manager.mu
}

func (m *Manager) lockID(id string) (unlock func()) {
	m.mu.Lock()
	l, ok := m.idLocks[id]
	if !ok {
		l = &idLock{}
		m.idLocks[id] = l
	}
	l.users++
	m.mu.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		m.mu.Lock()
		defer m.mu.Unlock()
		if l.users--; l.users == 0 {
			delete(m.idLocks, id)
		}
	}
}

func (m *Manager) running(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.forwards[id]
	return ok && f.sup != nil
}

func (m *Manager) supervise(ctx context.Context, sup *supervisor, id string) {
	defer close(sup.done)
	defer caught.Panic(ctx, "keeping up a port-forward", func(err error) { m.finish(sup, id, StatusFailed, err.Error()) })
	backoff := m.backoffMin
	portBusy := false

	for {
		spec, attempt, ok := m.beginAttempt(sup, id)
		if !ok {
			return
		}

		// A taken local port is not transient: client-go dials the API server
		// before it listens, so wait for the port locally instead of redialing.
		if spec.LocalPort != 0 {
			if err := m.portFree(id, spec.local()); err != nil {
				if !portBusy {
					slox.Warn(m.ctx, "port-forward local port in use", "id", id, "port", spec.LocalPort, "error", err)
				}
				portBusy = true
				m.setStatus(sup, id, attempt, StatusFailed, err.Error()+"; waiting for it to be free")
				if !m.wait(ctx, sup, backoff) {
					return
				}
				backoff = min(backoff*2, m.backoffMax)
				continue
			}
			if portBusy {
				portBusy = false
				backoff = m.backoffMin
				m.setStatus(sup, id, attempt, StatusConnecting, "")
			}
		}

		var tgt target
		conn, err := m.connMgr.GetConnection(spec.ContextName)
		if err == nil {
			tgt, err = resolveTarget(ctx, conn, spec)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			var gone *targetGoneError
			var perm *permanentError
			switch {
			case errors.As(err, &gone):
				slox.Warn(m.ctx, "port-forward target gone", "id", id, "error", err)
				reason := err.Error()
				if m.keepsForwards() {
					reason += "; this port-forward is removed when klados quits"
				}
				m.finish(sup, id, StatusTargetGone, reason)
				return
			case errors.As(err, &perm):
				slox.Warn(m.ctx, "port-forward failed", "id", id, "error", err)
				m.finish(sup, id, StatusFailed, err.Error())
				return
			}
			slox.Warn(m.ctx, "port-forward target not resolved", "id", id, "error", err, "retryIn", backoff)
			m.setStatus(sup, id, attempt, StatusReconnecting, cluster.Cause(err))
			if !m.wait(ctx, sup, backoff) {
				return
			}
			backoff = min(backoff*2, m.backoffMax)
			continue
		}
		if tgt.stable && spec.TargetKind == TargetKindPod {
			m.upgradeToStatefulPod(sup, id)
		}
		m.setTarget(sup, id, attempt, tgt)

		tunnelCtx, restart := context.WithCancel(ctx)
		m.enterTunnel(sup, id, restart)
		tunnelAttempt := attempt
		tunnelErr := m.tunnel(tunnelCtx, conn, spec.Namespace, tgt.pod, spec.local(), tgt.port, func(port uint16) {
			m.markActive(sup, id, tunnelAttempt, int(port))
		})
		restarted := tunnelCtx.Err() != nil
		restart()
		if ctx.Err() != nil {
			return
		}

		activeFor, attempt := m.endAttempt(sup, id, attempt)
		if activeFor >= m.stableAfter {
			backoff = m.backoffMin
		}
		if restarted {
			slox.Info(m.ctx, "port-forward redialing after cluster recovery", "id", id, "pod", tgt.pod)
			m.setStatus(sup, id, attempt, StatusReconnecting, "redialing after cluster recovery")
			continue
		}
		reason := "tunnel closed"
		if tunnelErr != nil {
			reason = tunnelErr.Error()
		}
		slox.Warn(m.ctx, "port-forward tunnel dropped", "id", id, "pod", tgt.pod, "error", reason, "retryIn", backoff)
		m.setStatus(sup, id, attempt, StatusReconnecting, reason)
		if !m.wait(ctx, sup, backoff) {
			return
		}
		backoff = min(backoff*2, m.backoffMax)
	}
}

func (m *Manager) wait(ctx context.Context, sup *supervisor, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-sup.kick:
	}
	return true
}

// current returns the forward if sup is still the supervisor of record for
// id, so late callbacks from a replaced or stopped supervisor are dropped.
func (m *Manager) current(sup *supervisor, id string) (*forward, bool) {
	f, ok := m.forwards[id]
	if !ok || f.sup != sup {
		return nil, false
	}
	return f, true
}

func (m *Manager) beginAttempt(sup *supervisor, id string) (ForwardSpec, int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.current(sup, id)
	if !ok {
		return ForwardSpec{}, 0, false
	}
	f.attempt++
	f.activeSince = time.Time{}
	return f.spec, f.attempt, true
}

// enterTunnel records how to restart the tunnel about to run and drops any
// kick received since the last wait: it was for a wait that is over.
func (m *Manager) enterTunnel(sup *supervisor, id string, restart context.CancelFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.current(sup, id)
	if !ok {
		return
	}
	f.restart = restart
	select {
	case <-sup.kick:
	default:
	}
}

// endAttempt closes the tunnel attempt: it returns how long the tunnel was
// active and a new attempt number, so a late onReady from the dead tunnel
// no longer matches and cannot mark the forward active.
func (m *Manager) endAttempt(sup *supervisor, id string, attempt int) (time.Duration, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.current(sup, id)
	if !ok {
		return 0, attempt
	}
	f.restart = nil
	if f.attempt != attempt {
		return 0, attempt
	}
	var d time.Duration
	if !f.activeSince.IsZero() {
		d = time.Since(f.activeSince)
	}
	f.activeSince = time.Time{}
	f.attempt++
	return d, f.attempt
}

// mutate applies fn to the forward if sup is still its supervisor and, when
// attempt > 0, that attempt is still the current one.
func (m *Manager) mutate(sup *supervisor, id string, attempt int, fn func(f *forward)) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.current(sup, id)
	if !ok || (attempt > 0 && f.attempt != attempt) {
		return "", false
	}
	fn(f)
	return f.spec.ContextName, true
}

func (m *Manager) setTarget(sup *supervisor, id string, attempt int, tgt target) {
	if ctxID, ok := m.mutate(sup, id, attempt, func(f *forward) {
		f.spec.PodName = tgt.pod
		f.spec.PodPort = tgt.port
	}); ok {
		m.publish(ctxID, id)
	}
}

func (m *Manager) setStatus(sup *supervisor, id string, attempt int, status ForwardStatus, reason string) {
	if ctxID, ok := m.mutate(sup, id, attempt, func(f *forward) {
		f.spec.Status = status
		f.spec.Error = reason
	}); ok {
		m.publish(ctxID, id)
	}
}

func (m *Manager) markActive(sup *supervisor, id string, attempt, localPort int) {
	assigned := false
	ctxID, ok := m.mutate(sup, id, attempt, func(f *forward) {
		if f.spec.LocalPort == 0 && localPort != 0 {
			f.spec.LocalPort = localPort
			m.ports[f.spec.local()] = claim{spec: f.spec}
			assigned = true
		}
		f.spec.Status = StatusActive
		f.spec.Error = ""
		f.activeSince = time.Now()
	})
	if !ok {
		return
	}
	slox.Info(m.ctx, "port-forward active", "id", id, "localPort", localPort)
	if assigned {
		// Keep the auto-assigned port across reconnects and restarts.
		_ = m.updateSaved(ctxID, id, func(s *config.SavedPortForward) {
			if s.LocalPort == 0 {
				s.LocalPort = localPort
			}
		})
	}
	m.publish(ctxID, id)
}

func (m *Manager) upgradeToStatefulPod(sup *supervisor, id string) {
	if ctxID, ok := m.mutate(sup, id, 0, func(f *forward) {
		f.spec.TargetKind = TargetKindStatefulPod
	}); ok {
		_ = m.updateSaved(ctxID, id, func(s *config.SavedPortForward) {
			s.TargetKind = string(TargetKindStatefulPod)
		})
	}
}

// finish records a terminal status. The entry stays (without a supervisor)
// so the UI keeps showing why the forward is not running.
func (m *Manager) finish(sup *supervisor, id string, status ForwardStatus, reason string) {
	if ctxID, ok := m.mutate(sup, id, 0, func(f *forward) {
		f.spec.Status = status
		f.spec.Error = reason
		f.sup = nil
	}); ok {
		m.publish(ctxID, id)
	}
}

// publish emits portforward:{ctx}:{id} for each changed forward, then the
// context snapshot on portforward:{ctx}:updated, under the context id.
func (m *Manager) publish(ctxID string, ids ...string) {
	if m.emitEvent == nil {
		return
	}
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	for _, id := range ids {
		m.emitEvent(fmt.Sprintf("portforward:%s:%s", ctxID, id), m.get(ctxID, id))
	}
	m.emitEvent(fmt.Sprintf("portforward:%s:updated", ctxID), m.ListForwards(ctxID))
}

func (m *Manager) saved(ctxID, id string) (config.SavedPortForward, bool) {
	var out config.SavedPortForward
	var found bool
	m.cfg.Read(func(c *config.Config) {
		for _, f := range c.PortForwards[ctxID] {
			if f.ID == id {
				out, found = f, true
				return
			}
		}
	})
	return out, found
}

func (m *Manager) contextOf(id string) (string, bool) {
	var stored string
	var found bool
	m.cfg.Read(func(c *config.Config) {
		for key, forwards := range c.PortForwards {
			for _, f := range forwards {
				if f.ID == id {
					stored, found = key, true
					return
				}
			}
		}
	})
	return stored, found
}

func (m *Manager) updateSaved(ctxID, id string, fn func(*config.SavedPortForward)) error {
	return m.writeSaved(ctxID, id, func(c *config.Config, key string) {
		for i := range c.PortForwards[key] {
			if c.PortForwards[key][i].ID == id {
				fn(&c.PortForwards[key][i])
				return
			}
		}
	})
}

// writeSaved applies fn to the config under ctxID and saves it.
// config.Update mutates before it saves, so on a failed save the forward's
// entry is put back as it was: memory never holds a change the file does
// not.
func (m *Manager) writeSaved(ctxID, id string, fn func(c *config.Config, key string)) error {
	var prev config.SavedPortForward
	idx := -1
	err := m.cfg.Update(func(c *config.Config) {
		idx = slices.IndexFunc(c.PortForwards[ctxID], func(f config.SavedPortForward) bool { return f.ID == id })
		if idx >= 0 {
			prev = c.PortForwards[ctxID][idx]
		}
		fn(c, ctxID)
	})
	if err == nil {
		return nil
	}
	_ = m.cfg.Update(func(c *config.Config) {
		forwards := slices.DeleteFunc(c.PortForwards[ctxID], func(f config.SavedPortForward) bool { return f.ID == id })
		if idx >= 0 {
			forwards = slices.Insert(forwards, min(idx, len(forwards)), prev)
		}
		setForwards(c, ctxID, forwards)
	})
	return err
}

func setForwards(c *config.Config, key string, forwards []config.SavedPortForward) {
	if len(forwards) == 0 {
		delete(c.PortForwards, key)
		return
	}
	if c.PortForwards == nil {
		c.PortForwards = make(map[string][]config.SavedPortForward)
	}
	c.PortForwards[key] = forwards
}

func specFromSaved(ctxID string, s config.SavedPortForward) ForwardSpec {
	return ForwardSpec{
		ID:          s.ID,
		ContextName: ctxID,
		Namespace:   s.Namespace,
		TargetKind:  TargetKind(s.TargetKind),
		TargetName:  s.TargetName,
		TargetGVR:   s.TargetGVR,
		LocalPort:   s.LocalPort,
		Address:     s.Address,
		RemotePort:  s.RemotePort,
		Enabled:     s.Enabled,
	}
}

func validate(spec ForwardSpec) error {
	if spec.TargetName == "" || spec.Namespace == "" {
		return errors.New("target name and namespace are required")
	}
	if spec.RemotePort <= 0 || spec.RemotePort > 65535 {
		return fmt.Errorf("invalid remote port %d", spec.RemotePort)
	}
	if spec.LocalPort < 0 || spec.LocalPort > 65535 {
		return fmt.Errorf("invalid local port %d", spec.LocalPort)
	}
	if spec.Address != "" && net.ParseIP(spec.Address) == nil {
		return fmt.Errorf("%s is no IP address", spec.Address)
	}
	switch spec.TargetKind {
	case TargetKindPod, TargetKindStatefulPod:
	case TargetKindSelector:
		if _, err := realtime.ParseGVR(spec.TargetGVR); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown target kind %q", spec.TargetKind)
	}
	return nil
}

// holderLocked is the forward that a local port belongs to, if that is another one
// than id. It is the first that was started for it, and has it until it is stopped or
// its cluster is disconnected, whatever becomes of its tunnel meanwhile. Otherwise the
// port would go to another cluster by itself, and who uses it would not know.
func (m *Manager) holderLocked(id string, local endpoint) (by ForwardSpec, ok bool) {
	c, claimed := m.ports[local]
	if local.port == 0 || !claimed || c.spec.ID == id {
		return ForwardSpec{}, false
	}
	if f := m.forwards[c.spec.ID]; f != nil && f.spec.local() == local {
		return f.spec, true
	}
	return c.spec, time.Now().Before(c.until)
}

// portFree refuses a local port that is another forward's, or that is taken.
func (m *Manager) portFree(id string, local endpoint) error {
	m.mu.Lock()
	by, taken := m.holderLocked(id, local)
	if f := m.forwards[id]; !taken && f != nil {
		m.ports[local] = claim{spec: f.spec}
	}
	m.mu.Unlock()
	if !taken {
		return m.checkPort(local)
	}
	whose := fmt.Sprintf("the port-forward of %s on %s", by.TargetName, m.connMgr.DisplayName(by.ContextName))
	if by.Status == StatusActive {
		return fmt.Errorf("local port %d is not available: %s has it", local.port, whose)
	}
	return fmt.Errorf("local port %d is not available: it is kept for %s, which does not run now (stop that one to use the port here)", local.port, whose)
}

func localPortFree(local endpoint) error {
	l, err := net.Listen("tcp", net.JoinHostPort(cmp.Or(local.address, "127.0.0.1"), strconv.Itoa(local.port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		if by := holder(local.port); by != "" {
			return fmt.Errorf("local port %d is not available: %s has it", local.port, by)
		}
	}
	if err != nil {
		return fmt.Errorf("local port %d is not available: %w", local.port, err)
	}
	return l.Close()
}

func newForwardID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
