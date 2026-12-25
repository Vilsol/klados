package openapi

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// published is what a client reads of them.
func published(t *testing.T, group string) map[string]map[string]any {
	raw, err := json.Marshal(Schemas(schema.GroupVersion{Group: group, Version: "v1"}))
	testza.AssertNoError(t, err)
	var all map[string]map[string]any
	testza.AssertNoError(t, json.Unmarshal(raw, &all))
	return all
}

func list(of any) []any {
	l, _ := of.([]any)
	return l
}

// The schemas of a real API server, as klados got them: what is in those is here.
func TestSchemas_HaveWhatARealServerPublishes(t *testing.T) {
	for file, group := range map[string]string{"Pod": "", "Secret": "", "ConfigMap": "", "Deployment": "apps"} {
		all := published(t, group)
		raw, err := os.ReadFile("../../../ui/editor/schema/testdata/" + file + ".schema.json")
		testza.AssertNoError(t, err)
		var real struct{ Definitions map[string]map[string]any }
		testza.AssertNoError(t, json.Unmarshal(raw, &real))
		testza.AssertGreater(t, len(real.Definitions), 3)
		for name, want := range real.Definitions {
			props, _ := want["properties"].(map[string]any)
			if len(props) == 0 || strings.HasSuffix(name, "ClaimSource") {
				continue // the latter was an alpha of that server, and is gone
			}
			got, _ := all[name]["properties"].(map[string]any)
			for key, p := range props {
				p, g := p.(map[string]any), got[key]
				if g == nil && name+"."+key == "io.k8s.api.core.v1.PodResourceClaim.source" {
					continue
				} else if g == nil {
					t.Errorf("%s: %s.%s is missing", file, name, key)
				} else if g := g.(map[string]any); p["type"] != nil && p["type"] != g["type"] {
					t.Errorf("%s: %s.%s is a %v, and not a %v", file, name, key, g["type"], p["type"])
				}
			}
			for _, key := range list(want["required"]) {
				if !slices.Contains(list(all[name]["required"]), key) {
					t.Errorf("%s: %s.%s is required", file, name, key)
				}
			}
		}
	}
}

func TestSchemas_OfOthersAreNone(t *testing.T) {
	testza.AssertLen(t, published(t, "example.com"), 0)
}
