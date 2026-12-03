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
// onChanged receives the names of contexts whose connection-relevant config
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

	m.mu.RLock()
	old := m.entries
	m.mu.RUnlock()

	_ = m.LoadKubeconfigs(extras)

	m.mu.RLock()
	cur := m.entries
	m.mu.RUnlock()
	// A context whose name now comes from another file (the file that hid it
	// is gone) is another cluster under the same name: disconnect it rather
	// than let the caller reconnect it there.
	var changed, moved []string
	for name, e := range cur {
		prev, had := old[name]
		switch {
		case had && prev.source != e.source:
			moved = append(moved, name)
		case !had || prev.hash() != e.hash():
			changed = append(changed, name)
		}
	}
	for name := range old {
		if _, ok := cur[name]; !ok {
			changed = append(changed, name)
		}
	}
	for _, name := range moved {
		if _, err := m.GetConnection(name); err != nil {
			continue
		}
		slox.Info(m.ctx, "kubeconfig context now comes from another file, disconnecting", "context", name, "path", cur[name].source)
		if err := m.Disconnect(name); err != nil {
			slox.Warn(m.ctx, "disconnecting moved context failed", "context", name, "error", err)
		}
	}

	m.emitEvent("kubeconfigs:updated", m.ListContexts())
	if len(changed) > 0 {
		slox.Info(m.ctx, "kubeconfig files changed on disk", "changedContexts", changed)
		if onChanged != nil {
			onChanged(changed)
		}
	}
}
