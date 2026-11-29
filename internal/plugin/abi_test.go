package plugin_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

// testdata/installed holds the three example plugins as they were installed
// before ABI 2: the manifests and descriptors from git, and node-annotator's
// dist/plugin-tiny.wasm built from testdata/oldabi (the ABI 1 SDK and
// example) with TinyGo 0.40.1 on Go 1.25.7:
//
//	tinygo build -target=wasip1 -no-debug -opt=z -o dist/plugin-tiny.wasm .
func oldTinyGoWasm(t testing.TB) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", "installed", "node-annotator", "dist", "plugin-tiny.wasm"))
	testza.AssertNoError(t, err)
	return b
}

var oldCommand struct {
	once sync.Once
	wasm []byte
	err  error
}

// oldCommandWasm is the ABI 1 example built the old build:go way: a
// standard Go command module.
func oldCommandWasm(t testing.TB) []byte {
	oldCommand.once.Do(func() {
		out, err := os.MkdirTemp("", "klados-oldabi")
		if err != nil {
			oldCommand.err = err
			return
		}
		defer os.RemoveAll(out)
		cmd := exec.Command(goBinary(), "build", "-o", filepath.Join(out, "plugin.wasm"), ".")
		cmd.Dir = filepath.Join("testdata", "oldabi")
		cmd.Env = append(append(os.Environ(), goEnv...), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
		if msg, err := cmd.CombinedOutput(); err != nil {
			oldCommand.err = errors.New(string(msg))
			return
		}
		oldCommand.wasm, oldCommand.err = os.ReadFile(filepath.Join(out, "plugin.wasm"))
	})
	testza.AssertNoError(t, oldCommand.err)
	return oldCommand.wasm
}

// Before ABI versioning, the TinyGo build loaded, ran its init (host calls
// included) and degraded on its first enrich with "plugin_enrich trapped:
// expected 4 params, but passed 2"; the Go command build failed with
// "_start: exited with code 2". Both now fail at load, before any guest code
// runs, with one message that says what to do.
func TestOldABIPluginFailsAtLoad(t *testing.T) {
	for name, wasm := range map[string][]byte{"tinygo": oldTinyGoWasm(t), "go-command": oldCommandWasm(t)} {
		t.Run(name, func(t *testing.T) {
			storage, err := plugin.NewPluginStorage("node-annotator-" + name)
			testza.AssertNoError(t, err)
			ps := perms(map[string][]string{"core.v1.nodes": {"get"}}, func(p *types.Permissions) { p.Storage = boolPtr(true) })
			start := time.Now()
			_, err = plugin.NewWasmRuntime(t.Context(), wasm, "node-annotator", ps, storage, plugin.HostAPIDeps{})
			testza.AssertTrue(t, errors.Is(err, plugin.ErrABI), err)
			testza.AssertContains(t, err.Error(), "built for an older plugin ABI (version 1), which this klados cannot run, so the plugin is switched off. Rebuild it with the current klados plugin SDK (ABI 2) and reinstall it")
			// Compiling the module dominates, and it is slow under -race; the bound only proves no hang.
			testza.AssertTrue(t, time.Since(start) < 2*time.Minute, time.Since(start))
			// The guest's init() stores annotation-prefix: it never ran.
			_, ran := storage.Get("annotation-prefix")
			testza.AssertFalse(t, ran)
		})
	}
}

func TestABIVersionIsChecked(t *testing.T) {
	for version, want := range map[byte]string{
		1: "built for an older plugin ABI (version 1)",
		3: "built for plugin ABI 3, newer than this klados supports (2), so the plugin is switched off. Update klados",
	} {
		_, err := plugin.NewWasmRuntime(t.Context(), abiModule(version), "versioned", perms(nil, nil), nil, plugin.HostAPIDeps{})
		testza.AssertTrue(t, errors.Is(err, plugin.ErrABI), err)
		testza.AssertContains(t, err.Error(), want)
	}
	_, err := plugin.NewWasmRuntime(t.Context(), abiModule(plugin.ABIVersion), "versioned", perms(nil, nil), nil, plugin.HostAPIDeps{})
	testza.AssertNoError(t, err)
}

// abiModule is a minimal hand-assembled module exporting memory,
// plugin_abi_version (returning version), plugin_alloc and plugin_free.
func abiModule(version byte) []byte {
	section := func(id byte, body ...byte) []byte { return append([]byte{id, byte(len(body))}, body...) }
	name := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	exp := func(s string, kind, idx byte) []byte { return append(name(s), kind, idx) }
	m := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	m = append(m, section(1, 3, 0x60, 0, 1, 0x7f, 0x60, 1, 0x7f, 1, 0x7f, 0x60, 2, 0x7f, 0x7f, 0)...)
	m = append(m, section(3, 3, 0, 1, 2)...)
	m = append(m, section(5, 1, 0, 1)...)
	exports := []byte{4}
	exports = append(exports, exp("memory", 2, 0)...)
	exports = append(exports, exp("plugin_abi_version", 0, 0)...)
	exports = append(exports, exp("plugin_alloc", 0, 1)...)
	exports = append(exports, exp("plugin_free", 0, 2)...)
	m = append(m, section(7, exports...)...)
	m = append(m, section(10, 3, 4, 0, 0x41, version, 0x0b, 4, 0, 0x41, 8, 0x0b, 2, 0, 0x0b)...)
	return m
}
