//go:build !release

package uitest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// Others change an object, or make it, and manage the fields of managers from then
// on: {"spec.replicas": "hpa"}. path is its one in the API, and object YAML with
// its name.
func (c *Cluster) Others(t testing.TB, path, object string, managers map[string]string) {
	t.Helper()
	send := func(as types.PatchType, body []byte) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPatch, path+"?fieldManager=others&force=true", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", string(as))
		w := httptest.NewRecorder()
		c.API.Handler().ServeHTTP(w, r)
		testza.AssertLess(t, w.Code, 300, w.Body.String())
	}
	body, err := yaml.YAMLToJSON([]byte(object))
	testza.AssertNoError(t, err)
	send(types.ApplyPatchType, body)
	who, err := json.Marshal(managers)
	testza.AssertNoError(t, err)
	body, err = json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{synthetic.ManagersAnnotation: string(who)}}})
	testza.AssertNoError(t, err)
	send(types.MergePatchType, body)
}
