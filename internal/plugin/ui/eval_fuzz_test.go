package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The evaluator over random objects, against every conformance template:
// it never panics (a recovered panic would show as "the evaluator failed")
// and every model it gives is valid against ui-model.v1.json. CI runs the
// seeds; run longer with -fuzz=FuzzEvaluate -fuzztime=60s.
func FuzzEvaluate(f *testing.F) {
	var tms []*Template
	for _, name := range sortedKeys(conformanceManifests) {
		files := map[string]string{}
		ys, _ := filepath.Glob(conformanceDir(f, "templates", name, "*.yaml"))
		for _, y := range ys {
			src, err := os.ReadFile(y)
			if err != nil {
				f.Fatal(err)
			}
			files["ui/"+filepath.Base(y)] = string(src)
		}
		m := manifest(f, conformanceManifests[name])
		set := Load(Input{Dir: plugin(f, files), Manifest: m, OwnKey: pluginKey(m.Name)})
		tms = append(tms, set.Templates...)
	}
	fixtures, _ := filepath.Glob(conformanceDir(f, "fixtures", "*"))
	for _, fx := range fixtures {
		src, err := os.ReadFile(fx)
		if err != nil {
			f.Fatal(err)
		}
		js, _ := json.Marshal(readValue(f, src))
		f.Add(js, int64(0))
	}
	f.Add([]byte(`{"spec": {"taints": "not a list", "dnsNames": [1, {"a": null}]}, "status": {"conditions": [null, 3, {"type": 7}]}, "metadata": []}`), int64(3))
	f.Add([]byte(`{"plugins": {"nodeAnnotator": {"taintCount": "x"}}, "status": {"inventory": {"entries": [{"id": 5}, "x"]}}}`), int64(1))
	f.Fuzz(func(t *testing.T, raw []byte, now int64) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) != nil {
			v = map[string]any{"spec": string(raw)}
		}
		obj, ok := normalise(v).(map[string]any)
		if !ok {
			obj = map[string]any{"spec": normalise(v)}
		}
		var output any
		if p, ok := obj["plugins"].(map[string]any); ok {
			output = p
			delete(obj, "plugins")
		}
		for _, tm := range tms {
			out, _ := output.(map[string]any)
			b := &Bindings{Object: obj, Output: Output{State: OutputState(uint64(now) % 6), Value: out[tm.OwnKey], StaleSince: time.Unix(now, 0)},
				Host: Host{ClusterID: "k0", ClusterName: "fuzz", Now: time.Unix(now%(1<<40), 0).UTC(), Plugin: "p", ReadOnly: now%2 == 0},
				Data: map[string]DataResult{"health": {State: DataReady, Value: obj["spec"]}}}
			for _, d := range []string{"", "health"} {
				var r *Result
				if d == "" {
					r = Evaluate(context.Background(), tm, b)
				} else if tm.Slot == "command" {
					r = EvaluateDialog(context.Background(), tm, d, b)
				} else {
					continue
				}
				if strings.Contains(r.Message, "the evaluator failed") {
					t.Fatalf("%s: %s", tm.File, r.Message)
				}
				if r.Model != nil {
					js, err := json.Marshal(r.Model)
					if err != nil {
						t.Fatal(err)
					}
					assertValidModel(t, js)
				}
			}
		}
	})
}
