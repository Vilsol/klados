package cmd

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
)

func TestPluginInstall_NoArgs(t *testing.T) {
	root := newTestPluginCmd()
	root.SetArgs([]string{"plugin", "install"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected error with no args, got nil")
	}
}

func TestPluginInstall_NonExistentPath(t *testing.T) {
	root := newTestPluginCmd()
	root.SetArgs([]string{"plugin", "install", "/nonexistent/path/that/does/not/exist"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for non-existent path, got nil")
	}
}

func TestPluginInstall_UnrecognisedFormat(t *testing.T) {
	// Create a real file with an unrecognised extension so stat succeeds but format check fails.
	f, err := os.CreateTemp("", "plugin-test-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })

	root := newTestPluginCmd()
	root.SetArgs([]string{"plugin", "install", f.Name()})
	err = root.Execute()
	if err == nil {
		t.Fatal("expected error for unrecognised format, got nil")
	}
	if !strings.Contains(err.Error(), "unrecognised format") {
		t.Fatalf("expected 'unrecognised format' in error, got: %s", err.Error())
	}
}

// What is said of a synthetic cluster is not to end in the user's own klados.
func TestPluginInstall_ForAFakeCluster(t *testing.T) {
	t.Cleanup(func() { fakeClusterSpec, fakeClusterState = "", ""; xdg.Reload() })
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	xdg.Reload()
	own, state := os.Getenv("XDG_DATA_HOME"), t.TempDir()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "manifest.json"), `{"schemaVersion": 1, "name": "one", "version": "0.1.0", "displayName": "One", "minHostVersion": "0.1.0"}`)
	run := func(args ...string) error {
		root := newRoot(embed.FS{})
		root.SetOut(io.Discard)
		root.SetIn(strings.NewReader("y\n"))
		root.SetArgs(append([]string{"plugin", "install", dir}, args...))
		return root.Execute()
	}
	testza.AssertContains(t, fmt.Sprint(run("--fake-cluster", "pods=1")), "--fake-cluster-state")
	fakeClusterSpec = ""
	testza.AssertNoError(t, run("--fake-cluster-state", state))
	_, err := os.Stat(filepath.Join(state, "data", "klados", "plugins", "one"))
	testza.AssertNoError(t, err)
	left, err := os.ReadDir(own)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, left, 0)
}

func install(t *testing.T, answers string, args ...string) (string, error) {
	t.Helper()
	root := newTestPluginCmd()
	cmd, _, err := root.Find([]string{"plugin", "install"})
	testza.AssertNoError(t, err)
	allow := cmd.Flags().Lookup("allow")
	testza.AssertNoError(t, allow.Value.(interface{ Replace([]string) error }).Replace(nil))
	allow.Changed = false
	var out strings.Builder
	root.SetOut(&out)
	root.SetIn(strings.NewReader(answers))
	root.SetArgs(append([]string{"plugin", "install"}, args...))
	err = root.ExecuteContext(t.Context())
	return out.String(), err
}

func pluginFolder(t *testing.T, version, verbs string) string {
	t.Helper()
	src := t.TempDir()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "manifest.json"), []byte(`{"schemaVersion":1,"name":"cm","version":"`+version+`","displayName":"C\u202eM","minHostVersion":"1.0.0",
"permissions":{"resources":[{"group":"","version":"v1","resource":"secrets","verbs":[`+verbs+`]}]},
"extensions":{"statusBar":[{"id":"s","label":"S","component":"ui/S.js"}]}}`), 0o600))
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(src, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "ui", "S.js"), []byte("1"), 0o600))
	return src
}

func TestPluginInstall_Asks(t *testing.T) {
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	version := func() string {
		data, _ := os.ReadFile(filepath.Join(xdg.DataHome, "klados", "plugins", "cm", "manifest.json"))
		var m struct{ Version string }
		_ = json.Unmarshal(data, &m)
		return m.Version
	}
	consents := plugin.NewConsents(filepath.Join(xdg.ConfigHome, "klados"))

	out, err := install(t, "", pluginFolder(t, "1.0.0", `"get"`))
	testza.AssertContains(t, err.Error(), `--allow "core.v1.secrets:get"`)
	testza.AssertContains(t, out, "! Reads secrets, with the passwords and keys in them  (core.v1.secrets:get)")
	testza.AssertFalse(t, strings.Contains(out, "\u202e"))
	_, err = install(t, "n\n", pluginFolder(t, "1.0.0", `"get"`))
	testza.AssertNotNil(t, err)
	_, err = install(t, "y\n", pluginFolder(t, "1.0.0", `"get","delete"`), "--allow", "core.v1.secrets:get")
	testza.AssertEqual(t, "nothing was installed: --allow does not name core.v1.secrets:delete", err.Error())
	testza.AssertEqual(t, "", version())
	left, _ := filepath.Glob(filepath.Join(xdg.DataHome, "klados", "plugins", ".*"))
	testza.AssertEqual(t, 0, len(left))

	_, err = install(t, "y\nn\n", pluginFolder(t, "1.0.0", `"get"`))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "1.0.0", version())
	c, _ := consents.Get("cm")
	testza.AssertEqual(t, []string{"core.v1.secrets:get"}, c.Permissions)
	testza.AssertEqual(t, "", c.Components)

	// Nothing new is not asked about; what is new is marked.
	_, err = install(t, "", pluginFolder(t, "1.1.0", `"get"`))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "1.1.0", version())
	out, err = install(t, "", pluginFolder(t, "1.2.0", `"get","delete"`))
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, out, "! Deletes secrets [new]")
	testza.AssertEqual(t, "1.1.0", version())
	_, err = install(t, "", pluginFolder(t, "1.2.0", `"get","delete"`), "--allow", "core.v1.secrets:get,core.v1.secrets:delete,javascript")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "1.2.0", version())
	c, _ = consents.Get("cm")
	testza.AssertTrue(t, c.Components != "")
}
