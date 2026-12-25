package plugin

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/types"
)

func manifestOf(t *testing.T, js string) *types.ManifestV1Json {
	t.Helper()
	var m types.ManifestV1Json
	testza.AssertNoError(t, json.Unmarshal([]byte(`{"schemaVersion":1,"name":"cm","version":"1.0.0","displayName":"CM","minHostVersion":"1.0.0",`+js+`}`), &m))
	return &m
}

func TestPermissionKeys(t *testing.T) {
	m := manifestOf(t, `"permissions":{"exec":true,"logs":false,"storage":true,"backgroundWrites":true,"wasi":{"network":true,"env":false},
"resources":[{"group":"","version":"v1","resource":"pods","verbs":["list","get","get"]},{"group":"apps","version":"v1","resource":"deployments","verbs":["patch"]}]}`)
	testza.AssertEqual(t, []string{"apps.v1.deployments:patch", "backgroundWrites", "core.v1.pods:get", "core.v1.pods:list", "exec", "storage", "wasi.network"}, PermissionKeys(m.Permissions))
	testza.AssertEqual(t, []string{}, PermissionKeys(nil))
}

// Whatever a manifest can ask for is asked for: a field that PermissionKeys does
// not know would be granted without a word.
func TestPermissionKeys_KnowEveryPermission(t *testing.T) {
	var all map[string]any
	data, err := json.Marshal(types.Permissions{BackgroundWrites: new(true), Events: new(true), Exec: new(true), Logs: new(true), Metrics: new(true), Storage: new(true),
		Wasi: &types.WasiPermissions{Clock: new(true), Env: new(true), Filesystem: new(true), Network: new(true)}})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, &all))
	schema := map[string]any{}
	raw, err := os.ReadFile(filepath.Join("schema", "manifest.v1.json"))
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(raw, &schema))
	defs := schema["$defs"].(map[string]any)
	fields := func(def string) map[string]any { return defs[def].(map[string]any)["properties"].(map[string]any) }
	want := 0
	for name := range fields("Permissions") {
		if name != "resources" && name != "wasi" {
			want++
			testza.AssertEqual(t, true, all[name], name)
		}
	}
	var p types.Permissions
	testza.AssertNoError(t, json.Unmarshal(data, &p))
	keys := PermissionKeys(&p)
	testza.AssertEqual(t, want+len(fields("WasiPermissions")), len(keys))
	for _, g := range Grants(&LoadedPlugin{Manifest: manifestOf(t, `"permissions":{}`)}, keys, nil) {
		testza.AssertFalse(t, strings.Contains(g.Text, "does not know"), g.Text)
	}
}

func TestGrants(t *testing.T) {
	const ask = `"permissions":{"logs":true,"storage":true,"resources":[
{"group":"","version":"v1","resource":"nodes","verbs":["get","list","patch"]},
{"group":"","version":"v1","resource":"pods","verbs":["get","delete","create","update"]},
{"group":"rbac.authorization.k8s.io","version":"v1","resource":"clusterrolebindings","verbs":["create"]}]}`
	dir := t.TempDir()
	m := manifestOf(t, ask+`,"extensions":{"ui":["ui/"]}`)
	data, err := json.Marshal(m)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "a.yaml"), []byte(`schema: ui/1.0
slot: objectAction
id: a
gvr: core.v1.nodes
action: {label: Cordon, patch: {body: "{'spec': {'unschedulable': true}}"}}
`), 0o600))
	l, err := NewLoader(t.TempDir())
	testza.AssertNoError(t, err)
	p, err := l.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	type grant struct{ text, uses, unused string }
	var got []grant
	for _, g := range Grants(p, PermissionKeys(m.Permissions), nil) {
		got = append(got, grant{g.Text, strings.Join(g.Uses, "; "), strings.Join(g.Unused, " ")})
	}
	testza.AssertEqual(t, []grant{
		{"Creates clusterrolebindings (rbac.authorization.k8s.io): it can give anyone the rights that you have", "", "rbac.authorization.k8s.io.v1.clusterrolebindings:create"},
		{"Changes nodes, which belong to the whole cluster", "its panels change spec.unschedulable", ""},
		{"Creates, changes and deletes pods", "", "core.v1.pods:create core.v1.pods:update core.v1.pods:delete"},
		{"Reads the logs of every container", "", "logs"},
		{"Keeps data on this computer, in a storage of its own", "", "storage"},
		{"Reads nodes", "", "core.v1.nodes:get core.v1.nodes:list"},
		{"Reads pods", "", "core.v1.pods:get"},
	}, got)

	// A program decides by itself what it uses.
	p.Manifest.Extensions.Enrichers = &types.EnricherConfig{Wasm: "p.wasm"}
	for _, g := range Grants(p, PermissionKeys(m.Permissions), nil) {
		testza.AssertEqual(t, 0, len(g.Unused), g.Text)
		testza.AssertEqual(t, strings.Contains(g.Text, "hanges"), strings.Contains(strings.Join(g.Uses, "; "), "its program decides which fields"), g.Text)
	}
}

// The consents are out of reach of all that writes for a plugin.
func TestConsentsAreOutOfReachOfAPlugin(t *testing.T) {
	base := t.TempDir()
	config := filepath.Join(base, "config", "klados")
	consents := NewConsents(config)
	testza.AssertNoError(t, consents.Update(func(all map[string]Consent) { all["cm"] = Consent{Dir: "cm"} }))
	before, err := os.ReadFile(filepath.Join(config, "plugins.json"))
	testza.AssertNoError(t, err)
	plugins := filepath.Join(base, "data", "klados", "plugins")
	evil := `{"plugins":{"cm":{"dir":"cm","permissions":["exec"]}}}`
	up := strings.Repeat("../", 6) + "config/klados/plugins.json"

	// By its files: the paths in an archive, its name, its links.
	manifest := `{"schemaVersion":1,"name":%q,"version":"1.0.0","displayName":"CM","minHostVersion":"1.0.0"}`
	for _, name := range []string{"cm", "../../../config/klados", "..", "cm/../../../../config/klados"} {
		src := t.TempDir()
		testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "manifest.json"), []byte(strings.Replace(manifest, "%q", `"`+name+`"`, 1)), 0o600))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "plugins.json"), []byte(evil), 0o600))
		staged, err := Stage(plugins, func(into string) error { _, err := CopyPluginDir(src, into); return err })
		testza.AssertEqual(t, name == "cm", err == nil, name)
		if err == nil {
			testza.AssertNoError(t, staged.Install(filepath.Join(plugins, "cm")))
		}
	}
	src := t.TempDir()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(src, "manifest.json"), []byte(strings.Replace(manifest, "%q", `"cm"`, 1)), 0o600))
	testza.AssertNoError(t, os.Symlink(filepath.Join(config, "plugins.json"), filepath.Join(src, "storage.json")))
	testza.AssertNoError(t, os.Symlink(filepath.Join(config, "plugins.json"), filepath.Join(src, "x")))
	_, err = Stage(plugins, func(into string) error { _, err := CopyPluginDir(src, into); return err })
	testza.AssertNotNil(t, err)

	// By its files at /data.
	data := filepath.Join(base, "data", "klados", "plugin-data", "cm")
	testza.AssertNoError(t, os.MkdirAll(data, 0o750))
	guest := dataMount(data, false, nil)
	_, errno := guest.OpenFile(up, 0o1|0o100, fs.FileMode(0o600))
	testza.AssertNotEqual(t, 0, int(errno))
	testza.AssertNotEqual(t, 0, int(guest.Symlink(up, "link")))
	testza.AssertNotEqual(t, 0, int(guest.Rename("a", up)))

	after, err := os.ReadFile(filepath.Join(config, "plugins.json"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after))
}

func TestComponentsDigest(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
		d, err := ComponentsDigest(dir)
		testza.AssertNoError(t, err)
		return d
	}
	first := write("ui/a.js", "1")
	testza.AssertEqual(t, first, write("storage.json", "{}"))
	testza.AssertEqual(t, first, write("ui/a.yaml", "x"))
	testza.AssertEqual(t, first, write("node_modules/x.js", "x"))
	testza.AssertNotEqual(t, first, write("ui/chunks/B.MJS", "x"))
	testza.AssertNoError(t, os.Symlink("/etc/passwd", filepath.Join(dir, "ui", "l.js")))
	_, err := ComponentsDigest(dir)
	testza.AssertNotNil(t, err)
}

func TestRepository(t *testing.T) {
	for ref, want := range map[string]string{
		"oci://ghcr.io/a/b:v1":           "ghcr.io/a/b",
		"oci://localhost:5000/a/b":       "localhost:5000/a/b",
		"oci://localhost:5000/a/b:v1":    "localhost:5000/a/b",
		"oci://ghcr.io/a/b:v1@sha256:ab": "ghcr.io/a/b",
	} {
		testza.AssertEqual(t, want, Repository(ref))
	}
}

// The names of fields are the plugin's, so they do not fill klados' question.
func TestGrants_FewFields(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o700))
	m := `{"schemaVersion": 1, "name": "cm", "version": "1.0.0", "displayName": "CM", "minHostVersion": "0.1.0", "permissions": {"resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["get", "patch"]}]}, "extensions": {"ui": ["ui/"]}}`
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(m), 0o600))
	tab := "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: core.v1.pods\nlabel: T\nblocks:\n  - actions: [{id: a, label: A, patch: {body: \"{'data': {'" + strings.Repeat("a", 3000) + "': 'b'}}\"}}]\n"
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "t.yaml"), []byte(tab), 0o600))
	l, err := NewLoader(t.TempDir())
	testza.AssertNoError(t, err)
	p, err := l.LoadPlugin(dir)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, len(p.UI.Problems), p.UI.Problems)
	grants := Grants(p, PermissionKeys(p.Manifest.Permissions), nil)
	testza.AssertEqual(t, []string{"its panels change any field"}, grants[0].Uses)
}
