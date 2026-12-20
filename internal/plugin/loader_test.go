package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
