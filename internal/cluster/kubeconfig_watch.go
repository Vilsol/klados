package cluster

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/Vilsol/slox"
	"github.com/fsnotify/fsnotify"
	"k8s.io/client-go/tools/clientcmd"
)

// kubeconfigDebounce coalesces the write bursts most tools produce when
// rewriting kubeconfigs (truncate+write, atomic rename). Var for tests.
var kubeconfigDebounce = 500 * time.Millisecond

// rewriteChecks is how often a reload that would disconnect a context looks
// again, kubeconfigDebounce apart, whether its file was only being rewritten.
const rewriteChecks = 4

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
					m.awaitRewrite(extraPaths(), func() bool {
						select {
						case <-ctx.Done():
							return false
						case <-time.After(kubeconfigDebounce):
							return true
						}
					})
					if ctx.Err() != nil {
						return
					}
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

// awaitRewrite returns once loading the files takes no context's connection
// away, or after rewriteChecks pauses: then the change is meant. A file read
// between its truncation and its write has no contexts, and one read half
// written may lack users.
func (m *Manager) awaitRewrite(extras []string, pause func() bool) {
	for i := 0; i < rewriteChecks && m.losesConnection(extras); i++ {
		if !pause() {
			return
		}
	}
}

func (m *Manager) losesConnection(extras []string) bool {
	entries, _, _ := loadContextEntries(m.ctx, extras)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for id := range m.connections {
		was := m.byID[id]
		if was != nil && !slices.ContainsFunc(entries, func(e *contextEntry) bool {
			return e.canonical == was.canonical && e.name == was.name && e.invalid == ""
		}) {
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
// (a re-homed id, a borrowed definition that moved). It is connected again by
// the reload that finds it defined by the same files as before, unless the
// user disconnected or removed it meanwhile. It returns the ids of
// the contexts whose definitions changed in their same files, which a caller
// reconnects to pick up new credentials.
func (m *Manager) ReloadKubeconfigs(extras []string) []string {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	return m.reloadLocked(extras)
}

func (m *Manager) reloadLocked(extras []string) []string {
	changed, restored := m.load(extras)
	for _, id := range restored {
		slox.Info(m.ctx, "kubeconfig context is back, reconnecting", "context", id)
		if err := m.Connect(m.ctx, id); err != nil {
			slox.Warn(m.ctx, "reconnecting after kubeconfig change failed", "context", id, "error", err)
		}
	}
	return changed
}
