package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// writeConfig makes content the config file and returns a check that the
// directory holds that file, unchanged, and nothing else.
func writeConfig(t *testing.T, content string) (unchanged func()) {
	t.Helper()
	p, err := configPath()
	testza.AssertNoError(t, err)
	dir := filepath.Dir(p)
	testza.AssertNoError(t, os.RemoveAll(dir))
	testza.AssertNoError(t, os.MkdirAll(dir, 0o700))
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	return func() {
		t.Helper()
		got, err := os.ReadFile(p)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, content, string(got))
		entries, err := os.ReadDir(dir)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, entries, 1, "no backup, no file set aside")
	}
}

func TestLoadDetached_ChangesStayInTheProcess(t *testing.T) {
	unchanged := writeConfig(t, `{"schemaVersion":1,"theme":"dark","unknown":1}`)
	cfg, err := LoadDetached()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "dark", cfg.Theme)

	events := 0
	cfg.SetEmit(func(string, any) { events++ })
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Theme = "light" }))
	testza.AssertNoError(t, cfg.Save())
	testza.AssertEqual(t, "light", cfg.Theme)
	testza.AssertEqual(t, 2, events)
	unchanged()
}

// A file from before context ids migrates in memory: no rewrite, no backup.
func TestLoadDetached_MigratesInMemory(t *testing.T) {
	unchanged := writeConfig(t, `{"theme":"dark","clusters":{"prod":{"readOnly":true}}}`)
	cfg, err := LoadDetached()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"prod": "k0123456789"}, nil))
	testza.AssertTrue(t, cfg.ResolveForCluster("k0123456789").ReadOnly)
	testza.AssertNoError(t, cfg.Park(nil, nil))
	unchanged()
}

func TestLoadDetached_LeavesACorruptFileToItsOwner(t *testing.T) {
	unchanged := writeConfig(t, `{"theme":`)
	cfg, err := LoadDetached()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, DefaultConfig().Theme, cfg.Theme)
	unchanged()
}
