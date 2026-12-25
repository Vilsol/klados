package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func makeLoader(t *testing.T) (*Loader, string) {
	t.Helper()
	dir := t.TempDir()
	loader, err := NewLoader(dir)
	testza.AssertNoError(t, err)
	return loader, dir
}

func writeManifest(t *testing.T, dir, name string, manifest map[string]any) string {
	t.Helper()
	pluginDir := filepath.Join(dir, name)
	testza.AssertNoError(t, os.MkdirAll(pluginDir, 0o755))
	data, _ := json.Marshal(manifest)
	p := filepath.Join(pluginDir, "manifest.json")
	testza.AssertNoError(t, os.WriteFile(p, data, 0o644))
	return pluginDir
}

func validManifest() map[string]any {
	return map[string]any{
		"schemaVersion":  1,
		"name":           "test-plugin",
		"version":        "1.0.0",
		"displayName":    "Test Plugin",
		"minHostVersion": "1.0.0",
	}
}

func TestLoaderEmptyDir(t *testing.T) {
	loader, _ := makeLoader(t)
	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 0)
}

func TestLoaderSkipsStagingDirs(t *testing.T) {
	loader, dir := makeLoader(t)
	writeManifest(t, dir, ".install-123", validManifest())

	plugins, errs := loader.Load()
	testza.AssertLen(t, errs, 0)
	testza.AssertLen(t, plugins, 0)
}

func TestLoaderNonExistentDir(t *testing.T) {
	loader, err := NewLoader("/tmp/klados-nonexistent-plugins-dir-xyz")
	testza.AssertNoError(t, err)
	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 0)
}

func TestLoaderValidManifest(t *testing.T) {
	loader, dir := makeLoader(t)
	writeManifest(t, dir, "myplugin", validManifest())

	plugins, errs := loader.Load()
	testza.AssertLen(t, errs, 0)
	testza.AssertLen(t, plugins, 1)
	testza.AssertEqual(t, "test-plugin", plugins[0].Manifest.Name)
	testza.AssertEqual(t, "1.0.0", plugins[0].Manifest.Version)
}

func TestLoaderMissingRequiredField(t *testing.T) {
	loader, dir := makeLoader(t)
	m := validManifest()
	delete(m, "name")
	writeManifest(t, dir, "myplugin", m)

	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 1)
	testza.AssertEqual(t, "plugin myplugin: invalid manifest.json: at /: missing property 'name'; update the plugin or fix its manifest, then reload it", errs[0].Error())
	var le *LoadError
	testza.AssertTrue(t, errors.As(errs[0], &le))
	testza.AssertEqual(t, filepath.Join(dir, "myplugin"), le.Dir)
}

// What a manifest declares a permission for is a kind: a slash would make it a
// path of the API, or a subresource, which no permission covers.
func TestLoaderRefusesWhatIsNoKind(t *testing.T) {
	loader, dir := makeLoader(t)
	for i, p := range [][3]string{
		{"", "v1", "namespaces/default/secrets"}, {"", "v1", "pods/exec"}, {"", "v1", "Secrets"}, {"", "v1", ""}, {"x/../../api", "v1", "secrets"},
		{"", "v1/../v1", "secrets"}, {"", "", "secrets"}, {".", "v1", "secrets"}, {"Apps", "v1", "deployments"}, {"apps", "v1", "*"},
	} {
		m := validManifest()
		m["permissions"] = map[string]any{"resources": []any{map[string]any{"group": p[0], "version": p[1], "resource": p[2], "verbs": []any{"get"}}}}
		writeManifest(t, dir, "myplugin", m)
		plugins, errs := loader.Load()
		testza.AssertLen(t, plugins, 0, i, p)
		testza.AssertLen(t, errs, 1, i, p)
	}
	m := validManifest()
	m["permissions"] = map[string]any{"resources": []any{
		map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"get"}},
		map[string]any{"group": "rbac.authorization.k8s.io", "version": "v1beta1", "resource": "clusterrolebindings", "verbs": []any{"get"}},
	}}
	writeManifest(t, dir, "myplugin", m)
	_, errs := loader.Load()
	testza.AssertLen(t, errs, 0)
}

func TestLoaderWrongSchemaVersion(t *testing.T) {
	loader, dir := makeLoader(t)
	m := validManifest()
	m["schemaVersion"] = 2
	writeManifest(t, dir, "myplugin", m)

	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 1)
}

func TestLoaderMinHostVersionTooNew(t *testing.T) {
	loader, dir := makeLoader(t)
	m := validManifest()
	m["minHostVersion"] = "99.0.0"
	writeManifest(t, dir, "myplugin", m)

	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 1)
	testza.AssertContains(t, errs[0].Error(), "requires host")
}

func TestLoaderMissingDescriptorFile(t *testing.T) {
	loader, dir := makeLoader(t)
	m := validManifest()
	m["extensions"] = map[string]any{
		"descriptors": []string{"descriptors/missing.yaml"},
	}
	writeManifest(t, dir, "myplugin", m)

	plugins, errs := loader.Load()
	testza.AssertLen(t, plugins, 0)
	testza.AssertLen(t, errs, 1)
	testza.AssertContains(t, errs[0].Error(), "loading descriptor")
}

func TestLoaderDescriptorLoaded(t *testing.T) {
	loader, dir := makeLoader(t)
	pluginDir := filepath.Join(dir, "myplugin")
	_ = os.MkdirAll(filepath.Join(pluginDir, "descriptors"), 0o755)
	_ = os.WriteFile(filepath.Join(pluginDir, "manifest.json"), func() []byte {
		m := validManifest()
		m["extensions"] = map[string]any{
			"descriptors": []string{"descriptors/cert.yaml"},
		}
		b, _ := json.Marshal(m)
		return b
	}(), 0o644)
	_ = os.WriteFile(filepath.Join(pluginDir, "descriptors", "cert.yaml"), []byte(`
group: cert-manager.io
version: v1
resource: certificates
kind: Certificate
columns:
  - name: Name
    expr: "metadata.name"
    renderType: text
`), 0o644)

	plugins, errs := loader.Load()
	testza.AssertLen(t, errs, 0)
	testza.AssertLen(t, plugins, 1)
	testza.AssertLen(t, plugins[0].Descriptors, 1)
	testza.AssertEqual(t, "cert-manager.io", plugins[0].Descriptors[0].Group)
}

func TestLoaderPartialFailure(t *testing.T) {
	loader, dir := makeLoader(t)
	writeManifest(t, dir, "good-plugin", validManifest())
	bad := validManifest()
	bad["minHostVersion"] = "99.0.0"
	writeManifest(t, dir, "bad-plugin", bad)

	plugins, errs := loader.Load()
	testza.AssertLen(t, errs, 1)
	testza.AssertLen(t, plugins, 1)
	testza.AssertEqual(t, "test-plugin", plugins[0].Manifest.Name)
}

// A manifest that uses the plugin UI keys loads and registers like any
// other: nothing reads extensions.ui or extensions.data yet, so the
// templates stay inactive and contribute no slot.
func TestLoaderAcceptsPluginUIManifest(t *testing.T) {
	loader, dir := makeLoader(t)
	m := validManifest()
	m["permissions"] = map[string]any{
		"metrics": true,
		"resources": []any{map[string]any{
			"group": "kustomize.toolkit.fluxcd.io", "version": "v1", "resource": "kustomizations",
			"verbs": []any{"list", "watch", "get", "patch"},
		}},
	}
	m["extensions"] = map[string]any{
		"ui":   []any{"ui/"},
		"data": []any{map[string]any{"name": "clusterHealth", "timeout": "250ms", "dependsOn": "none", "refresh": "30s"}},
	}
	pluginDir := writeManifest(t, dir, "flux-ui", m)
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(pluginDir, "ui"), 0o755))
	tab := "schema: ui/1.0\nslot: detailTab\nid: status\ngvr: kustomize.toolkit.fluxcd.io.v1.kustomizations\nblocks: [{events: {}}]\n"
	testza.AssertNoError(t, os.WriteFile(filepath.Join(pluginDir, "ui", "tab.yaml"), []byte(tab), 0o644))

	p, err := loader.LoadPlugin(pluginDir)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"ui/"}, p.Manifest.Extensions.Ui)
	testza.AssertLen(t, p.Manifest.Extensions.Data, 1)
	testza.AssertTrue(t, *p.Manifest.Permissions.Metrics)

	reg := NewRegistry(context.Background())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	testza.AssertEqual(t, StatusActive, p.Status)
	testza.AssertLen(t, reg.GetDetailTabs(), 0)
	testza.AssertLen(t, reg.GetSidebarEntries(), 0)
}

// Checking the types of an expression takes time in the square of its
// length, and the Projector compiles list columns while other lists wait.
func TestColumnsThatTakeLongToCompileAreRefused(t *testing.T) {
	loader, dir := makeLoader(t)
	load := func(name string, exprs ...string) error {
		m := validManifest()
		m["name"] = name
		var cols []any
		for i, e := range exprs {
			cols = append(cols, map[string]any{"gvr": "core.v1.pods", "id": fmt.Sprintf("c%d", i), "label": "C", "component": "C", "expr": e})
		}
		m["extensions"] = map[string]any{"listColumns": cols}
		_, err := loader.LoadPlugin(writeManifest(t, dir, name, m))
		return err
	}
	comparisons := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat("spec.a == 'x',", n), ",") + "].size()"
	}
	testza.AssertNoError(t, load("honest", slices.Repeat([]string{"has(spec.a) && spec.a == 'x' ? 'yes' : 'no'"}, 200)...))
	testza.AssertNoError(t, load("long", comparisons(2_000)))
	err := load("hostile", slices.Repeat([]string{comparisons(2_000)}, 20)...)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "too long to compile")
}

// A plugin's files are those of its folder, whatever its manifest names.
func TestLoaderRefusesFilesElsewhere(t *testing.T) {
	for field, ext := range map[string]map[string]any{
		"descriptors": {"descriptors": []any{"../elsewhere.yaml"}},
		"enrichers":   {"enrichers": map[string]any{"wasm": "../elsewhere.wasm", "gvrs": []any{"core.v1.pods"}}},
	} {
		t.Run(field, func(t *testing.T) {
			loader, dir := makeLoader(t)
			testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "elsewhere.yaml"), []byte("{}"), 0o644))
			m := validManifest()
			m["extensions"] = ext
			writeManifest(t, dir, "myplugin", m)
			_, errs := loader.Load()
			testza.AssertLen(t, errs, 1)
			testza.AssertContains(t, errs[0].Error(), "is not in the plugin's folder")
		})
	}
}

// A descriptor for several kinds is one for each; an older klados, which would pass
// over kinds, is kept from it by what the manifest asks for.
func TestLoaderDescriptorOfSeveralKinds(t *testing.T) {
	loader, dir := makeLoader(t)
	load := func(host, body string) (*LoadedPlugin, error) {
		m := validManifest()
		m["minHostVersion"] = host
		m["extensions"] = map[string]any{"descriptors": []string{"d.yaml"}}
		at := writeManifest(t, dir, "several", m)
		testza.AssertNoError(t, os.WriteFile(filepath.Join(at, "d.yaml"), []byte(body), 0o600))
		return loader.LoadPlugin(at)
	}
	const rest = "\ncolumns: [{name: Age, expr: metadata.creationTimestamp, renderType: age}]\nactions: [{name: restart}, {name: nope}]\nwithout: [conditions]\n"
	const two = "kinds: [example.com.v1.widgets, core.v1.pods]"
	p, err := load(descriptorKinds, two+rest)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, p.Descriptors, 2)
	testza.AssertEqual(t, []string{"example.com.v1.widgets", "core.v1.pods"}, []string{p.Descriptors[0].GVR(), p.Descriptors[1].GVR()})
	kinds := newDescReg(t)
	testza.AssertNoError(t, NewRegistry(context.Background()).Register(p, kinds))
	for _, d := range p.Descriptors {
		testza.AssertEqual(t, "test-plugin", d.Plugin)
		testza.AssertLen(t, d.Actions, 1)
		testza.AssertEqual(t, []string{"conditions"}, d.Without)
	}

	for body, says := range map[string]string{
		two + "\ngroup: example.com":          "it has kinds, and group, version, resource or kind besides",
		"kinds: []":                           "kinds takes 1 to 16 kinds",
		"kinds: [pods]":                       `"pods" is no kind`,
		"kinds: [core.v1.pods, core.v1.pods]": "stands there twice",
	} {
		_, err := load(descriptorKinds, body+rest)
		testza.AssertContains(t, fmt.Sprint(err), says)
	}
	_, err = load("2.3.0", two+rest)
	testza.AssertContains(t, fmt.Sprint(err), `kinds needs klados 2.4.0 or later: write "minHostVersion": "2.4.0"`)
}
