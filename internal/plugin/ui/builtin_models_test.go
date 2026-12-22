package ui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// klados' own panels (package builtin) are in the suite as the plugin of that
// name: each has cases, and every renderer is held to them.
func TestBuiltinModels(t *testing.T) {
	set := Load(Input{App: os.DirFS("builtin")})
	testza.AssertEqual(t, "", problemLines(set.Problems))
	for _, tmpl := range set.Templates {
		t.Run(tmpl.ID, func(t *testing.T) {
			n := runModelCases(t, conformanceDir(t, "models", "klados", tmpl.ID), tmpl, App, "")
			testza.AssertGreater(t, n, 0, "no cases for "+tmpl.ID)
		})
	}
}

// What is said of an object with more of everything than a cluster has: the
// first 200 of a list, how many there are, and no error. An evaluation that is
// too expensive has no model.
func TestBuiltinModels_ManyEntries(t *testing.T) {
	const n = 1000
	list := func(n int, item func(i int) map[string]any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item(i)
		}
		return out
	}
	quantities := map[string]any{}
	for i := range n {
		quantities[fmt.Sprintf("count/kind-%04d.example.com", i)] = strconv.Itoa(i + 1)
	}
	conditions := list(n, func(i int) map[string]any {
		return map[string]any{"type": fmt.Sprintf("Check%04d", i), "status": "True", "message": strings.Repeat("a long message ", 20)}
	})
	metric := func(key string, value map[string]any) func(i int) map[string]any {
		return func(i int) map[string]any {
			return map[string]any{"type": "Pods", "pods": map[string]any{"metric": map[string]any{"name": fmt.Sprintf("metric_%04d", i)}, key: value}}
		}
	}
	names := make([]any, n)
	for i := range names {
		names[i] = fmt.Sprintf("a-rather-long-name-of-an-object-in-a-cluster-%04d", i)
	}
	selector := map[string]any{"matchLabels": map[string]any{"app": "web"}, "matchExpressions": []any{map[string]any{"key": "tier", "operator": "NotIn", "values": names[:20]}}}
	cidrs := make([]any, n)
	for i := range cidrs {
		cidrs[i] = map[string]any{"ipBlock": map[string]any{"cidr": fmt.Sprintf("10.%d.%d.0/24", i/250, i%250)}}
	}
	objects := map[string]map[string]any{
		"sc-parameters": {"parameters": quantities},
		"conditions":    {"status": map[string]any{"conditions": conditions}},
		"resourcequota": {"status": map[string]any{"hard": quantities, "used": quantities}},
		"limitrange": {"spec": map[string]any{"limits": append(list(n, func(i int) map[string]any {
			return map[string]any{"type": "Container", "max": map[string]any{"cpu": strconv.Itoa(i)}}
		}), map[string]any{"type": "Pod", "max": quantities, "min": quantities})}},
		"pdb": {"spec": map[string]any{"selector": map[string]any{"matchLabels": quantities}}, "status": map[string]any{"conditions": conditions}},
		"hpa": {"spec": map[string]any{"metrics": list(100, metric("target", map[string]any{"type": "AverageValue", "averageValue": "1"}))},
			"status": map[string]any{"currentMetrics": list(100, metric("current", map[string]any{"averageValue": "1"})), "conditions": conditions}},
		"node": {"spec": map[string]any{"taints": list(n, func(i int) map[string]any { return map[string]any{"key": names[i], "effect": "NoSchedule"} })}, "status": map[string]any{"conditions": conditions}},
		"binding": {"roleRef": map[string]any{"kind": "ClusterRole", "name": "view"}, "subjects": list(n, func(i int) map[string]any {
			return map[string]any{"kind": "ServiceAccount", "name": names[i], "namespace": "shop"}
		})},
		"webhooks": {"webhooks": list(n, func(i int) map[string]any {
			return map[string]any{"name": names[i], "failurePolicy": "Fail", "rules": []any{map[string]any{"operations": []any{"CREATE"}, "apiGroups": []any{"*"}, "resources": names[:3]}}}
		})},
		"deployment-detail": {"spec": map[string]any{"selector": map[string]any{"matchLabels": quantities}}, "status": map[string]any{"conditions": conditions}},
		"netpol": {"spec": map[string]any{"podSelector": selector, "ingress": append(list(n, func(i int) map[string]any {
			return map[string]any{"from": []any{map[string]any{"podSelector": selector}}, "ports": []any{map[string]any{"port": i}}}
		}), map[string]any{"from": cidrs}), "egress": []any{map[string]any{"to": cidrs}}}},
		"rules": {"rules": list(n, func(i int) map[string]any {
			return map[string]any{"apiGroups": []any{"example.com"}, "resources": names[:20], "verbs": []any{"get", "list"}}
		})},
		"endpointslice": {"endpoints": list(n, func(i int) map[string]any {
			return map[string]any{"addresses": []any{fmt.Sprintf("10.0.%d.%d", i/250, i%250)}, "nodeName": names[i], "targetRef": map[string]any{"kind": "Pod", "name": names[i]}}
		})},
		"ingress": {"spec": map[string]any{"rules": list(n, func(i int) map[string]any {
			return map[string]any{"host": fmt.Sprintf("shop-%d.example.com", i), "http": map[string]any{"paths": []any{map[string]any{"path": "/", "backend": map[string]any{"service": map[string]any{"name": names[i]}}}}}}
		})}},
	}
	set := Load(Input{App: os.DirFS("builtin")})
	for _, tmpl := range set.Templates {
		t.Run(tmpl.ID, func(t *testing.T) {
			obj, ok := objects[tmpl.ID]
			testza.AssertTrue(t, ok, "no object with many entries for "+tmpl.ID)
			obj["metadata"] = map[string]any{"name": "many", "namespace": "shop"}
			r := Evaluate(context.Background(), tmpl, &Bindings{Object: obj, Host: Host{Plugin: App, Now: fixedNow}})
			if r.Model == nil {
				t.Fatalf("no model: %s", r.Message)
			}
			assertValidModel(t, r.JSON)
			testza.AssertLen(t, r.Diagnostics, 0)
			testza.AssertGreater(t, len(r.Model.Blocks), 0, "all of it is cut")
			testza.AssertTrue(t, len(r.Model.Notices) > 0 || bytes.Contains(r.JSON, []byte(`"more":`)), "nothing says that there is more")
		})
	}
}
