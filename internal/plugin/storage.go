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
	mu   deadlock.RWMutex
	data map[string]string
	size int
	// second: another klados owns the plugin (Owner). What that one stores is
	// read (Reread), and nothing is changed.
	second bool
	// unwritten are the keys that were changed since the last write.
	unwritten map[string]bool
	// owner says before each write whether the plugin is still this klados', and mark
	// whether it was since the file was read. nil where nobody can tell.
	owner *Owner
	mark  string
	// onLost is told once that another klados has the plugin now.
	onLost   func()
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
	return StorageOf(pluginName, "", nil, nil)
}

// StorageOf is the storage of the plugin that is installed in dir. Is that where
// it is kept, the folder is not made: when it is gone, another klados has
// uninstalled the plugin, and nothing of it is to come back.
//
// Each write asks owner first, as the lock file may have been removed or let go of
// (statefile.Owner). When another klados has the plugin by then, the storage is a
// second one from then on, and lost is called.
func StorageOf(pluginName, installed string, owner *Owner, lost func()) (*PluginStorage, error) {
	p := storagePath(pluginName)
	dir := filepath.Dir(p)
	if installed != dir {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}

	s := &PluginStorage{path: p, owner: owner, onLost: lost, unwritten: map[string]bool{}}
	s.mark, _ = owner.Check()
	s.data, s.size, _ = s.read()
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
	var err error
	s.data, s.size, err = s.read()
	s.saved.Store(err == nil)
	return s
}

func (s *PluginStorage) read() (data map[string]string, size int, err error) {
	raw, err := os.ReadFile(s.path)
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	if data == nil {
		data = map[string]string{}
	}
	for k, v := range data {
		size += len(k) + len(v)
	}
	return data, size, err
}

// Reread takes over what the klados that owns the plugin stored since.
func (s *PluginStorage) Reread() {
	if s.isSecond() {
		s.take(false)
	}
}

func (s *PluginStorage) isSecond() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.second
}

// take reads what another klados stored, and with own has what this one did not
// write yet stay over it. A file that cannot be read then says nothing.
func (s *PluginStorage) take(own bool) {
	data, size, err := s.read()
	if own && err != nil {
		return
	}
	s.mu.Lock()
	was := s.data
	if own {
		for k := range s.unwritten {
			if v, had := data[k]; had {
				size -= len(k) + len(v)
				delete(data, k)
			}
			if v, has := was[k]; has {
				size += len(k) + len(v)
				data[k] = v
			}
		}
	}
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
	for k := range was {
		if _, still := data[k]; !still {
			s.onSet(k)
		}
	}
}

// ask makes sure that the file is this klados' to write. If it was not all the time,
// it takes in what another one stored in between; if that one still has it, this is a
// second klados from now on, and what it did not write yet is lost, as it would be
// with the next write of the other one. The caller holds flushing.
func (s *PluginStorage) ask() (ours bool) {
	mark, err := s.owner.Check()
	if err == nil && mark == s.mark {
		return true
	}
	s.mark = mark
	if !errors.Is(err, statefile.ErrOwned) {
		s.take(true)
		return true
	}
	s.mu.Lock()
	s.second = true
	s.mu.Unlock()
	s.take(false)
	if s.onLost != nil {
		s.onLost()
	}
	return false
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
	s.mu.Lock()
	if s.second {
		s.mu.Unlock()
		return ErrNotOwner
	}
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
	s.unwritten[key] = true
	s.size += grows
	s.mu.Unlock()
	s.changed(key)
	return nil
}

func (s *PluginStorage) Delete(key string) error {
	s.mu.Lock()
	if s.second {
		s.mu.Unlock()
		return ErrNotOwner
	}
	if was, had := s.data[key]; had {
		s.size -= len(key) + len(was)
		delete(s.data, key)
		s.unwritten[key] = true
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

// Gone says whether what was saved is not there any more: another klados uninstalled the
// plugin, and one of its name that is there now has nothing to do with this.
func (s *PluginStorage) Gone() bool {
	_, err := os.Lstat(s.path)
	return s.saved.Load() && errors.Is(err, fs.ErrNotExist)
}

// Flush writes it out now, and no change waits to be written any more. When the
// plugin's folder is gone, or what was saved in it, so is what it stored.
func (s *PluginStorage) Flush() error {
	s.dmu.Lock()
	if s.debounce != nil {
		s.debounce.Stop()
	}
	s.dmu.Unlock()
	s.flushing.Lock()
	defer s.flushing.Unlock()
	if s.isSecond() {
		return nil
	}
	if s.Gone() {
		return nil
	}
	if !s.ask() {
		return nil
	}
	s.mu.Lock()
	data, err := json.MarshalIndent(s.data, "", "  ")
	writing := s.unwritten
	s.unwritten = map[string]bool{}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	err = statefile.Write(s.path, data, 0o644)
	if err == nil {
		s.saved.Store(true)
	} else {
		s.mu.Lock()
		maps.Copy(s.unwritten, writing)
		s.mu.Unlock()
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
