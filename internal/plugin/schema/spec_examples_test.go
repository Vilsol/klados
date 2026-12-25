package schema

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

// fence is one fenced code block of the spec, named by the section it is in
// and its position there: "4.3.1#1".
type fence struct {
	Name string
	Lang string
	Line int
	Body []byte
}

var headingNumber = regexp.MustCompile(`^#{2,4} ([0-9]+(\.[0-9]+)*)\.? `)

func specFences(t *testing.T) []fence {
	t.Helper()
	src := readFile(t, filepath.Join(repoRoot(t), "docs", "PLUGIN_UI.md"))
	var out []fence
	section, n := "", 0
	var cur *fence
	sc := bufio.NewScanner(bytes.NewReader(src))
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		switch {
		case cur != nil && text == "```":
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.Body = append(cur.Body, text+"\n"...)
		case strings.HasPrefix(text, "```"):
			n++
			cur = &fence{Name: fmt.Sprintf("%s#%d", section, n), Lang: strings.TrimPrefix(text, "```"), Line: line + 1}
		default:
			if m := headingNumber.FindStringSubmatch(text); m != nil {
				section, n = m[1], 0
			}
		}
	}
	return out
}

// How each YAML example of the spec is checked. A new example must be
// listed here, so the spec cannot gain an example the schema never sees.
var specExampleKinds = map[string]string{
	"3.4.1#1":  "templateBody",
	"3.4.2#1":  "templateBody",
	"3.4.3#1":  "templateBody",
	"3.9#1":    "fragment",
	"4.3.1#1":  "fieldItems",
	"4.3.2#1":  "values",
	"4.3.3#1":  "values",
	"4.3.4#1":  "values",
	"4.3.6#1":  "values",
	"4.3.8#1":  "fieldItems",
	"4.3.9#1":  "values",
	"4.3.10#1": "values",
	"4.3.12#1": "values",
	"4.4.1#1":  "blocks",
	"4.4.3#1":  "blocks",
	"4.4.5#1":  "blocks",
	"4.4.6#1":  "blocks",
	"4.4.8#1":  "blocks",
	"4.5.6#1":  "blocks",
	"4.6.1#1":  "templateBody",
	"4.6.3#1":  "blocks",
	"4.6.6#1":  "blocks",
	"4.7.3#1":  "blocks",
	"4.4.9#1":  "templateBody",
	"4.7.5#1":  "blocks",
	"4.8.3#1":  "templateBody",
	"4.19#1":   "templateBody",
	"4.10.2#1": "actions",
	"4.10.7#1": "actions",
	"4.10.8#1": "blocks",
	"5.4#1":    "blocks",
	"13.2#1":   "template",
	"13.3#1":   "template",
	"13.4#1":   "template",
}

// TestSpecYAMLExamplesValidate keeps docs/PLUGIN_UI.md and ui.v1.json in
// step: every YAML example of the spec is valid against the schema.
func TestSpecYAMLExamplesValidate(t *testing.T) {
	seen := map[string]bool{}
	count := 0
	for _, f := range specFences(t) {
		if f.Lang != "yaml" {
			continue
		}
		count++
		kind, ok := specExampleKinds[f.Name]
		if !ok {
			t.Errorf("docs/PLUGIN_UI.md:%d: YAML example %s is not listed in specExampleKinds", f.Line, f.Name)
			continue
		}
		seen[f.Name] = true
		t.Run(f.Name, func(t *testing.T) {
			for _, v := range checkExample(t, kind, fromYAML(t, f.Body)) {
				t.Errorf("docs/PLUGIN_UI.md:%d (%s): %s", f.Line, kind, v)
			}
		})
	}
	for name := range specExampleKinds {
		if !seen[name] {
			t.Errorf("specExampleKinds lists %s, which the spec no longer has", name)
		}
	}
	if count != 34 {
		t.Errorf("the spec has %d YAML examples; this test was written for 34, update specExampleKinds", count)
	}
}

func checkExample(t *testing.T, kind string, v any) []violation {
	t.Helper()
	switch kind {
	case "template":
		return validate(t, UIName, v)
	case "templateBody":
		m, ok := v.(map[string]any)
		if !ok {
			return []violation{{"", "not a map"}}
		}
		for k, d := range map[string]any{"schema": "ui/1.0", "slot": "page", "id": "example"} {
			if _, ok := m[k]; !ok {
				m[k] = d
			}
		}
		return validate(t, UIName, m)
	case "fragment":
		return validate(t, UIName+"#/$defs/Fragment", v)
	case "blocks":
		return eachItem(t, v, UIName+"#/$defs/Block")
	case "actions":
		return eachItem(t, v, UIName+"#/$defs/Action")
	case "fieldItems":
		return eachItem(t, v, UIName+"#/$defs/FieldItem")
	case "values":
		var out []violation
		items, ok := v.([]any)
		if !ok {
			items = []any{v}
		}
		for i, it := range items {
			m, ok := it.(map[string]any)
			if !ok || len(m) != 1 || m["value"] == nil {
				out = append(out, violation{fmt.Sprintf("/%d", i), "expected a map with only `value`"})
				continue
			}
			for _, vi := range validate(t, UIName+"#/$defs/Value", m["value"]) {
				vi.Path = fmt.Sprintf("/%d/value%s", i, vi.Path)
				out = append(out, vi)
			}
		}
		return out
	}
	t.Fatalf("unknown kind %q", kind)
	return nil
}

func eachItem(t *testing.T, v any, loc string) []violation {
	t.Helper()
	items, ok := v.([]any)
	if !ok {
		return []violation{{"", "expected a list"}}
	}
	var out []violation
	for i, it := range items {
		for _, vi := range validate(t, loc, it) {
			vi.Path = fmt.Sprintf("/%d%s", i, vi.Path)
			out = append(out, vi)
		}
	}
	return out
}

// TestSpecCompletePluginValidates checks section 13: the manifest against
// manifest.v1.json, and the sidebar entry 13.4 describes in prose.
func TestSpecCompletePluginValidates(t *testing.T) {
	var manifests int
	for _, f := range specFences(t) {
		if f.Name != "13.1#1" {
			continue
		}
		manifests++
		v, err := jsonschema.UnmarshalJSON(bytes.NewReader(f.Body))
		if err != nil {
			t.Fatal(err)
		}
		for _, vi := range validate(t, ManifestName, v) {
			t.Errorf("docs/PLUGIN_UI.md:%d: %s", f.Line, vi)
		}
		var m struct {
			Extensions struct {
				UI []string `json:"ui"`
			} `json:"extensions"`
		}
		if err := json.Unmarshal(f.Body, &m); err != nil || len(m.Extensions.UI) != 1 {
			t.Errorf("13.1 manifest: want extensions.ui with one entry, got %v (%v)", m.Extensions.UI, err)
		}
	}
	if manifests != 1 {
		t.Fatalf("found %d manifests in section 13.1, want 1", manifests)
	}
	entry := []byte(`schema: ui/1.0
slot: sidebarEntry
id: overview-entry
entry: {category: GitOps, label: Flux overview, to: {page: overview}}
`)
	for _, vi := range validate(t, UIName, fromYAML(t, entry)) {
		t.Errorf("13.4 sidebar entry: %s", vi)
	}
}

// TestSpecModelExampleValidates checks the resolved model example of 3.8.
func TestSpecModelExampleValidates(t *testing.T) {
	var n int
	for _, f := range specFences(t) {
		if f.Name != "3.8#1" {
			continue
		}
		n++
		v, err := jsonschema.UnmarshalJSON(bytes.NewReader(f.Body))
		if err != nil {
			t.Fatal(err)
		}
		for _, vi := range validate(t, UIModelName+"#/$defs/Block", v) {
			t.Errorf("docs/PLUGIN_UI.md:%d: %s", f.Line, vi)
		}
	}
	if n != 1 {
		t.Fatalf("found %d model examples in section 3.8, want 1", n)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
