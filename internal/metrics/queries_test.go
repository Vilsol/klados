package metrics_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/metrics"
)

func TestSubstituteVars_ReplacesKnownVars(t *testing.T) {
	query := `container_cpu_usage_seconds_total{namespace="{{namespace}}", pod="{{name}}"}`
	result := metrics.SubstituteVars(query, map[string]string{
		"namespace": "default",
		"name":      "my-pod",
	})
	testza.AssertEqual(t, `container_cpu_usage_seconds_total{namespace="default", pod="my-pod"}`, result)
}

func TestSubstituteVars_LeavesUnknownVarsAsIs(t *testing.T) {
	query := `metric{ns="{{namespace}}", other="{{unknown}}"}`
	result := metrics.SubstituteVars(query, map[string]string{
		"namespace": "test-ns",
	})
	testza.AssertContains(t, result, `ns="test-ns"`)
	testza.AssertContains(t, result, `{{unknown}}`)
}

func TestSubstituteVars_EmptyVars(t *testing.T) {
	query := `some_metric{pod="{{name}}"}`
	result := metrics.SubstituteVars(query, nil)
	testza.AssertEqual(t, query, result)
}

func TestStepForRange(t *testing.T) {
	tests := []struct {
		rangeMinutes int
		expected     time.Duration
	}{
		{15, 15 * time.Second},
		{60, 15 * time.Second},
		{360, 1 * time.Minute},
		{1440, 5 * time.Minute},
		{10080, 30 * time.Minute},
	}

	for _, tt := range tests {
		result := metrics.StepForRange(tt.rangeMinutes)
		testza.AssertEqual(t, tt.expected, result, "rangeMinutes=%d", tt.rangeMinutes)
	}
}

func TestBuiltinQueries_AllKeysHaveNonEmptyQueries(t *testing.T) {
	for key, queries := range metrics.BuiltinQueries {
		testza.AssertNotEqual(t, 0, len(queries), "key %q has no queries", key)
		for _, q := range queries {
			testza.AssertNotEqual(t, "", q.Name, "key %q has query with empty name", key)
			testza.AssertNotEqual(t, "", q.Query, "key %q has query with empty query", key)
			testza.AssertNotEqual(t, "", q.Unit, "key %q has query with empty unit", key)
			testza.AssertEqual(t, "builtin", q.Source, "key %q query %q source", key, q.Name)
		}
	}
}

func TestBuiltinQueries_ExpectedKeys(t *testing.T) {
	expectedKeys := []string{
		"core.v1.pods",
		"core.v1.pods:thresholds",
		"core.v1.nodes",
		"apps.v1.deployments",
		"apps.v1.statefulsets",
		"apps.v1.daemonsets",
		"namespace",
		"sparkline:core.v1.pods",
		"sparkline:core.v1.nodes",
	}
	for _, key := range expectedKeys {
		_, ok := metrics.BuiltinQueries[key]
		testza.AssertTrue(t, ok, "missing expected key %q", key)
	}
}

func TestSubstituteVars_ReplacesOnce(t *testing.T) {
	got := metrics.SubstituteVars("{{a}} {{b}}", map[string]string{"a": "{{b}}", "b": "{{a}}"})
	testza.AssertEqual(t, "{{b}} {{a}}", got)
}

func podsOf(gvr, name string, replicaSets ...string) *regexp.Regexp {
	return regexp.MustCompile("^(?:" + metrics.WorkloadVars(gvr, "ns", name, replicaSets)["pods"] + ")$")
}

func TestWorkloadVars_Pods(t *testing.T) {
	// The API server cuts a generateName to 58 characters.
	long := strings.Repeat("a", 50) + "-7d9f8c6b5"
	testza.AssertTrue(t, podsOf("apps.v1.deployments", strings.Repeat("a", 50), long).MatchString(long[:58]+"x2x4z"))
	testza.AssertTrue(t, podsOf("apps.v1.daemonsets", long).MatchString(long[:58]+"x2x4z"))

	// Without the ReplicaSets, a name that is no hash is still told apart.
	guess := podsOf("apps.v1.deployments", "api")
	testza.AssertTrue(t, guess.MatchString("api-7d9f8c6b5-x2x4z"))
	testza.AssertFalse(t, guess.MatchString("api-gateway-x2x4z"))
	testza.AssertFalse(t, guess.MatchString("api-gateway-7d9f8c6b5-x2x4z"))
}

func TestNodeOf(t *testing.T) {
	hosts := map[string]string{"n1": "n1", "10.0.0.1": "n1", "fd00::1": "n1"}
	for want, labels := range map[string][]map[string]string{
		"n1": {{"instance": "n1"}, {"instance": "10.0.0.1:9100"}, {"instance": "[fd00::1]:9100"}, {"node": "n1", "instance": "10.0.0.9:9100"}},
		"":   {{"instance": "10.0.0.11:9100"}, {}},
	} {
		for _, l := range labels {
			testza.AssertEqual(t, want, metrics.NodeOf(l, hosts), l)
		}
	}
	instances := regexp.MustCompile("^(?:" + metrics.NodeVars("n1", []string{"10.0.0.1", "fd00::1"})["instances"] + ")$")
	for _, in := range []string{"n1", "n1:9100", "10.0.0.1:9100", "[fd00::1]:9100"} {
		testza.AssertTrue(t, instances.MatchString(in), in)
	}
	for _, in := range []string{"n10", "10.0.0.10:9100", "10a0.0.1:9100", "xn1"} {
		testza.AssertFalse(t, instances.MatchString(in), in)
	}
}
