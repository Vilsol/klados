package realtime_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func TestParseGVR(t *testing.T) {
	for gvr, want := range map[string]schema.GroupVersionResource{
		"core.v1.pods":                       {Version: "v1", Resource: "pods"},
		"apps.v1.deployments":                {Group: "apps", Version: "v1", Resource: "deployments"},
		"networking.k8s.io.v1.ingresses":     {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
		"metrics.k8s.io.v1beta1.pods":        {Group: "metrics.k8s.io", Version: "v1beta1", Resource: "pods"},
		"a-b.example.com.v1alpha1.my-things": {Group: "a-b.example.com", Version: "v1alpha1", Resource: "my-things"},
	} {
		got, err := realtime.ParseGVR(gvr)
		testza.AssertNoError(t, err, gvr)
		testza.AssertEqual(t, want, got)
	}
}

// Whoever compares a kind with "core.v1.secrets" must not be passed by with
// another spelling that reaches the same objects.
func TestParseGVR_OneSpellingForEachResource(t *testing.T) {
	bad := []string{"", ".", "..", "pods", "v1.pods", "core..pods", "core.v1.", ".v1.pods", "core.v1.pods/log", "core.v1.pods/db-0",
		"core.v1.namespaces/default/secrets", "x/../../api.v1.secrets", "core.v1.secrets?x=1", "core.v1.secrets#", "core.v1.sec%72ets", "core.v1.secrets\n"}
	for _, gvr := range append(bad, realtimetest.SecretSpellings...) {
		got, err := realtime.ParseGVR(gvr)
		if err == nil && got.Group == "" && got.Resource == "secrets" && got.Version == "v1" {
			testza.AssertEqual(t, "core.v1.secrets", gvr)
			continue
		}
		if gvr != "core.v1.secret" && gvr != "core.v1beta1.secrets" { // other resources, which no server has
			testza.AssertNotNil(t, err, "%q", gvr)
		}
	}
}
