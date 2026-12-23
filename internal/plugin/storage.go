package plugin

import (
	"encoding/json"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"os"
	"path/filepath"
	"time"

	"github.com/adrg/xdg"
)

// PluginStorage is a thread-safe, debounced key-value store backed by a JSON file.
// Each plugin gets its own isolated storage at $XDG_DATA_HOME/klados/plugins/{name}/storage.json.
type PluginStorage struct {
	mu       deadlock.RWMutex
	data     map[string]string
	size     int
	path     string
	dmu      deadlock.Mutex
	debounce *time.Timer
	onSet    func(key string)
}

// OnSet has fn called after each Set and Delete with its key. Call it
// before others use the storage.
func (s *PluginStorage) OnSet(fn func(key string)) { s.onSet = fn }

func NewPluginStorage(pluginName string) (*PluginStorage, error) {
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", pluginName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	p := filepath.Join(dir, storageFile)
	s := &PluginStorage{
		data: make(map[string]string),
		path: p,
	}

	data, err := os.ReadFile(p)
	if err == nil {
		_ = json.Unmarshal(data, &s.data)
	}
	for k, v := range s.data {
		s.size += len(k) + len(v)
	}

	return s, nil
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

// Set fails when the storage is full and this does not make it smaller.
func (s *PluginStorage) Set(key, value string) error {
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

func (s *PluginStorage) Delete(key string) {
	s.mu.Lock()
	if was, had := s.data[key]; had {
		s.size -= len(key) + len(was)
		delete(s.data, key)
	}
	s.mu.Unlock()
	s.changed(key)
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

// Flush writes it out now, and no change waits to be written any more.
func (s *PluginStorage) Flush() error {
	s.dmu.Lock()
	if s.debounce != nil {
		s.debounce.Stop()
	}
	s.dmu.Unlock()
	s.mu.RLock()
	data, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o644)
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
