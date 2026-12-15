package objedit_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

var update = flag.Bool("update", false, "rewrite the schema fixtures of the editor core")

// The editor core's schema tests use the schemas klados' own schema service
// builds (GetSchema: extract the kind from the cluster's OpenAPI v3 and
// bundle its definitions), here from the fake cluster serving a real
// Kubernetes release's OpenAPI documents. This test keeps the fixtures in
// step with that code: run with -update after changing either.
func TestSchemaFixtures(t *testing.T) {
	be := backend(t)
	for _, k := range []struct{ gvr, kind string }{
		{synthetic.GVRPods, "Pod"},
		{synthetic.GVRDeployments, "Deployment"},
		{synthetic.GVRConfigMaps, "ConfigMap"},
		{synthetic.GVRSecrets, "Secret"},
	} {
		s, err := be.Schema(k.gvr, k.kind)
		if err != nil {
			t.Fatalf("%s: %v", k.kind, err)
		}
		if _, ok := s["definitions"]; !ok {
			t.Fatalf("%s: no bundled definitions; got keys %v", k.kind, keys(s))
		}
		got, _ := json.MarshalIndent(s, "", " ")
		path := filepath.Join("..", "..", "schema", "testdata", k.kind+".schema.json")
		if *update {
			if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if !bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(got)) {
			t.Errorf("%s: the backend's schema differs from %s (run with -update)", k.kind, path)
		}
	}
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
