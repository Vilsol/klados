package ui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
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
	named := func(i int) map[string]any { return map[string]any{"name": fmt.Sprintf("name-%04d", i)} }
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
	pod := largePod(100)
	release := map[string]any{"spec": map[string]any{"revision": int64(n), "status": "deployed", "chart": "web", "chartVersion": "1.0", "appVersion": "1"}, "status": map[string]any{"statusDisplay": "Deployed"}}
	revisions := list(n, func(i int) map[string]any {
		return map[string]any{"revision": int64(n - i), "status": "Superseded", "chart": "web", "version": "1.0", "appVersion": "1", "description": "Upgrade complete", "latest": i == 0, "than": int64(n)}
	})
	texts := map[string]any{}
	for i := range n {
		texts[strconv.Itoa(i+1)] = strings.Repeat("name: value\n", 1000)
	}
	objects := map[string]map[string]any{
		"overview":      {"metadata": pod["metadata"], "spec": pod["spec"], "status": pod["status"]},
		"sc-parameters": {"parameters": quantities},
		"pods":          {"kind": "CronJob"},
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
		"crd": {"spec": map[string]any{"group": "example.com", "names": map[string]any{"plural": "widgets"}, "versions": list(n, func(i int) map[string]any {
			return map[string]any{"name": fmt.Sprintf("v%d", i+1), "served": true, "storage": i == n-1}
		})}},
		"configmap":        {"data": quantities, "binaryData": quantities},
		"secret":           {"data": quantities},
		"drain":            {},
		"helm-overview":    release,
		"helm-values":      release,
		"helm-manifest":    release,
		"helm-notes":       release,
		"helm-history":     release,
		"helm-resources":   release,
		"helm-hooks":       release,
		"csi-capabilities": {"spec": map[string]any{}},
		"crd-schema":       {"spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "storage": true, "schema": map[string]any{"openAPIV3Schema": wide(n, 2)}}}}},
		"serviceaccount":   {"secrets": list(n, named), "imagePullSecrets": list(n, named)},
		"related":          {"kind": "Pod"},
		"service":          {"spec": map[string]any{"selector": quantities, "ports": list(n, func(i int) map[string]any { return map[string]any{"port": int64(i + 1)} })}},
	}
	pods := list(n, func(i int) map[string]any {
		return map[string]any{"namespace": "shop", "name": names[i], "reason": "The disruption budget needs it."}
	})
	ready := func(v any) DataResult { return DataResult{State: DataReady, Value: v} }
	data := map[string]DataResult{
		"helm": ready(map[string]any{"revisions": revisions, "damaged": list(n, func(i int) map[string]any {
			return map[string]any{"revision": int64(2*n - i), "secret": names[i], "why": "gzip: invalid header"}
		}), "worked": int64(1), "chartDescription": "", "home": "", "deprecated": false, "tests": names, "canRollback": true, "canUninstall": true, "canTest": true}),
		"notes":  ready(map[string]any{"texts": map[string]any{"notes": texts}, "secrets": map[string]any{}, "left": []any{}}),
		"hidden": ready(map[string]any{"texts": map[string]any{"values": texts, "computed": texts, "manifest": texts}, "secrets": map[string]any{}, "left": names}),
		"owned": ready(map[string]any{"resources": list(n, func(i int) map[string]any {
			return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "namespace": "shop", "name": names[i], "keep": false, "state": "", "why": "", "status": map[string]any{}}
		}), "missing": int64(0), "unknown": int64(0)}),
		"hooks": ready(map[string]any{"hooks": list(n, func(i int) map[string]any {
			return map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "shop", "name": names[i], "events": []any{"test"}, "policies": []any{}, "weight": int64(i), "phase": "", "manifest": "kind: Pod"}
		})}),
		"drain": {State: DataReady, Value: map[string]any{"known": true, "active": false, "keepEmptyDir": false, "pods": int64(n), "gone": int64(0), "outcome": "failed", "message": "The pods did not leave.", "left": pods, "log": "",
			"dropped": int64(0), "plan": map[string]any{"evict": int64(n), "emptyDir": pods, "refuses": "", "refused": pods, "problem": ""}}},
		"roleBindings": {State: DataReady, Value: []any{}},
		"jobs":         {State: DataReady, Value: list(500, func(i int) map[string]any { return map[string]any{"metadata": map[string]any{"name": names[i]}} })},
		"takers": {State: DataReady, Value: list(200, func(i int) map[string]any {
			return map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": named(i), "spec": map[string]any{"selector": map[string]any{"app": "web"}, "ports": list(50, func(i int) map[string]any { return map[string]any{"port": int64(i + 1)} })}}
		}), Incomplete: "Only 200 of the 1000 services that match are here."},
		"doors": {State: DataReady, Value: list(200, func(i int) map[string]any {
			return map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": named(i), "spec": map[string]any{"rules": list(20, func(i int) map[string]any { return map[string]any{"host": names[i]} })}}
		})},
		"classes":             {State: DataReady, Value: list(500, func(i int) map[string]any { return map[string]any{"metadata": named(i)} })},
		"clusterRoleBindings": {State: DataReady, Value: list(500, func(i int) map[string]any { return map[string]any{"metadata": named(i)} })},
		"endpoints":           {State: DataReady, Value: map[string]any{"subsets": []any{map[string]any{"addresses": list(n, func(i int) map[string]any { return map[string]any{"ip": fmt.Sprintf("10.0.%d.%d", i/250, i%250)} })}}}},
	}
	set := Load(Input{App: os.DirFS("builtin")})
	for _, tmpl := range set.Templates {
		if tmpl.Slot != "detailTab" {
			continue // a banner has one block, and the page of a cluster counts
		}
		t.Run(tmpl.ID, func(t *testing.T) {
			obj, ok := objects[tmpl.ID]
			testza.AssertTrue(t, ok, "no object with many entries for "+tmpl.ID)
			if obj["metadata"] == nil {
				obj["metadata"] = map[string]any{"name": "many", "namespace": "shop"}
			}
			r := Evaluate(context.Background(), tmpl, &Bindings{Object: obj, Data: data, Host: Host{Plugin: App, Now: fixedNow, Capabilities: []string{"portForward"}}})
			if r.Model == nil {
				t.Fatalf("no model: %s", r.Message)
			}
			assertValidModel(t, r.JSON)
			testza.AssertLen(t, r.Diagnostics, 0)
			testza.AssertGreater(t, len(r.Model.Blocks), 0, "all of it is cut")
			if slices.Contains([]string{"helm-overview", "helm-values", "helm-manifest", "helm-notes", "pods"}, tmpl.ID) {
				return // they list nothing, or a view
			}
			testza.AssertTrue(t, len(r.Model.Notices) > 0 || bytes.Contains(r.JSON, []byte(`"more":`)) || bytes.Contains(r.JSON, []byte(`"window":{"offset":0,"count":100,"found":`)), "nothing says that there is more")
		})
	}
}

// A ConfigMap of 1,000 keys is all there once it is asked for, within the bounds
// of a model: small values, and values of which the model has only the sizes.
func TestBuiltinModels_LargeConfigMap(t *testing.T) {
	tmpl := Load(Input{App: os.DirFS("builtin")}).Template("detailTab", "configmap")
	for name, value := range map[string]string{"small": "a: 1\n", "1 KiB": strings.Repeat("0123456789abcde\n", 64)} {
		t.Run(name, func(t *testing.T) {
			data := map[string]any{}
			for i := range 1000 {
				data[fmt.Sprintf("key-%04d.yaml", i)] = value
			}
			b := &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "many", "namespace": "shop"}, "data": data}, Host: Host{Plugin: App, Now: fixedNow}, Tabs: map[string]string{"1.0": "1000"}}
			r := Evaluate(context.Background(), tmpl, b)
			assertValidModel(t, r.JSON)
			keys := r.Model.Blocks[0].Blocks[0]
			testza.AssertEqual(t, []int{1000, 0}, []int{len(keys.Items.([]RepeatItem)), keys.More})
			testza.AssertLen(t, r.Model.Notices, 0)
			for _, it := range keys.Items.([]RepeatItem) {
				if code := it.Blocks[0]; code.Size > 0 {
					testza.AssertEqual(t, value, r.Texts[code.K])
				} else {
					testza.AssertEqual(t, value, code.Text)
				}
			}
		})
	}
}

func BenchmarkLargeConfigMap(b *testing.B) {
	tmpl := Load(Input{App: os.DirFS("builtin")}).Template("detailTab", "configmap")
	data := map[string]any{}
	for i := range 1000 {
		data[fmt.Sprintf("key-%04d.yaml", i)] = strings.Repeat("0123456789abcde\n", 64)
	}
	for _, shown := range []string{"200", "1000"} {
		b.Run(shown, func(b *testing.B) {
			in := &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "many", "namespace": "shop"}, "data": data}, Host: Host{Plugin: App, Now: fixedNow}, Tabs: map[string]string{"1.0": shown}}
			for b.Loop() {
				if r := Evaluate(context.Background(), tmpl, in); r.Late {
					b.Log("late")
				}
			}
		})
	}
}

// A namespace with 5,000 Services is gone through in one or two passes for a workload whose
// pods have the labels of its template, and to its end for one whose pods all have others.
func TestRelated_ManyServices(t *testing.T) {
	tmpl := Load(Input{App: os.DirFS("builtin")}).Template("detailTab", "related")
	labels := func(i int) map[string]any {
		return map[string]any{"app": "db", "tier": "back", "statefulset.kubernetes.io/pod-name": fmt.Sprintf("db-%d", i)}
	}
	for own, most := range map[int]int{0: 2, 50: 50} {
		pods := make([]any, own)
		for i := range pods {
			pods[i] = map[string]any{"metadata": map[string]any{"name": fmt.Sprintf("db-%d", i), "labels": labels(i)}}
		}
		b := &Bindings{Host: Host{Plugin: App, Now: fixedNow}, Data: map[string]DataResult{"pods": {State: DataReady, Value: pods}}, Object: map[string]any{
			"apiVersion": "apps/v1", "kind": "StatefulSet", "metadata": map[string]any{"name": "db", "namespace": "shop"},
			"spec": map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "db"}}, "template": map[string]any{
				"metadata": map[string]any{"labels": map[string]any{"app": "db", "tier": "back"}}, "spec": map[string]any{"containers": []any{map[string]any{"name": "db"}}}}},
		}}
		reqs := Sources(t.Context(), tmpl, b)
		i := slices.IndexFunc(reqs, func(r SourceRequest) bool { return SourceOf(r.Name) == "takers" && r.List.GVR == "core.v1.services" })
		testza.AssertNil(t, reqs[i].Failed)
		filter, passes, found := reqs[i].List.Filter, 1, 0
		sift := filter.Sift(t.Context())
		for i := 0; i < 5000; i++ {
			selector := map[string]any{"app": fmt.Sprintf("app-%d", i), "tier": "back"}
			if i%100 == 0 {
				selector = labels(i / 100)
			}
			wants := sift.Wants(map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": fmt.Sprintf("s%d", i)}, "spec": map[string]any{"selector": selector}})
			if sift.Over() {
				sift, i, passes = filter.Sift(t.Context()), i-1, passes+1
				continue
			}
			testza.AssertEqual(t, 0, sift.Failed, sift.Problem)
			if wants {
				found++
			}
		}
		testza.AssertEqual(t, own, found)
		testza.AssertTrue(t, passes <= most, passes)
	}
}
