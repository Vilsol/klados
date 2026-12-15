package portforward

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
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
	ID          string        `json:"id"`
	ContextName string        `json:"contextName"`
	Namespace   string        `json:"namespace"`
	TargetKind  TargetKind    `json:"targetKind"`
	TargetName  string        `json:"targetName"`
	TargetGVR   string        `json:"targetGVR,omitempty"`
	LocalPort   int           `json:"localPort"`
	RemotePort  int           `json:"remotePort"`
	Enabled     bool          `json:"enabled"`
	Status      ForwardStatus `json:"status"`
	PodName     string        `json:"podName,omitempty"`
	PodPort     int           `json:"podPort,omitempty"`
	Error       string        `json:"error,omitempty"`
}

type ConnectionProvider interface {
	GetConnection(contextName string) (*cluster.Connection, error)
}

// stateKeys is implemented by *cluster.Manager. The package keys forwards
// by context id; config.json keeps a context's saved forwards under its
// StateKey, which is the id except while the context's name is held (a
// listed kubeconfig that did not load comes before it): then the name. A
// provider without it (tests) stores under the id as it is.
type stateKeys interface {
	StateKey(ref string) string
	Resolve(ref string) (cluster.ContextID, bool)
	ContextKey(id string) string
	WriteState(write func() error) error
}

// configKey is the config.json key of the context's saved forwards.
func (m *Manager) configKey(ctxID string) string {
	if k, ok := m.connMgr.(stateKeys); ok {
		return k.StateKey(ctxID)
	}
	return ctxID
}

// contextID is the context a config.json key stands for: a held name's is
// the id it resolves to.
func (m *Manager) contextID(key string) string {
	if k, ok := m.connMgr.(stateKeys); ok {
		if id, ok := k.Resolve(key); ok {
			return string(id)
		}
	}
	return key
}

// topicKeys are the contexts a per-context topic goes out under: the id and,
// while the frontend knows contexts by name, the transitional key
// (cluster.Manager.ContextKey) when it differs.
func (m *Manager) topicKeys(ctxID string) []string {
	if k, ok := m.connMgr.(stateKeys); ok {
		if key := k.ContextKey(ctxID); key != ctxID {
			return []string{ctxID, key}
		}
	}
	return []string{ctxID}
}

// tunnelFunc runs one port-forward tunnel: it calls onReady with the bound
// local port once listening, then blocks until the tunnel drops or ctx ends.
type tunnelFunc func(ctx context.Context, conn *cluster.Connection, namespace, podName string, localPort, remotePort int, onReady func(uint16)) error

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

type Manager struct {
	mu       deadlock.Mutex
	forwards map[string]*forward
	// idLocks serialize "change the saved forward, then halt or ensure" per
	// ID, so a concurrent operation never acts on a half-applied change.
	idLocks map[string]*deadlock.Mutex
	// emitMu orders snapshot publication so subscribers never see an older
	// snapshot after a newer one.
	emitMu deadlock.Mutex

	connMgr   ConnectionProvider
	cfg       *config.Config
	emitEvent func(string, any)
	ctx       context.Context

	tunnel      tunnelFunc
	checkPort   func(port int) error
	backoffMin  time.Duration
	backoffMax  time.Duration
	stableAfter time.Duration
	stopTimeout time.Duration
}

func NewManager(connMgr ConnectionProvider, cfg *config.Config, emitEvent func(string, any), ctx context.Context) *Manager {
	return &Manager{
		forwards:    make(map[string]*forward),
		idLocks:     make(map[string]*deadlock.Mutex),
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
		stable, err := classifyPodTarget(m.ctx, conn, spec.Namespace, spec.TargetName)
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
		if err := m.checkPort(spec.LocalPort); err != nil {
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
			if err := m.checkPort(saved.LocalPort); err != nil {
				return ForwardSpec{}, err
			}
		}
	}
	if err := m.updateSaved(ctxID, id, func(f *config.SavedPortForward) { f.Enabled = true }); err != nil {
		return ForwardSpec{}, err
	}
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
	key := m.configKey(ctxID)
	m.cfg.Read(func(c *config.Config) {
		forwards := c.PortForwards[key]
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

func (m *Manager) stateLocked(ctxID string, s config.SavedPortForward, connErr error) ForwardSpec {
	if f, ok := m.forwards[s.ID]; ok && f.spec.ContextName == ctxID {
		spec := f.spec
		spec.Enabled = s.Enabled
		return spec
	}
	spec := specFromSaved(ctxID, s)
	switch {
	case !s.Enabled:
		spec.Status = StatusStopped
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
		if f.spec.ContextName == ctxID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	m.haltAll(ids)
	m.publish(ctxID)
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
	ctx, cancel := context.WithCancel(m.ctx)
	sup := &supervisor{cancel: cancel, done: make(chan struct{}), kick: make(chan struct{}, 1)}
	spec := specFromSaved(ctxID, saved)
	spec.Status = StatusConnecting
	m.forwards[id] = &forward{spec: spec, sup: sup}
	m.mu.Unlock()

	slox.Info(m.ctx, "port-forward starting", "id", id, "context", ctxID, "kind", spec.TargetKind, "target", spec.TargetName)
	go m.supervise(ctx, sup, id)
}

// halt stops the supervisor for id (if any) and forgets its live state.
func (m *Manager) halt(id string) {
	m.mu.Lock()
	f, ok := m.forwards[id]
	delete(m.forwards, id)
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

func (m *Manager) lockID(id string) (unlock func()) {
	m.mu.Lock()
	l, ok := m.idLocks[id]
	if !ok {
		l = &deadlock.Mutex{}
		m.idLocks[id] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (m *Manager) running(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.forwards[id]
	return ok && f.sup != nil
}

func (m *Manager) supervise(ctx context.Context, sup *supervisor, id string) {
	defer close(sup.done)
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
			if err := m.checkPort(spec.LocalPort); err != nil {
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
				m.finish(sup, id, StatusTargetGone, err.Error())
				return
			case errors.As(err, &perm):
				slox.Warn(m.ctx, "port-forward failed", "id", id, "error", err)
				m.finish(sup, id, StatusFailed, err.Error())
				return
			}
			slox.Warn(m.ctx, "port-forward target not resolved", "id", id, "error", err, "retryIn", backoff)
			m.setStatus(sup, id, attempt, StatusReconnecting, err.Error())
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
		tunnelErr := m.tunnel(tunnelCtx, conn, spec.Namespace, tgt.pod, spec.LocalPort, tgt.port, func(port uint16) {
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
// context snapshot on portforward:{ctx}:updated, each under topicKeys.
func (m *Manager) publish(ctxID string, ids ...string) {
	if m.emitEvent == nil {
		return
	}
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	keys := m.topicKeys(ctxID)
	for _, id := range ids {
		spec := m.get(ctxID, id)
		for _, k := range keys {
			m.emitEvent(fmt.Sprintf("portforward:%s:%s", k, id), spec)
		}
	}
	list := m.ListForwards(ctxID)
	for _, k := range keys {
		m.emitEvent(fmt.Sprintf("portforward:%s:updated", k), list)
	}
}

func (m *Manager) saved(ctxID, id string) (config.SavedPortForward, bool) {
	var out config.SavedPortForward
	var found bool
	key := m.configKey(ctxID)
	m.cfg.Read(func(c *config.Config) {
		for _, f := range c.PortForwards[key] {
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
	return m.contextID(stored), found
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

// writeSaved applies fn to the config under ctxID's config key and saves
// it. config.Update mutates before it saves, so on a failed save the
// forward's entry is put back as it was: memory never holds a change the
// file does not. The key is computed and used with no change of held
// context state in between (cluster.Manager.WriteState).
func (m *Manager) writeSaved(ctxID, id string, fn func(c *config.Config, key string)) error {
	write := func() error {
		var prev config.SavedPortForward
		idx := -1
		key := m.configKey(ctxID)
		err := m.cfg.Update(func(c *config.Config) {
			idx = slices.IndexFunc(c.PortForwards[key], func(f config.SavedPortForward) bool { return f.ID == id })
			if idx >= 0 {
				prev = c.PortForwards[key][idx]
			}
			fn(c, key)
		})
		if err == nil {
			return nil
		}
		_ = m.cfg.Update(func(c *config.Config) {
			forwards := slices.DeleteFunc(c.PortForwards[key], func(f config.SavedPortForward) bool { return f.ID == id })
			if idx >= 0 {
				forwards = slices.Insert(forwards, min(idx, len(forwards)), prev)
			}
			setForwards(c, key, forwards)
		})
		return err
	}
	if k, ok := m.connMgr.(stateKeys); ok {
		return k.WriteState(write)
	}
	return write()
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
	switch spec.TargetKind {
	case TargetKindPod, TargetKindStatefulPod:
	case TargetKindSelector:
		if _, err := parseGVR(spec.TargetGVR); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown target kind %q", spec.TargetKind)
	}
	return nil
}

func localPortFree(port int) error {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("local port %d is not available: %w", port, err)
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
