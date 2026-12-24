package volumebrowser

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

type spawnKey struct{ ctx, ns, pvc string }

// Manager stitches together the spawner, tracker, and orphan scanner.
// It exposes the public surface consumed by the Wails service layer (Task 3).
type Manager struct {
	ctx       context.Context
	sessions  *sessions
	hostLabel string
	userLabel string
	connMgr   ConnectionProvider
	tracker   *Tracker
	spawner   *Spawner

	spawnMu       sync.Mutex
	spawnInFlight map[spawnKey]struct{}
	// uncertain: a pod may have been made that is not tracked.
	uncertain atomic.Bool
}

// NewManager is a manager for a klados with that session. locks is a directory
// that every klados of this user on this machine has in common.
func NewManager(ctx context.Context, connMgr ConnectionProvider, sessionUUID, locks string) *Manager {
	host := CurrentHostLabel()
	user := CurrentUserLabel()
	return &Manager{
		ctx:           ctx,
		sessions:      &sessions{dir: locks, own: sessionUUID},
		hostLabel:     host,
		userLabel:     user,
		connMgr:       connMgr,
		tracker:       NewTracker(),
		spawner:       NewSpawnerWithIdentity(sessionUUID, host, user),
		spawnInFlight: make(map[spawnKey]struct{}),
	}
}

// NewManagerWithIdentity is like NewManager but lets the caller (typically a
// test) pin the host+user labels instead of resolving from the environment.
func NewManagerWithIdentity(ctx context.Context, connMgr ConnectionProvider, sessionUUID, host, user, locks string) *Manager {
	host = SanitizeLabelValue(host)
	user = SanitizeLabelValue(user)
	return &Manager{
		ctx:           ctx,
		sessions:      &sessions{dir: locks, own: sessionUUID},
		hostLabel:     host,
		userLabel:     user,
		connMgr:       connMgr,
		tracker:       NewTracker(),
		spawner:       NewSpawnerWithIdentity(sessionUUID, host, user),
		spawnInFlight: make(map[spawnKey]struct{}),
	}
}

// SessionUUID returns the session identifier used by this manager.
// (Exposed so the orphan scanner callers can fabricate matching labels in tests.)
func (m *Manager) SessionUUID() string { return m.sessions.own }

// HostLabel returns the sanitized host label used by this manager.
func (m *Manager) HostLabel() string { return m.hostLabel }

// UserLabel returns the sanitized user label used by this manager.
func (m *Manager) UserLabel() string { return m.userLabel }

func (m *Manager) acquireSpawnSlot(k spawnKey) bool {
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()
	if _, ok := m.spawnInFlight[k]; ok {
		return false
	}
	m.spawnInFlight[k] = struct{}{}
	return true
}

func (m *Manager) releaseSpawnSlot(k spawnKey) {
	m.spawnMu.Lock()
	delete(m.spawnInFlight, k)
	m.spawnMu.Unlock()
}

// Spawn creates a browser pod for the given PVC.
//
// The caller is responsible for resolving the effective VolumeBrowserConfig for
// the target cluster before calling (see config.Config.ResolveForCluster).
// Any SpawnOverrides in req are layered on top of resolvedCfg before pod creation.
func (m *Manager) Spawn(ctx context.Context, req SpawnRequest, resolvedCfg config.VolumeBrowserConfig) (*ManagedPod, error) {
	key := spawnKey{ctx: req.ContextName, ns: req.Namespace, pvc: req.PVCName}
	if !m.acquireSpawnSlot(key) {
		return nil, fmt.Errorf("%w: spawn already in flight for %s/%s", ErrCollision, req.Namespace, req.PVCName)
	}
	defer m.releaseSpawnSlot(key)

	conn, err := m.connMgr.GetConnection(req.ContextName)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	// Collision guard BEFORE creating the pod (fast path).
	if existing := m.findByPVC(req.ContextName, req.Namespace, req.PVCName); existing != nil && !m.over(ctx, conn, existing) {
		return nil, fmt.Errorf("%w: %s/%s already has managed pod %s", ErrCollision, req.Namespace, req.PVCName, existing.PodName)
	}

	merged := applyOverrides(resolvedCfg, req.Overrides)

	if err := m.sessions.hold(); err != nil {
		slox.Warn(m.ctx, "volumebrowser: another klados cannot tell that this one's pods are in use, and may offer to delete them", "error", err)
	}
	pod, err := m.spawner.Spawn(ctx, conn, SpawnParams{Request: req, Resolved: merged})
	if err != nil {
		if !errors.Is(err, ErrPVCNotBound) {
			m.uncertain.Store(true)
		}
		return nil, err
	}

	if err := m.tracker.Add(pod); err != nil {
		// Should be impossible under the spawn lock; belt-and-braces cleanup.
		slox.Warn(m.ctx, "volumebrowser: tracker collision after create, deleting pod", "pod", pod.PodName)
		cleanupCtx, cancel := context.WithTimeout(cluster.Writing(context.Background(), nil), 5*time.Second)
		defer cancel()
		if delErr := conn.Dynamic.Resource(podGVR).Namespace(req.Namespace).Delete(cleanupCtx, pod.PodName, metav1.DeleteOptions{}); delErr != nil {
			slox.Error(m.ctx, "volumebrowser: failed to clean up racy pod", "pod", pod.PodName, "namespace", req.Namespace, "error", delErr)
		}
		return nil, err
	}

	slox.Info(m.ctx, "volumebrowser: spawned pod", "context", req.ContextName, "namespace", req.Namespace, "pvc", req.PVCName, "pod", pod.PodName, "id", pod.ID)
	return pod, nil
}

// over drops a pod that has ended, by its deadline or by other hands: nothing
// can be opened in it any more. The volume may still be held by one that goes.
func (m *Manager) over(ctx context.Context, conn *cluster.Connection, p *ManagedPod) bool {
	pod, err := conn.Dynamic.Resource(podGVR).Namespace(p.Namespace).Get(ctx, p.PodName, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		m.tracker.Remove(p.ID)
		return true
	}
	if err != nil {
		return false
	}
	phase, _, _ := unstructured.NestedString(pod.Object, "status", "phase")
	if phase != "Succeeded" && phase != "Failed" {
		return false
	}
	return m.stopPod(ctx, p) == nil
}

func (m *Manager) findByPVC(ctxName, namespace, pvc string) *ManagedPod {
	for _, p := range m.tracker.ListForContext(ctxName) {
		if p.Namespace == namespace && p.PVCName == pvc {
			return p
		}
	}
	return nil
}

// FindByPVC returns the managed pod tracking the given (context, namespace, pvc),
// or nil/false if none exists. Used by the service layer to build collision
// errors at the Wails boundary.
func (m *Manager) FindByPVC(ctxName, namespace, pvc string) (*ManagedPod, bool) {
	p := m.findByPVC(ctxName, namespace, pvc)
	return p, p != nil
}

// Stop deletes the pod referenced by id from the cluster and removes it from the tracker.
// Returns an error if id is unknown or pod deletion fails.
func (m *Manager) Stop(ctx context.Context, id string) error {
	p, ok := m.tracker.Get(id)
	if !ok {
		return fmt.Errorf("volumebrowser: unknown managed pod id %q", id)
	}
	return m.stopPod(ctx, p)
}

// stopPod is refused at once while the cluster is down: the pod's own
// deadline, a retry or the next orphan scan ends it then.
func (m *Manager) stopPod(ctx context.Context, p *ManagedPod) error {
	ctx = cluster.Writing(cluster.FailFast(ctx), nil)
	conn, err := m.connMgr.GetConnection(p.ContextName)
	if err != nil {
		// Keep the entry so a retry can succeed later — losing it leaves the pod
		// orphaned cluster-side but forgotten locally.
		return fmt.Errorf("getting connection: %w", err)
	}
	err = conn.Dynamic.Resource(podGVR).Namespace(p.Namespace).Delete(ctx, p.PodName, metav1.DeleteOptions{})
	if err != nil && !k8serrors.IsNotFound(err) {
		slox.Warn(m.ctx, "volumebrowser: delete pod failed", "pod", p.PodName, "error", err)
		return fmt.Errorf("deleting pod %s/%s: %w", p.Namespace, p.PodName, err)
	}
	m.tracker.Remove(p.ID)
	slox.Info(m.ctx, "volumebrowser: stopped pod", "context", p.ContextName, "pod", p.PodName, "id", p.ID)
	return nil
}

// StopForContext deletes all managed pods belonging to the given context.
// Errors are logged but do not halt iteration; the returned error is the last non-nil error encountered.
func (m *Manager) StopForContext(ctx context.Context, contextName string) error {
	var lastErr error
	for _, p := range m.tracker.ListForContext(contextName) {
		if err := m.stopPod(ctx, p); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

// StopAll deletes every managed pod across all contexts, each context by
// itself, so that one that does not answer keeps no other's pods alive.
func (m *Manager) StopAll(ctx context.Context) error {
	contexts := map[string]bool{}
	for _, p := range m.tracker.ListAll() {
		contexts[p.ContextName] = true
	}
	errs := make(chan error, len(contexts))
	for name := range contexts {
		go func() { errs <- m.StopForContext(ctx, name) }()
	}
	var failed []error
	for range contexts {
		failed = append(failed, <-errs)
	}
	return errors.Join(failed...)
}

// ListManaged returns managed pods for a given context, or all pods if contextName is "".
func (m *Manager) ListManaged(contextName string) []*ManagedPod {
	if contextName == "" {
		return m.tracker.ListAll()
	}
	return m.tracker.ListForContext(contextName)
}

// AttachTab associates a terminal tab id with a managed pod.
// Returns an error if the id is unknown.
func (m *Manager) AttachTab(id, tabID string) error {
	if !m.tracker.SetTerminalTabID(id, tabID) {
		return fmt.Errorf("volumebrowser: unknown managed pod id %q", id)
	}
	return nil
}

// Close says that this klados is over. Pods that it still has are left over then.
func (m *Manager) Close() {
	m.sessions.end(m.uncertain.Load() || len(m.tracker.ListAll()) > 0)
}

// ScanOrphans returns what other klados left in the context's cluster (see the
// function of that name). The caller is responsible for deciding cleanup policy
// (keep/delete/prompt).
func (m *Manager) ScanOrphans(ctx context.Context, contextName string) ([]OrphanPod, error) {
	conn, err := m.connMgr.GetConnection(contextName)
	if err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}
	return ScanOrphans(ctx, conn, contextName, m.sessions, m.hostLabel, m.userLabel)
}

// CleanupOrphans deletes the pods in the given context that are left over for
// sure, and of the Unsure ones those that the user was asked about, as
// "namespace/name". Errors are logged; the returned error is the last non-nil
// error encountered so callers can surface a single failure.
func (m *Manager) CleanupOrphans(ctx context.Context, contextName string, asked []string) error {
	conn, err := m.connMgr.GetConnection(contextName)
	if err != nil {
		return fmt.Errorf("getting connection: %w", err)
	}
	orphans, err := ScanOrphans(ctx, conn, contextName, m.sessions, m.hostLabel, m.userLabel)
	if err != nil {
		return err
	}
	var lastErr error
	for _, o := range orphans {
		if o.Unsure && !slices.Contains(asked, o.Namespace+"/"+o.PodName) {
			continue
		}
		if err := conn.Dynamic.Resource(podGVR).Namespace(o.Namespace).Delete(ctx, o.PodName, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
			slox.Warn(m.ctx, "volumebrowser: failed to delete orphan pod", "pod", o.PodName, "namespace", o.Namespace, "error", err)
			lastErr = err
		}
	}
	return lastErr
}
