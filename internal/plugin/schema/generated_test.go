package schema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/plugin/ui/types"
)

// fragment tells a fragment's file from a template's.
func fragment(file string) bool { return filepath.Base(filepath.Dir(file)) == "fragments" }

// TestGeneratedTypesDecode checks that the generated Go types accept what
// the schemas accept: every conformance template and complete spec
// template decodes into types.UiV1Json, and the model examples into the
// model types.
func TestGeneratedTypesDecode(t *testing.T) {
	var docs [][]byte
	dir := filepath.Join(repoRoot(t), "testdata", "ui-conformance", "templates")
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".yaml") && !fragment(p) {
			docs = append(docs, readFile(t, p))
		}
		return err
	})
	for _, f := range specFences(t) {
		if specExampleKinds[f.Name] == "template" {
			docs = append(docs, f.Body)
		}
	}
	if len(docs) < 13 {
		t.Fatalf("found %d templates, there were 13", len(docs))
	}
	for _, d := range docs {
		js, err := k8syaml.YAMLToJSON(d)
		if err != nil {
			t.Fatal(err)
		}
		var tmpl types.UiV1Json
		if err := json.Unmarshal(js, &tmpl); err != nil {
			t.Errorf("%s: %v", strings.SplitN(string(d), "\n", 2)[0], err)
		}
	}

	var root model.UiModelV1Json
	ex := defs(t, UIModel)
	var s struct {
		Examples []json.RawMessage `json:"examples"`
	}
	if err := json.Unmarshal(UIModel, &s); err != nil || len(s.Examples) == 0 {
		t.Fatalf("model root examples: %v", err)
	}
	if err := json.Unmarshal(s.Examples[0], &root); err != nil {
		t.Errorf("model root example: %v", err)
	}
	for name, target := range map[string]any{"BlockTable": &model.BlockTable{}, "Action": &model.Action{}, "Input": &model.Input{}, "ValueTime": &model.ValueTime{}} {
		b, _ := json.Marshal(ex[name]["examples"].([]any)[0])
		if err := json.Unmarshal(b, target); err != nil {
			t.Errorf("model %s example: %v", name, err)
		}
	}
	for _, f := range specFences(t) {
		if f.Name == "3.8#1" {
			var b model.BlockFields
			if err := json.Unmarshal(f.Body, &b); err != nil {
				t.Errorf("3.8 model example: %v", err)
			}
		}
	}
}
