package enrichers_test

import (
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/resource/enrichers"
)

// Each display field as kubectl shows the same object, where kubectl has it.
func TestDisplays(t *testing.T) {
	type enricher interface {
		Enrich(string, *unstructured.Unstructured) error
	}
	for _, tc := range []struct {
		name  string
		e     enricher
		field string
		want  any
		obj   string
	}{
		{"healthy node", &enrichers.NodeEnricher{}, "conditionsSummary", "3/3", `
status: {conditions: [{type: MemoryPressure, status: "False"}, {type: DiskPressure, status: "False"}, {type: Ready, status: "True"}]}`},
		{"node under pressure", &enrichers.NodeEnricher{}, "conditionsSummary", "1/3", `
status: {conditions: [{type: MemoryPressure, status: "True"}, {type: DiskPressure, status: "False"}, {type: Ready, status: "False"}]}`},
		{"node nobody hears of", &enrichers.NodeEnricher{}, "conditionsSummary", "0/2", `
status: {conditions: [{type: MemoryPressure, status: Unknown}, {type: Ready, status: Unknown}]}`},
		{"node roles in order", &enrichers.NodeEnricher{}, "roles", "a,b,c,d,e", `
metadata: {labels: {node-role.kubernetes.io/e: "", node-role.kubernetes.io/c: "", node-role.kubernetes.io/a: "", node-role.kubernetes.io/d: "", node-role.kubernetes.io/b: ""}}`},

		{"load balancer with a host name", &enrichers.ServiceEnricher{}, "externalIPDisplay", "x.elb.amazonaws.com", `
status: {loadBalancer: {ingress: [{hostname: x.elb.amazonaws.com}]}}`},

		{"selector of expressions", &enrichers.NetworkPolicyEnricher{}, "podSelectorDisplay", "app=web, tier in (a, b), canary, !old", `
spec: {podSelector: {matchLabels: {app: web}, matchExpressions: [{key: tier, operator: In, values: [a, b]}, {key: canary, operator: Exists}, {key: old, operator: DoesNotExist}]}}`},
		{"selector of all pods", &enrichers.NetworkPolicyEnricher{}, "podSelectorDisplay", "<all pods>", `
spec: {podSelector: {}}`},
		{"budget with expressions alone", &enrichers.PDBEnricher{}, "podSelectorDisplay", "tier notin (a)", `
spec: {selector: {matchExpressions: [{key: tier, operator: NotIn, values: [a]}]}}`},
		{"budget without a selector", &enrichers.PDBEnricher{}, "podSelectorDisplay", "<no pods>", `
spec: {minAvailable: 1}`},

		{"default backend with a named port", &enrichers.IngressEnricher{}, "defaultBackendDisplay", "web:http", `
spec: {defaultBackend: {service: {name: web, port: {name: http}}}}`},
		{"default backend with a number", &enrichers.IngressEnricher{}, "defaultBackendDisplay", "web:80", `
spec: {defaultBackend: {service: {name: web, port: {number: 80}}}}`},

		{"job of a work queue", &enrichers.JobEnricher{}, "completionDisplay", "0/1 of 3", `
spec: {parallelism: 3}`},
		{"job without completions", &enrichers.JobEnricher{}, "completionDisplay", "1/1", `
status: {succeeded: 1}`},
		{"suspended job", &enrichers.JobEnricher{}, "statusDisplay", "Suspended", `
spec: {suspend: true}
status: {conditions: [{type: Suspended, status: "True"}]}`},
		{"running job", &enrichers.JobEnricher{}, "durationDisplay", "2026-01-02T03:00:00Z", `
status: {startTime: "2026-01-02T03:00:00Z"}`},
		{"finished job", &enrichers.JobEnricher{}, "durationDisplay", "1m30s", `
status: {startTime: "2026-01-02T03:00:00Z", completionTime: "2026-01-02T03:01:30Z"}`},
		{"failed job", &enrichers.JobEnricher{}, "durationDisplay", "2m0s", `
status: {startTime: "2026-01-02T03:00:00Z", conditions: [{type: Failed, status: "True", lastTransitionTime: "2026-01-02T03:02:00Z"}]}`},

		{"config map of files", &enrichers.ConfigMapEnricher{}, "dataKeysCount", int64(2), `
data: {a: b}
binaryData: {c: AAAA}`},

		{"init container in a crash loop", &enrichers.PodEnricher{}, "restartCount", int64(7), crashingInit},
		{"init container in a crash loop", &enrichers.PodEnricher{}, "readyDisplay", "0/1", crashingInit},
		{"restarts of finished init containers", &enrichers.PodEnricher{}, "restartCount", int64(1), `
spec: {initContainers: [{name: i}], containers: [{name: a}]}
status:
  initContainerStatuses: [{name: i, restartCount: 5, state: {terminated: {exitCode: 0}}}]
  containerStatuses: [{name: a, ready: true, restartCount: 1, state: {running: {}}}]`},
		{"sidecar that is not ready", &enrichers.PodEnricher{}, "statusDisplay", "Running", unreadySidecar},
		{"sidecar that is not ready", &enrichers.PodEnricher{}, "readyDisplay", "1/2", unreadySidecar},
		{"sidecar that is not ready", &enrichers.PodEnricher{}, "restartCount", int64(2), unreadySidecar},
	} {
		t.Run(tc.name+" "+tc.field, func(t *testing.T) {
			data, err := yaml.YAMLToJSON([]byte("apiVersion: v1\nkind: Any\n" + tc.obj))
			testza.AssertNoError(t, err)
			obj := &unstructured.Unstructured{}
			testza.AssertNoError(t, obj.UnmarshalJSON(data))
			testza.AssertNoError(t, tc.e.Enrich("", obj))
			got, _, _ := unstructured.NestedFieldNoCopy(obj.Object, "status", tc.field)
			testza.AssertEqual(t, tc.want, got)
		})
	}
}

const crashingInit = `
spec: {initContainers: [{name: i}], containers: [{name: a}]}
status:
  phase: Pending
  initContainerStatuses: [{name: i, restartCount: 7, state: {waiting: {reason: CrashLoopBackOff}}}]
  containerStatuses: [{name: a, ready: false, restartCount: 0, state: {waiting: {reason: PodInitializing}}}]`

// The statuses are not in the order of the spec.
const unreadySidecar = `
spec: {initContainers: [{name: setup}, {name: proxy, restartPolicy: Always}], containers: [{name: a}]}
status:
  phase: Running
  initContainerStatuses:
    - {name: proxy, started: true, ready: false, restartCount: 2, state: {running: {}}}
    - {name: setup, restartCount: 1, state: {terminated: {exitCode: 0}}}
  containerStatuses: [{name: a, ready: true, restartCount: 0, state: {running: {}}}]`

// Reading a pod or a CRD takes no copy of it: the bounds are far below what one
// of its containers or schemas would take.
func TestEnrichers_CopyNothing(t *testing.T) {
	var containers []any
	schema := map[string]any{}
	for i := range 200 {
		name := fmt.Sprint("c", i)
		schema[name] = map[string]any{"type": "string"}
		containers = append(containers, map[string]any{"name": name, "image": "i", "env": []any{map[string]any{"name": "a", "value": "b"}}})
	}
	pod := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"containers": containers}}}
	crd := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "schema": schema}}}}}
	testza.AssertLess(t, testing.AllocsPerRun(10, func() { _ = (&enrichers.PodEnricher{}).Enrich("", pod) }), 100.0)
	testza.AssertLess(t, testing.AllocsPerRun(10, func() { _ = (&enrichers.CRDEnricher{}).Enrich("", crd) }), 100.0)
}
