package openapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func get(t *testing.T, path string) (int, map[string]map[string]any) {
	w := httptest.NewRecorder()
	Handler(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	var doc struct {
		Components struct{ Schemas map[string]map[string]any }
	}
	if w.Code == http.StatusOK {
		testza.AssertNoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
	}
	return w.Code, doc.Components.Schemas
}

func list(of any) []any {
	l, _ := of.([]any)
	return l
}

// The schemas of a real API server, as klados got them: what is in those is here.
func TestHandler_HasWhatARealServerPublishes(t *testing.T) {
	for file, path := range map[string]string{"Pod": "api/v1", "Secret": "api/v1", "ConfigMap": "api/v1", "Deployment": "apis/apps/v1"} {
		code, all := get(t, "/openapi/v3/"+path)
		testza.AssertEqual(t, http.StatusOK, code)
		raw, err := os.ReadFile("../../ui/editor/schema/testdata/" + file + ".schema.json")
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

func TestHandler_LeavesTheRestToTheNext(t *testing.T) {
	for _, path := range []string{"/openapi/v3/apis/example.com/v1", "/openapi/v3", "/api/v1/pods"} {
		code, _ := get(t, path)
		testza.AssertEqual(t, http.StatusNotFound, code, path)
	}
	_, all := get(t, "/openapi/v3/api/v1")
	testza.AssertTrue(t, strings.Contains(all["io.k8s.api.core.v1.Container"]["description"].(string), "container"))
}
