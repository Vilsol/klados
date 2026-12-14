package cluster

import (
	"context"
	"path/filepath"
	"time"

	"github.com/Vilsol/slox"
	"github.com/fsnotify/fsnotify"
	"k8s.io/client-go/tools/clientcmd"
)

// kubeconfigDebounce coalesces the write bursts most tools produce when
// rewriting kubeconfigs (truncate+write, atomic rename). Var for tests.
var kubeconfigDebounce = 500 * time.Millisecond

// WatchKubeconfigs watches every kubeconfig source (default precedence paths,
// current extra paths, and importsDir for klados-managed imports) and reloads
// contexts when any of them change on disk — e.g. a cloud CLI rotating certs.
// onChanged receives the ids of contexts whose connection-relevant config
// changed, so the caller can reconnect them.
func (m *Manager) WatchKubeconfigs(ctx context.Context, importsDir string, extraPaths func() []string, onChanged func(changed []string)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	dirs := map[string]struct{}{importsDir: {}}
	for _, p := range append(clientcmd.NewDefaultClientConfigLoadingRules().Precedence, extraPaths()...) {
		dirs[filepath.Dir(p)] = struct{}{}
	}
	for d := range dirs {
		if err := w.Add(d); err != nil {
			slox.Debug(m.ctx, "kubeconfig watch: cannot watch dir", "dir", d, "error", err)
		}
	}

	go func() {
		defer w.Close()
		var debounce *time.Timer
		defer func() {
			if debounce != nil {
				debounce.Stop()
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if !isKubeconfigPath(ev.Name, importsDir, extraPaths()) {
					continue
				}
				if debounce != nil {
					debounce.Stop()
				}
				debounce = time.AfterFunc(kubeconfigDebounce, func() {
					m.reloadAfterFileChange(extraPaths(), onChanged)
				})
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return nil
}

func isKubeconfigPath(path, importsDir string, extras []string) bool {
	if filepath.Dir(path) == importsDir {
		return true
	}
	for _, p := range append(clientcmd.NewDefaultClientConfigLoadingRules().Precedence, extras...) {
		if p == path {
			return true
		}
	}
	return false
}

func (m *Manager) reloadAfterFileChange(extras []string, onChanged func([]string)) {
	// Serialize reloads: Stop() on an already-fired debounce timer is a no-op,
	// so a write burst can otherwise start a second reload while the first is
	// still inside a slow reconnect callback, racing Connect's check-then-write.
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()

	changed := m.reloadLocked(extras)
	m.emitEvent("kubeconfigs:updated", m.ListContexts())
	if len(changed) > 0 {
		slox.Info(m.ctx, "kubeconfig files changed on disk", "changedContexts", changed)
		if onChanged != nil {
			onChanged(changed)
		}
	}
}

// ReloadKubeconfigs loads the kubeconfigs again. A connected context that can
// no longer use what it connected with is disconnected: its id is gone (the
// context was removed or renamed, or its file is gone), it cannot resolve its
// cluster or user any more (a borrowed definition was removed or became
// ambiguous), or it now takes its context, cluster or user from another file
// (a re-homed id, a borrowed definition that moved). It returns the ids of
// the contexts whose definitions changed in their same files, which a caller
// reconnects to pick up new credentials.
func (m *Manager) ReloadKubeconfigs(extras []string) []string {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	return m.reloadLocked(extras)
}

func (m *Manager) isConnected(id ContextID) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.connections[id]
	return ok
}

func (m *Manager) reloadLocked(extras []string) []string {
	m.mu.RLock()
	old := m.entries
	m.mu.RUnlock()

	_ = m.LoadKubeconfigs(extras)

	m.mu.RLock()
	cur := m.byID
	m.mu.RUnlock()
	var changed []string
	for _, prev := range old {
		id := string(prev.id)
		e, ok := cur[prev.id]
		var reason string
		switch {
		case !ok:
			reason = "no longer defined"
		case e.invalid != "":
			reason = e.invalid
		case !e.sameFiles(prev):
			reason = "now defined by another file"
		case e.hash() != prev.hash():
			changed = append(changed, id)
			continue
		default:
			continue
		}
		m.disconnectAfterReload(prev.id, prev.name, reason)
	}

	// Transitional: a connection announced under its name (contextKey) is
	// dropped when the name now resolves to another context, so that
	// name-keyed callers and topics never mix two contexts.
	m.mu.RLock()
	var nameMoved []*Connection
	for id, conn := range m.connections {
		if conn.entry != nil && m.byID[id] != nil && conn.key != m.contextKeyLocked(id) {
			nameMoved = append(nameMoved, conn)
		}
	}
	m.mu.RUnlock()
	for _, conn := range nameMoved {
		m.disconnectAfterReload(conn.ID, conn.Name, "its name now resolves to another file's context")
	}
	return changed
}

func (m *Manager) disconnectAfterReload(id ContextID, name, reason string) {
	if !m.isConnected(id) {
		return
	}
	slox.Info(m.ctx, "disconnecting context after kubeconfig change", "context", name, "id", id, "reason", reason)
	if err := m.Disconnect(string(id)); err != nil {
		slox.Warn(m.ctx, "disconnecting context after kubeconfig change failed", "context", name, "id", id, "error", err)
	}
}
