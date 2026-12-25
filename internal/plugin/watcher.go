package plugin

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"github.com/fsnotify/fsnotify"
	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/caught"
)

// PluginWatcher watches plugin directories for changes and triggers reloads
// via a callback after a 200ms debounce.
type PluginWatcher struct {
	watcher   *fsnotify.Watcher
	onReload  func(name string)
	onStorage func(name string)
	folder    string // the plugins folder, "" until WatchFolder
	consents  string
	onFolder  func()
	dirs      map[string]string // pluginDir → pluginName
	stores    map[string]string // pluginName → the file of what it stored
	debounces map[string]*time.Timer
	stopped   bool
	mu        deadlock.Mutex
	ctx       context.Context
	done      chan struct{}
}

func NewPluginWatcher(ctx context.Context, onReload func(name string)) (*PluginWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &PluginWatcher{
		watcher:   w,
		onReload:  onReload,
		dirs:      make(map[string]string),
		stores:    make(map[string]string),
		debounces: make(map[string]*time.Timer),
		ctx:       ctx,
		done:      make(chan struct{}),
	}, nil
}

// OnStorage has fn called when a plugin's storage was written, by whichever
// klados. Call it before Start.
func (w *PluginWatcher) OnStorage(fn func(name string)) { w.onStorage = fn }

// WatchFolder has fn called after plugins came to or went from the plugins
// folder, or what the user said of one (Consents.Path) changed: by another
// klados, the command line, or by hand. Call it before Start.
func (w *PluginWatcher) WatchFolder(folder, consents string, fn func()) error {
	w.folder, w.consents, w.onFolder = folder, consents, fn
	return errors.Join(w.watcher.Add(folder), w.watcher.Add(filepath.Dir(consents)))
}

// Watch adds a plugin directory and all its subdirectories to the watch list.
func (w *PluginWatcher) Watch(pluginName, pluginDir string) error {
	slox.Debug(w.ctx, "plugin watcher watching", "plugin", pluginName, "dir", pluginDir)
	w.mu.Lock()
	w.dirs[pluginDir] = pluginName
	w.stores[pluginName] = storagePath(pluginName)
	w.mu.Unlock()
	return w.watchRecursive(pluginDir)
}

func (w *PluginWatcher) watchRecursive(dir string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir // thousands of folders, of which klados uses nothing
		}
		if d.IsDir() {
			return w.watcher.Add(path)
		}
		return nil
	})
}

// Unwatch removes a plugin's directory from the watch list.
func (w *PluginWatcher) Unwatch(pluginDir string) {
	w.mu.Lock()
	delete(w.stores, w.dirs[pluginDir])
	delete(w.dirs, pluginDir)
	w.mu.Unlock()

	_ = filepath.WalkDir(pluginDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = w.watcher.Remove(path)
		}
		return nil
	})
}

// Start begins watching for events in a background goroutine.
func (w *PluginWatcher) Start() {
	go caught.Loop(w.ctx, "following the plugins folder", w.loop)
}

// Stop shuts down the watcher and cancels pending reloads.
func (w *PluginWatcher) Stop() {
	w.mu.Lock()
	w.stopped = true
	for name, t := range w.debounces {
		t.Stop()
		delete(w.debounces, name)
	}
	w.mu.Unlock()
	close(w.done)
	_ = w.watcher.Close()
}

// lookEvery is how often the folder, the consents and what is stored are looked
// at besides: a notification can get lost, or be of the moment before a plugin is
// watched, and some file systems send none.
const lookEvery = 2 * time.Second

func (w *PluginWatcher) loop() {
	look := time.NewTicker(lookEvery)
	defer look.Stop()
	last, stored := w.changedAt(), map[string]os.FileInfo{}
	for {
		select {
		case <-w.done:
			return
		case <-look.C:
			if now := w.changedAt(); now != last {
				last = now
				w.soon("", w.onFolder)
			}
			w.lookAtStorages(stored)
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(event)
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			slox.Warn(w.ctx, "plugin watcher error", "error", err)
		}
	}
}

// changedAt is when plugins last came or went, and when a consent changed.
func (w *PluginWatcher) changedAt() (at [2]time.Time) {
	if w.onFolder == nil {
		return at
	}
	for i, path := range []string{w.folder, w.consents} {
		if fi, err := os.Stat(path); err == nil {
			at[i] = fi.ModTime()
		}
	}
	return at
}

// lookAtStorages tells of the files that are others than those in last.
func (w *PluginWatcher) lookAtStorages(last map[string]os.FileInfo) {
	if w.onStorage == nil {
		return
	}
	w.mu.Lock()
	stores := maps.Clone(w.stores)
	w.mu.Unlock()
	for name, path := range stores {
		now, err := os.Stat(path)
		if err != nil {
			delete(last, name)
			continue
		}
		was := last[name]
		if last[name] = now; was == nil || !os.SameFile(was, now) || !was.ModTime().Equal(now.ModTime()) {
			w.onStorage(name)
		}
	}
}

func (w *PluginWatcher) handleEvent(event fsnotify.Event) {
	// When a new directory is created inside a watched plugin dir, watch it too.
	if event.Op.Has(fsnotify.Create) {
		if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
			_ = w.watcher.Add(event.Name)
		}
	}

	base := filepath.Base(event.Name)
	if event.Name == w.consents && w.consents != "" || filepath.Dir(event.Name) == w.folder && !strings.HasPrefix(base, ".") {
		w.soon("", w.onFolder)
	}

	name, ok := w.pluginForPath(event.Name)
	if !ok {
		return
	}
	switch {
	case strings.HasPrefix(base, "."+storageFile):
		return // being written
	case base == storageFile:
		if w.onStorage != nil && !event.Op.Has(fsnotify.Remove) {
			w.onStorage(name)
		}
		return
	}

	slox.Debug(w.ctx, "plugin file changed, scheduling reload", "plugin", name, "file", event.Name, "op", event.Op)
	w.soon(name, func() { w.onReload(name) })
}

// soon calls fn once nothing asked for it again for a while.
func (w *PluginWatcher) soon(name string, fn func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	if t, exists := w.debounces[name]; exists {
		t.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(200*time.Millisecond, func() {
		w.mu.Lock()
		// A timer that fired while Stop or a newer event held the lock is stale.
		current := !w.stopped && w.debounces[name] == timer
		if current {
			delete(w.debounces, name)
		}
		w.mu.Unlock()
		if current {
			defer caught.Panic(w.ctx, "loading what changed in the plugins folder", nil)
			fn()
		}
	})
	w.debounces[name] = timer
}

func (w *PluginWatcher) pluginForPath(path string) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for dir, name := range w.dirs {
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return name, true
		}
	}
	return "", false
}
