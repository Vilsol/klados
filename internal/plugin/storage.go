package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/adrg/xdg"
	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/statefile"
)

// PluginStorage is a thread-safe, debounced key-value store backed by a JSON file.
// Each plugin gets its own isolated storage at $XDG_DATA_HOME/klados/plugins/{name}/storage.json.
type PluginStorage struct {
	// second: another klados owns the plugin (Owner). What that one stores is
	// read (Reread), and nothing is changed.
	second   bool
	mu       deadlock.RWMutex
	data     map[string]string
	size     int
	path     string
	dmu      deadlock.Mutex
	debounce *time.Timer
	// flushing keeps a write of what was there before from ending after a newer
	// one, or in the folder of the plugin that comes next.
	flushing deadlock.Mutex
	onSet    func(key string)
	// saved: the file was there. Once it is gone, another klados uninstalled the
	// plugin, and the folder is that of another one of its name.
	saved atomic.Bool
}

// OnSet has fn called after each Set and Delete with its key. Call it
// before others use the storage.
func (s *PluginStorage) OnSet(fn func(key string)) { s.onSet = fn }

func NewPluginStorage(pluginName string) (*PluginStorage, error) {
	return StorageOf(pluginName, "")
}

// StorageOf is the storage of the plugin that is installed in dir. Is that where
// it is kept, the folder is not made: when it is gone, another klados has
// uninstalled the plugin, and nothing of it is to come back.
func StorageOf(pluginName, installed string) (*PluginStorage, error) {
	p := storagePath(pluginName)
	dir := filepath.Dir(p)
	if installed != dir {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}

	s := &PluginStorage{
		data: make(map[string]string),
		path: p,
	}

	s.data, s.size = s.read()
	_, err := os.Lstat(p)
	s.saved.Store(err == nil)
	return s, nil
}

// storagePath is the file of what a plugin stored, in whichever folder the plugin
// is installed.
func storagePath(pluginName string) string {
	return filepath.Join(xdg.DataHome, "klados", "plugins", pluginName, storageFile)
}

// NewSecondStorage is the storage of a plugin that another klados owns.
func NewSecondStorage(pluginName string) *PluginStorage {
	s := &PluginStorage{second: true, path: storagePath(pluginName)}
	s.data, s.size = s.read()
	return s
}

func (s *PluginStorage) read() (data map[string]string, size int) {
	if raw, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(raw, &data)
	}
	if data == nil {
		data = map[string]string{}
	}
	for k, v := range data {
		size += len(k) + len(v)
	}
	return data, size
}

// Reread takes over what the klados that owns the plugin stored since.
func (s *PluginStorage) Reread() {
	if !s.second {
		return
	}
	data, size := s.read()
	s.mu.Lock()
	was := s.data
	s.data, s.size = data, size
	s.mu.Unlock()
	if s.onSet == nil {
		return
	}
	for k, v := range data {
		if before, had := was[k]; !had || before != v {
			s.onSet(k)
		}
	}
	maps.DeleteFunc(was, func(k, _ string) bool { _, still := data[k]; return still })
	for k := range was {
		s.onSet(k)
	}
}

func (s *PluginStorage) Get(key string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.data[key]
	return v, ok
}

// maxStorage bounds the keys and values of one plugin: they are in memory, and
// all of them are written out after a change.
const maxStorage = 16 << 20

// Set fails when the storage is full and this does not make it smaller, or when
// another klados owns the plugin.
func (s *PluginStorage) Set(key, value string) error {
	if s.second {
		return ErrNotOwner
	}
	s.mu.Lock()
	was, had := s.data[key]
	grows := len(value) - len(was)
	if !had {
		grows += len(key)
	}
	if grows > 0 && s.size+grows > maxStorage {
		s.mu.Unlock()
		return fmt.Errorf("the plugin's storage is full: at most %d MiB", maxStorage>>20)
	}
	s.data[key] = value
	s.size += grows
	s.mu.Unlock()
	s.changed(key)
	return nil
}

func (s *PluginStorage) Delete(key string) error {
	if s.second {
		return ErrNotOwner
	}
	s.mu.Lock()
	if was, had := s.data[key]; had {
		s.size -= len(key) + len(was)
		delete(s.data, key)
	}
	s.mu.Unlock()
	s.changed(key)
	return nil
}

func (s *PluginStorage) changed(key string) {
	s.saveDebounced()
	if s.onSet != nil {
		s.onSet(key)
	}
}

func (s *PluginStorage) List() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	return keys
}

// Flush writes it out now, and no change waits to be written any more. When the
// plugin's folder is gone, or what was saved in it, so is what it stored.
func (s *PluginStorage) Flush() error {
	if s.second {
		return nil
	}
	s.dmu.Lock()
	if s.debounce != nil {
		s.debounce.Stop()
	}
	s.dmu.Unlock()
	s.flushing.Lock()
	defer s.flushing.Unlock()
	s.mu.RLock()
	data, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	if _, gone := os.Lstat(s.path); s.saved.Load() && errors.Is(gone, fs.ErrNotExist) {
		return nil
	}
	err = statefile.Write(s.path, data, 0o644)
	if err == nil {
		s.saved.Store(true)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *PluginStorage) saveDebounced() {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.debounce != nil {
		s.debounce.Stop()
	}
	s.debounce = time.AfterFunc(500*time.Millisecond, func() {
		_ = s.Flush()
	})
}
