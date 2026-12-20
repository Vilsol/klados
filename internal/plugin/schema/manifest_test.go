package schema

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

// TestRepoManifestsStillValidate checks that the manifest additions for
// plugin UI leave every manifest in the repository valid unchanged: the
// examples and the plugins the Go tests install.
func TestRepoManifestsStillValidate(t *testing.T) {
	root := repoRoot(t)
	var files []string
	for _, dir := range []string{"examples", filepath.Join("internal", "plugin", "testdata")} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if !d.IsDir() && d.Name() == "manifest.json" {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 6 {
		t.Fatalf("found %d manifests, want the 3 examples and the 3 installed test plugins", len(files))
	}
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		v, err := jsonschema.UnmarshalJSON(bytes.NewReader(readFile(t, f)))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		for _, vi := range validate(t, ManifestName, v) {
			t.Errorf("%s: %s", rel, vi)
		}
	}
}

func TestManifestPluginUIAdditions(t *testing.T) {
	valid := `{"schemaVersion": 1, "name": "flux-ui", "version": "0.3.0", "displayName": "Flux UI", "minHostVersion": "0.1.0",
	  "permissions": {"metrics": true, "resources": [{"group": "kustomize.toolkit.fluxcd.io", "version": "v1", "resource": "kustomizations", "verbs": ["get", "patch"]}]},
	  "extensions": {"ui": ["ui/", "extra/tab.yaml"], "data": [{"name": "clusterHealth", "timeout": "250ms", "dependsOn": "none", "refresh": "30s"}, {"name": "status", "dependsOn": "object"}]}}`
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(valid))
	if err != nil {
		t.Fatal(err)
	}
	for _, vi := range validate(t, ManifestName, v) {
		t.Error(vi)
	}
	bad := map[string]string{
		"/extensions/ui":               `{"ui": []}`,
		"/extensions/data/0/name":      `{"data": [{"name": "cluster-health"}]}`,
		"/extensions/data/0/timeout":   `{"data": [{"name": "f", "timeout": "fast"}]}`,
		"/extensions/data/0/dependsOn": `{"data": [{"name": "f", "dependsOn": "target"}]}`,
		"/extensions/data/0":           `{"data": [{"name": "f", "cache": true}]}`,
	}
	for path, ext := range bad {
		doc := `{"schemaVersion": 1, "name": "p", "version": "1", "displayName": "P", "minHostVersion": "0.1.0", "extensions": ` + ext + `}`
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(doc))
		if err != nil {
			t.Fatal(err)
		}
		vs := validate(t, ManifestName, v)
		var found bool
		for _, vi := range vs {
			found = found || vi.Path == path
		}
		if !found {
			t.Errorf("%s: want a violation there, got %v", ext, vs)
		}
	}
}
