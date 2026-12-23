package plugin_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
)

func useCacheDir(t *testing.T, dir string) error {
	t.Helper()
	useTestCompilationCache()
	t.Cleanup(func() { _ = plugin.SetCompilationCacheDir(testCacheDir) })
	return plugin.SetCompilationCacheDir(dir)
}

func loadAndClose(t *testing.T, wasm []byte) {
	t.Helper()
	rt, err := plugin.NewWasmRuntime(t.Context(), wasm, "guest-cached", perms(nil, nil), nil, plugin.HostAPIDeps{})
	testza.AssertNoError(t, err)
	if rt != nil {
		testza.AssertNoError(t, rt.Close())
	}
}

func cacheFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// tagged is the module with a custom section appended: the same code, other bytes.
func tagged(wasm []byte, tag string) []byte {
	name := "klados-tag"
	payload := append([]byte{byte(len(name))}, name...)
	payload = append(payload, tag...)
	out := append([]byte{}, wasm...)
	return append(append(out, 0, byte(len(payload))), payload...)
}

func onlyEntry(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, entries, 1)
	return filepath.Join(dir, entries[0].Name())
}

// A second runtime of the same module, as on the next launch, reads the
// compiled code instead of compiling again (which would replace the file).
func TestCompilationCachePersistsCompiledModules(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, useCacheDir(t, dir))
	loadAndClose(t, guestWasm(t))
	files := cacheFiles(t, dir)
	testza.AssertLen(t, files, 1)
	before, err := os.Stat(files[0])
	testza.AssertNoError(t, err)

	loadAndClose(t, guestWasm(t))
	after, err := os.Stat(files[0])
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, os.SameFile(before, after), "the cached module was compiled again")
}

// Entries are per module bytes and per host generation; pruning drops
// what no klados started with for a day, and leaves what another one uses.
func TestCompilationCacheIsKeyedAndPruned(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, useCacheDir(t, dir))
	gen := onlyEntry(t, dir)
	stale := filepath.Join(dir, "host-0.0.1-abi1", "aaaa")
	testza.AssertNoError(t, os.MkdirAll(stale, 0o700))
	unused := filepath.Join(gen, "bbbb")
	testza.AssertNoError(t, os.MkdirAll(unused, 0o700))
	others := []string{filepath.Join(dir, "host-0.0.2-abi1", "cccc"), filepath.Join(gen, "dddd")}
	for _, d := range others {
		testza.AssertNoError(t, os.MkdirAll(d, 0o700))
	}
	old := time.Now().Add(-25 * time.Hour)
	for _, d := range []string{filepath.Dir(stale), unused} {
		testza.AssertNoError(t, os.Chtimes(d, old, old))
	}

	loadAndClose(t, guestWasm(t))
	loadAndClose(t, tagged(guestWasm(t), "other build"))
	testza.AssertLen(t, cacheFiles(t, gen), 2)

	testza.AssertNoError(t, plugin.PruneCompilationCache())
	for _, d := range []string{stale, unused} {
		_, err := os.Stat(d)
		testza.AssertTrue(t, os.IsNotExist(err), d)
	}
	for _, d := range others {
		_, err := os.Stat(d)
		testza.AssertNoError(t, err)
	}
	testza.AssertLen(t, cacheFiles(t, gen), 2)
}

func residentBytes(t *testing.T) int64 {
	t.Helper()
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		t.Skip("needs /proc/self/statm")
	}
	fields := strings.Fields(string(data))
	pages, _ := strconv.ParseInt(fields[1], 10, 64)
	return pages * int64(os.Getpagesize())
}

func settledResidentBytes(t *testing.T) int64 {
	t.Helper()
	// Compiled code is unmapped by finalizers, which run after a collection.
	for range 3 {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
	}
	debug.FreeOSMemory()
	return residentBytes(t)
}

// Hot reload of a plugin whose bytes change on every build keeps memory
// flat: each superseded build is released when its runtime closes (a shared
// cache kept about 24 MB per build of the test guest).
func TestReloadsOfChangingModulesDoNotGrowMemory(t *testing.T) {
	wasm := guestWasm(t)
	for i := range 2 {
		loadAndClose(t, tagged(wasm, fmt.Sprint("warm-up ", i)))
	}
	before := settledResidentBytes(t)
	const reloads = 8
	for i := range reloads {
		loadAndClose(t, tagged(wasm, fmt.Sprint("build ", i)))
	}
	// How soon the finalizers have run is up to the machine.
	var growth int64
	waitFor(t, 30*time.Second, "the superseded builds to be released", func() bool {
		growth = settledResidentBytes(t) - before
		return growth < 48<<20
	})
	t.Logf("resident growth after %d reloads: %d MB", reloads, growth>>20)
}

func TestCompilationCacheToleratesBadDirectories(t *testing.T) {
	wasm := guestWasm(t)

	t.Run("missing", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "not", "there")
		testza.AssertNoError(t, useCacheDir(t, dir))
		loadAndClose(t, wasm)
		testza.AssertLen(t, cacheFiles(t, dir), 1)
	})

	t.Run("unwritable", func(t *testing.T) {
		dir := t.TempDir()
		testza.AssertNoError(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		testza.AssertNotNil(t, useCacheDir(t, dir))
		loadAndClose(t, wasm)
		testza.AssertLen(t, cacheFiles(t, dir), 0)
	})

	t.Run("unwritable after setup", func(t *testing.T) {
		dir := t.TempDir()
		testza.AssertNoError(t, useCacheDir(t, dir))
		gen := onlyEntry(t, dir)
		testza.AssertNoError(t, os.Chmod(gen, 0o500))
		t.Cleanup(func() { _ = os.Chmod(gen, 0o700) })
		loadAndClose(t, tagged(wasm, "unwritable"))
		testza.AssertLen(t, cacheFiles(t, dir), 0)
	})

	t.Run("entry cannot be written", func(t *testing.T) {
		dir := t.TempDir()
		testza.AssertNoError(t, useCacheDir(t, dir))
		module := tagged(wasm, "read-only")
		loadAndClose(t, module)
		files := cacheFiles(t, dir)
		testza.AssertLen(t, files, 1)
		testza.AssertNoError(t, os.Remove(files[0]))
		entryDir := filepath.Dir(files[0])
		testza.AssertNoError(t, os.Chmod(entryDir, 0o500))
		t.Cleanup(func() { _ = os.Chmod(entryDir, 0o700) })
		loadAndClose(t, module)
	})

	t.Run("corrupt", func(t *testing.T) {
		dir := t.TempDir()
		testza.AssertNoError(t, useCacheDir(t, dir))
		loadAndClose(t, wasm)
		files := cacheFiles(t, dir)
		testza.AssertLen(t, files, 1)
		data, err := os.ReadFile(files[0])
		testza.AssertNoError(t, err)
		// The header still matches; reading the code fails, so wazero fails the compile.
		testza.AssertNoError(t, os.WriteFile(files[0], data[:len(data)/2], 0o600))

		loadAndClose(t, wasm)
		loadAndClose(t, wasm)
		files = cacheFiles(t, dir)
		testza.AssertLen(t, files, 1)
		repaired, err := os.ReadFile(files[0])
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, len(data), len(repaired))
	})
}
