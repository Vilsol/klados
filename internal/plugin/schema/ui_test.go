package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func defs(t *testing.T, doc []byte) map[string]map[string]any {
	t.Helper()
	var s struct {
		Defs map[string]map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(doc, &s); err != nil {
		t.Fatal(err)
	}
	return s.Defs
}

// The 1.0 vocabulary of section 4: value types, blocks, inputs and actions
// are the $defs named Value*, Block*, Input* and Action* that carry
// x-element. The (1.1) elements are absent (section 9.2).
var elementCounts = map[string]int{"Value": 17, "Block": 33, "Input": 15, "Action": 13}

func TestUIElementsAreDocumented(t *testing.T) {
	counts := map[string]int{}
	for _, name := range sortedKeys(defs(t, UI)) {
		d := defs(t, UI)[name]
		elem, _ := d["x-element"].(string)
		if elem == "" {
			continue
		}
		var prefix string
		for p := range elementCounts {
			if strings.HasPrefix(name, p) {
				prefix = p
			}
		}
		if prefix == "" {
			t.Errorf("%s: x-element on a def that is not Value*, Block*, Input* or Action*", name)
			continue
		}
		counts[prefix]++
		if s, _ := d["description"].(string); len(s) < 10 {
			t.Errorf("%s (%s): needs a description", name, elem)
		}
		if since := d["x-since"]; since != "1.0" && since != "1.1" {
			t.Errorf("%s (%s): x-since is %v, want 1.0 or 1.1", name, elem, since)
		}
		if ex, _ := d["examples"].([]any); len(ex) == 0 {
			t.Errorf("%s (%s): needs at least one example", name, elem)
		}
		props, _ := d["properties"].(map[string]any)
		for p, ps := range props {
			m, _ := ps.(map[string]any)
			if s, _ := m["description"].(string); s == "" {
				t.Errorf("%s.%s: needs a description", name, p)
			}
		}
	}
	testza.AssertEqual(t, elementCounts, counts)
}

// TestUIDefExamplesValidate checks that every example in the schema is
// valid against the def that carries it.
func TestUIDefExamplesValidate(t *testing.T) {
	for _, doc := range []struct {
		name string
		src  []byte
	}{{UIName, UI}, {UIModelName, UIModel}} {
		ds := defs(t, doc.src)
		for _, name := range sortedKeys(ds) {
			ex, _ := ds[name]["examples"].([]any)
			for i, e := range ex {
				for _, v := range validate(t, doc.name+"#/$defs/"+name, e) {
					t.Errorf("%s $defs/%s examples[%d]: %s", doc.name, name, i, v)
				}
			}
		}
	}
}

// TestExpressionMarkers checks the markers the loader finds expressions by:
// x-cel (one CEL expression; the value is its result type) and x-text
// (prose with ${expr}) sit only on string schemas.
func TestExpressionMarkers(t *testing.T) {
	var doc any
	testza.AssertNoError(t, json.Unmarshal(UI, &doc))
	celTypes := regexp.MustCompile(`^(any|bool|string|int|number|timestamp|duration|quantity|list|map|ref)$`)
	var cel, text int
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch n := v.(type) {
		case map[string]any:
			if c, ok := n["x-cel"]; ok {
				cel++
				if n["type"] != "string" || !celTypes.MatchString(fmt.Sprint(c)) {
					t.Errorf("%s: x-cel %v on a non-string or with an unknown type", path, c)
				}
			}
			if _, ok := n["x-text"]; ok {
				text++
				if n["type"] != "string" {
					t.Errorf("%s: x-text on a non-string", path)
				}
			}
			for k, c := range n {
				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s/%d", path, i), c)
			}
		}
	}
	walk("", doc)
	if cel < 10 || text < 1 {
		t.Errorf("found %d x-cel and %d x-text markers; the schema should mark its expressions", cel, text)
	}
}

// TestConformanceTemplatesValidate checks the templates: the experiment's ten,
// ported to ui/1.0, and those since.
func TestConformanceTemplatesValidate(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "testdata", "ui-conformance", "templates")
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".yaml") {
			files = append(files, p)
		}
		return err
	})
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, len(files) >= 10, "the experiment had ten templates, found %d", len(files))
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f)
		t.Run(rel, func(t *testing.T) {
			name := UIName
			if fragment(f) {
				name += "#/$defs/Fragment"
			}
			for _, v := range validate(t, name, fromYAML(t, readFile(t, f))) {
				t.Error(v)
			}
		})
	}
}

// TestSchemaCopiesMatch keeps the embedded copies equal to schemas/.
func TestSchemaCopiesMatch(t *testing.T) {
	for name, embedded := range map[string][]byte{ManifestName: Manifest, UIName: UI, UIModelName: UIModel} {
		src := readFile(t, filepath.Join(repoRoot(t), "schemas", name))
		if !bytes.Equal(src, embedded) {
			t.Errorf("internal/plugin/schema/%s differs from schemas/%s; run mise run generate:plugin-types", name, name)
		}
	}
}
