package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

// Audit C3: wasi.filesystem mounted the install directory with WithDirMount,
// so a guest could rewrite its own manifest and read any host file through a
// relative symlink it created itself.
func TestFilesystemMountCannotBeEscaped(t *testing.T) {
	const name = "guest-fs"
	const secret = "host secret"
	installDir := filepath.Join(xdg.DataHome, "klados", "plugins", name)
	testza.AssertNoError(t, os.MkdirAll(installDir, 0o700))
	manifest := `{"name":"guest-fs"}`
	testza.AssertNoError(t, os.WriteFile(filepath.Join(installDir, "manifest.json"), []byte(manifest), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(xdg.DataHome, "outside-secret.txt"), []byte(secret), 0o600))

	dataDir := plugin.DataDir(name)
	testza.AssertEqual(t, filepath.Join(xdg.DataHome, "klados", "plugin-data", name), dataDir)
	testza.AssertNoError(t, os.MkdirAll(dataDir, 0o700))
	testza.AssertNoError(t, os.Symlink(filepath.Join(xdg.DataHome, "outside-secret.txt"), filepath.Join(dataDir, "planted")))
	testza.AssertNoError(t, os.Symlink(xdg.DataHome, filepath.Join(dataDir, "planted-dir")))

	st, err := plugin.NewPluginStorage(name)
	testza.AssertNoError(t, err)
	ps := perms(nil, func(p *types.Permissions) {
		p.Storage = boolPtr(true)
		p.Wasi.Filesystem = boolPtr(true)
	})
	rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), name, ps, st, plugin.HostAPIDeps{}, plugin.Limits{})
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })

	testza.AssertNoError(t, rt.Command("", "fs"))
	waitFor(t, 30*time.Second, "fs probe", func() bool { _, ok := st.Get("fs"); return ok })
	raw, _ := st.Get("fs")
	var res map[string]string
	testza.AssertNoError(t, json.Unmarshal([]byte(raw), &res))
	t.Logf("probe: %v", res)

	// The data directory works as a scratch area.
	testza.AssertEqual(t, "ok", res["write"])
	testza.AssertEqual(t, "hello", res["readback"])
	got, err := os.ReadFile(filepath.Join(dataDir, "note.txt"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "hello", string(got))

	// Nothing outside it is reachable.
	for _, key := range []string{"via-rel-link", "via-abs-link", "dotdot", "planted", "planted-dir"} {
		testza.AssertTrue(t, strings.HasPrefix(res[key], "error: "), key+": "+res[key])
	}
	for _, key := range []string{"symlink-rel", "symlink-abs", "hardlink"} {
		testza.AssertTrue(t, strings.HasPrefix(res[key], "error: "), key+": "+res[key])
	}

	// The manifest that decides permissions is not the file the guest wrote.
	got, err = os.ReadFile(filepath.Join(installDir, "manifest.json"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, manifest, string(got))
	testza.AssertFalse(t, strings.Contains(res["ls"], "storage.json"), res["ls"])
}

// In a klados that does not own the plugin its data directory can be read and
// not changed.
func TestFilesystemMountOfASecondKlados(t *testing.T) {
	const name = "guest-fs-second"
	dataDir := plugin.DataDir(name)
	testza.AssertNoError(t, os.MkdirAll(dataDir, 0o700))
	note := filepath.Join(dataDir, "note.txt")
	testza.AssertNoError(t, os.WriteFile(note, []byte("the owner's"), 0o600))
	st, err := plugin.NewPluginStorage(name)
	testza.AssertNoError(t, err)
	ps := perms(nil, func(p *types.Permissions) {
		p.Storage = boolPtr(true)
		p.Wasi.Filesystem = boolPtr(true)
	})
	rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), name, ps.Second(), st, plugin.HostAPIDeps{}, plugin.Limits{})
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })

	testza.AssertNoError(t, rt.Command("", "fs"))
	waitFor(t, 30*time.Second, "fs probe", func() bool { _, ok := st.Get("fs"); return ok })
	raw, _ := st.Get("fs")
	var res map[string]string
	testza.AssertNoError(t, json.Unmarshal([]byte(raw), &res))
	testza.AssertTrue(t, strings.HasPrefix(res["write"], "error: "), res["write"])
	testza.AssertEqual(t, "the owner's", res["readback"])
	files, err := os.ReadDir(dataDir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, files, 1)
}

// The klados that has the plugin asks before each change of its data directory whether
// it still has it, as the lock file may be gone and another one have the plugin.
func TestFilesystemMountAsksForTheOwner(t *testing.T) {
	const name = "guest-fs-lost"
	mine := atomic.Bool{}
	mine.Store(true)
	fs := func() map[string]string {
		st, err := plugin.NewPluginStorage(name)
		testza.AssertNoError(t, err)
		ps := perms(nil, func(p *types.Permissions) {
			p.Storage = boolPtr(true)
			p.Wasi.Filesystem = boolPtr(true)
		})
		rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), name, ps, st, plugin.HostAPIDeps{Mine: mine.Load}, plugin.Limits{})
		testza.AssertNoError(t, err)
		defer func() { _ = rt.Close() }()
		testza.AssertNoError(t, st.Delete("fs")) // of the time before
		testza.AssertNoError(t, rt.Command("", "fs"))
		waitFor(t, 30*time.Second, "fs probe", func() bool { _, ok := st.Get("fs"); return ok })
		raw, _ := st.Get("fs")
		var res map[string]string
		testza.AssertNoError(t, json.Unmarshal([]byte(raw), &res))
		return res
	}
	testza.AssertFalse(t, strings.HasPrefix(fs()["write"], "error: "))
	note := filepath.Join(plugin.DataDir(name), "note.txt")
	testza.AssertNoError(t, os.WriteFile(note, []byte("the other's"), 0o600))
	mine.Store(false)
	res := fs()
	testza.AssertTrue(t, strings.HasPrefix(res["write"], "error: "), res["write"])
	testza.AssertEqual(t, "the other's", res["readback"])
}
