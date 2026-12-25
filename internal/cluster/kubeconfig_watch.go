package cluster

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Vilsol/slox"
	"github.com/fsnotify/fsnotify"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/Vilsol/klados/internal/caught"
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

	// Which folders those are changes with the list of files and with the links
	// on the way to them.
	loaded := make(chan struct{}, 1)
	m.OnLoad(func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	matters := m.watchTrails(w, importsDir, extraPaths())

	go func() {
		defer w.Close()
		defer caught.Panic(ctx, "following the kubeconfigs", nil)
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
			case <-loaded:
				matters = m.watchTrails(w, importsDir, extraPaths())
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if !matters[ev.Name] && filepath.Dir(ev.Name) != importsDir {
					continue
				}
				matters = m.watchTrails(w, importsDir, extraPaths())
				if debounce != nil {
					debounce.Stop()
				}
				debounce = time.AfterFunc(kubeconfigDebounce, func() {
					defer caught.Panic(ctx, "reading the kubeconfigs", nil)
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

// watchTrails watches for changes of the trail of each kubeconfig, and returns
// the paths on them.
func (m *Manager) watchTrails(w *fsnotify.Watcher, importsDir string, extras []string) map[string]bool {
	matters := map[string]bool{}
	dirs := map[string]bool{importsDir: true}
	for _, p := range slices.Concat(clientcmd.NewDefaultClientConfigLoadingRules().Precedence, extras) {
		for _, on := range trail(p) {
			matters[on] = true
			dirs[filepath.Dir(on)] = true
		}
	}
	// It has a folder more for everything that Nix ever built, and no file in it
	// changes.
	delete(dirs, "/nix/store")
	for d := range dirs {
		// One that is watched already stays so.
		if err := w.Add(d); err != nil {
			slox.Debug(m.ctx, "kubeconfig watch: cannot watch dir", "dir", d, "error", err)
		}
	}
	return matters
}

// trail is where a change can make another file of path: each symbolic link on
// the way, and the file, or what is missing first. Home managers link a
// kubeconfig, and Kubernetes the files of a mounted Secret, by way of a link
// that it replaces.
func trail(path string) []string {
	var out []string
	path = filepath.Clean(path)
	for range 40 { // as many links as Linux follows
		at, rest := firstLink(path)
		if at == "" {
			return append(out, path)
		}
		out = append(out, at)
		target, err := os.Readlink(at)
		if err != nil {
			return out
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(at), target)
		}
		path = filepath.Join(target, rest)
	}
	return out
}

// firstLink is the first part of path that is a symbolic link, or missing, and
// what follows it; at is "" if there is none.
func firstLink(path string) (at, rest string) {
	for i := 1; i <= len(path); i++ {
		if i < len(path) && !os.IsPathSeparator(path[i]) {
			continue
		}
		if info, err := os.Lstat(path[:i]); err != nil || info.Mode()&os.ModeSymlink != 0 {
			return path[:i], path[i:]
		}
	}
	return "", ""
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
