package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/tetratelabs/wazero"
)

// cacheGeneration separates hosts: a klados with another host version or
// ABI never reads these entries. Below it, wazero adds its own version,
// GOOS and GOARCH, and keys each entry by the module bytes and CPU features.
var cacheGeneration = "host-" + HostVersion + "-abi" + strconv.Itoa(ABIVersion)

var errCompile = errors.New("compiling wasm")

var diskCache struct {
	mu   sync.Mutex
	base string // "" keeps compiled modules in memory only
	used map[string]bool
}

// SetCompilationCacheDir keeps compiled plugin modules in dir across
// launches (one subdirectory per module), so a plugin compiles once per
// build of it instead of on every start. "" turns that off. A dir that
// cannot be created or written turns it off too, and the error says why.
func SetCompilationCacheDir(dir string) error {
	base := ""
	var err error
	if dir != "" {
		base = filepath.Join(dir, cacheGeneration)
		if err = probeWritable(base); err != nil {
			base = ""
		}
	}
	diskCache.mu.Lock()
	diskCache.base, diskCache.used = base, map[string]bool{}
	diskCache.mu.Unlock()
	return err
}

func probeWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Remove(f.Name())
}

// cacheKept is how long a cached module stays without a start that uses it. Two
// klados share the cache, maybe of two versions and with other plugins on, and
// neither may take what the other is about to load.
const cacheKept = 24 * time.Hour

// PruneCompilationCache removes the cached modules that no klados started with
// for cacheKept. Call it once the installed plugins have loaded.
func PruneCompilationCache() error {
	diskCache.mu.Lock()
	base, used := diskCache.base, diskCache.used
	diskCache.mu.Unlock()
	if base == "" {
		return nil
	}
	var errs []error
	prune := func(dir string, keep func(name string) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			errs = append(errs, err)
			return
		}
		for _, e := range entries {
			fi, err := e.Info()
			if err == nil && e.IsDir() && !keep(e.Name()) && time.Since(fi.ModTime()) > cacheKept {
				errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
			}
		}
	}
	prune(filepath.Dir(base), func(name string) bool { return name == cacheGeneration })
	prune(base, func(name string) bool { return used[name] })
	return errors.Join(errs...)
}

// moduleCache is the compilation cache of one runtime, backed by its
// module's directory, or memory only (dir ""). It is never shared between
// runtimes: wazero frees a compiled module only when its cache closes, so a
// shared cache kept every superseded build of a reloaded plugin.
type moduleCache struct {
	cache wazero.CompilationCache
	dir   string
}

func cacheFor(ctx context.Context, pluginName string, wasm []byte) moduleCache {
	diskCache.mu.Lock()
	defer diskCache.mu.Unlock()
	if diskCache.base == "" {
		return moduleCache{cache: wazero.NewCompilationCache()}
	}
	sum := sha256.Sum256(wasm)
	key := hex.EncodeToString(sum[:])
	dir := filepath.Join(diskCache.base, key)
	c, err := wazero.NewCompilationCacheWithDir(dir)
	if err != nil {
		slox.Warn(ctx, "plugin compilation cache unavailable, compiling in memory", "plugin", pluginName, "error", err)
		return moduleCache{cache: wazero.NewCompilationCache()}
	}
	diskCache.used[key] = true
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
	return moduleCache{cache: c, dir: dir}
}

func (m moduleCache) close(ctx context.Context) {
	_ = m.cache.Close(ctx)
}

// drop discards the module's directory after wazero could not read or write
// it; the next launch compiles it afresh.
func (m moduleCache) drop(ctx context.Context) {
	m.close(ctx)
	if m.dir != "" {
		_ = os.RemoveAll(m.dir)
	}
}
