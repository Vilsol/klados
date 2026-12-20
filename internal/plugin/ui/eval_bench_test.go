package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	k8syaml "sigs.k8s.io/yaml"
)

type benchCase struct {
	name string
	tm   *Template
	b    *Bindings
	d    string
}

// benchCases are the first case of every conformance template.
func benchCases(b *testing.B) []benchCase {
	var out []benchCase
	for _, name := range sortedKeys(conformanceManifests) {
		files := map[string]string{}
		ys, _ := filepath.Glob(conformanceDir(b, "templates", name, "*.yaml"))
		for _, y := range ys {
			src, _ := os.ReadFile(y)
			files["ui/"+filepath.Base(y)] = string(src)
		}
		m := manifest(b, conformanceManifests[name])
		set := Load(Input{Dir: plugin(b, files), Manifest: m, OwnKey: pluginKey(m.Name)})
		for _, tm := range set.Templates {
			dir := conformanceDir(b, "models", name, tm.ID)
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				src, err := os.ReadFile(filepath.Join(dir, e.Name(), "inputs.yaml"))
				if err != nil {
					continue
				}
				var in caseInputs
				if err := k8syaml.UnmarshalStrict(src, &in); err != nil {
					b.Fatal(err)
				}
				bind, d := caseBindings(b, tm, m.Name, m.Version, in)
				out = append(out, benchCase{name + "/" + tm.ID + "/" + e.Name(), tm, bind, d})
				break
			}
		}
	}
	return out
}

// Evaluating each conformance template once (section 14.2.1 measured 58 to
// 94 µs for a panel update including decoding the object; the object is
// decoded already here, as the panel manager holds it).
func BenchmarkEvaluateConformance(b *testing.B) {
	for _, c := range benchCases(b) {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if c.d != "" {
					EvaluateDialog(context.Background(), c.tm, c.d, c.b)
				} else {
					Evaluate(context.Background(), c.tm, c.b)
				}
			}
		})
	}
}

// The same, with the model serialised as PanelState carries it.
func BenchmarkEvaluateAndMarshalConformance(b *testing.B) {
	for _, c := range benchCases(b) {
		if !strings.Contains(c.name, "kustomization") && !strings.Contains(c.name, "certificate") {
			continue
		}
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r := Evaluate(context.Background(), c.tm, c.b)
				if _, err := json.Marshal(r.Model); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// A 200-row expression table of four columns with a per-row let (the
// spike's 1.27 ms case, section 5.4).
func BenchmarkRowsTable200(b *testing.B) {
	tm := tmpl(b, "detailTab", "core.v1.pods", `blocks:
  - table:
      rows: "spec.entries"
      let: {p: "row.id.split('_')"}
      columns:
        - {label: Kind, value: {text: "let.p[3]"}}
        - {label: Name, value: {ref: "{'group': let.p[2], 'kind': let.p[3], 'namespace': let.p[0], 'name': let.p[1]}"}}
        - {label: Namespace, value: {text: "let.p[0]", tone: neutral}}
        - {label: API version, value: {text: "let.p[2] == '' ? row.v : let.p[2] + '/' + row.v", tone: neutral}}
`)
	entries := make([]any, 200)
	for i := range entries {
		entries[i] = map[string]any{"id": "shop_web-" + strings.Repeat("x", i%7) + "_apps_Deployment", "v": "v1"}
	}
	bind := baseBindings()
	bind.Object["spec"] = map[string]any{"entries": entries}
	b.ReportAllocs()
	for b.Loop() {
		r := Evaluate(context.Background(), tm, bind)
		if len(r.Model.Blocks[0].Rows.([]TableRow)) != 200 {
			b.Fatal("rows")
		}
	}
}
