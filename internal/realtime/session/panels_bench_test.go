package session_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
)

// The measurement behind "full model, not patches" (docs/PLUGIN_UI.md 3.11):
// what one panel update costs the Session as a whole model, against a JSON
// patch computed from the evaluator's trees (so no decoding is counted for
// the patch). The models are the experiment's resolved models
// (spikes/pluginui, cmd/resolve) and the example of section 3.8.
//
//	go test ./internal/realtime/session -run '^$' -bench PanelUpdate -benchmem
func BenchmarkPanelUpdate(b *testing.B) {
	files, err := filepath.Glob("testdata/panel-models/*.json")
	if err != nil || len(files) == 0 {
		b.Fatal("no models", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			b.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		for _, every := range []int{0, 10} {
			var old any
			if err := json.Unmarshal(raw, &old); err != nil {
				b.Fatal(err)
			}
			next := mutate(old, every)
			full, err := json.Marshal(next)
			if err != nil {
				b.Fatal(err)
			}
			what := "one value"
			if every > 0 {
				what = fmt.Sprintf("every %dth value", every)
			}
			b.Run(fmt.Sprintf("%s/%s/full", name, what), func(b *testing.B) {
				var size int
				for b.Loop() {
					msg := &kladosv1.ServerMessage{Seq: 1, Msg: &kladosv1.ServerMessage_PanelState{PanelState: &kladosv1.PanelState{
						PanelId: 1, Revision: 2, Status: kladosv1.PanelStatus_PANEL_STATUS_LIVE, ModelJson: full,
					}}}
					size = proto.Size(msg)
					if _, err := proto.Marshal(msg); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(size), "B/update")
			})
			b.Run(fmt.Sprintf("%s/%s/patch", name, what), func(b *testing.B) {
				var size int
				for b.Loop() {
					var ops []patchOp
					diffJSON("", old, next, &ops)
					patch, err := json.Marshal(ops)
					if err != nil {
						b.Fatal(err)
					}
					msg := &kladosv1.ServerMessage{Seq: 1, Msg: &kladosv1.ServerMessage_PanelState{PanelState: &kladosv1.PanelState{
						PanelId: 1, Revision: 2, Status: kladosv1.PanelStatus_PANEL_STATUS_LIVE, ModelJson: patch,
					}}}
					size = proto.Size(msg)
					if _, err := proto.Marshal(msg); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(size), "B/update")
			})
		}
	}
}

type patchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

// diffJSON appends RFC 6902 operations turning a into b.
func diffJSON(path string, a, b any, ops *[]patchOp) {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			*ops = append(*ops, patchOp{"replace", path, b})
			return
		}
		for _, k := range slices.Sorted(maps.Keys(av)) {
			if bk, ok := bv[k]; ok {
				diffJSON(path+"/"+k, av[k], bk, ops)
			} else {
				*ops = append(*ops, patchOp{"remove", path + "/" + k, nil})
			}
		}
		for _, k := range slices.Sorted(maps.Keys(bv)) {
			if _, ok := av[k]; !ok {
				*ops = append(*ops, patchOp{"add", path + "/" + k, bv[k]})
			}
		}
	case []any:
		bv, ok := b.([]any)
		if !ok || len(bv) != len(av) {
			*ops = append(*ops, patchOp{"replace", path, b})
			return
		}
		for i := range av {
			diffJSON(fmt.Sprintf("%s/%d", path, i), av[i], bv[i], ops)
		}
	default:
		if a != b {
			*ops = append(*ops, patchOp{"replace", path, b})
		}
	}
}

// mutate returns a copy of v with one string value changed (the middle one
// in key order), or with every nth when every > 0: a status word or a
// revision, as an object change or a rollout gives.
func mutate(v any, every int) any {
	var n int
	walkStrings(v, func(string) string { n++; return "" }, false)
	i := 0
	return walkStrings(v, func(s string) string {
		i++
		if (every == 0 && i == n/2+1) || (every > 0 && i%every == 0) {
			return s + "-changed"
		}
		return s
	}, true)
}

func walkStrings(v any, fn func(string) string, build bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out[k] = walkStrings(x[k], fn, build)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = walkStrings(x[i], fn, build)
		}
		return out
	case string:
		return fn(x)
	}
	return v
}
