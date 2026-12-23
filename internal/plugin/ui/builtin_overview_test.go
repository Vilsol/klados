package ui

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// largePod has n containers, each with a status, 30 variables and 5 mounts, 6n
// labels and as many annotations.
func largePod(n int) map[string]any {
	labels, notes, volumes := map[string]any{}, map[string]any{}, []any{}
	for i := range 6 * n {
		labels[fmt.Sprintf("example.com/label-%05d", i)] = "a-value-of-usual-length"
		notes[fmt.Sprintf("example.com/annotation-%05d", i)] = "a value of usual length, which is somewhat longer than that of a label"
	}
	for i := range 5 {
		volumes = append(volumes, map[string]any{"name": fmt.Sprintf("volume-%d", i), "configMap": map[string]any{"name": fmt.Sprintf("config-%d", i)}})
	}
	containers, statuses := make([]any, n), make([]any, n)
	for i := range containers {
		var env, mounts []any
		for j := range 30 {
			env = append(env, map[string]any{"name": fmt.Sprintf("VARIABLE_%02d", j), "value": "some value"})
		}
		for j := range volumes {
			mounts = append(mounts, map[string]any{"name": fmt.Sprintf("volume-%d", j), "mountPath": fmt.Sprintf("/etc/config/%d", j)})
		}
		name := fmt.Sprintf("container-%04d", i)
		containers[i] = map[string]any{
			"name": name, "image": "registry.example.com/shop/web:4.2.0", "env": env, "volumeMounts": mounts,
			"ports":          []any{map[string]any{"containerPort": int64(8080), "name": "http"}},
			"resources":      map[string]any{"requests": map[string]any{"cpu": "100m", "memory": "128Mi"}, "limits": map[string]any{"cpu": "1", "memory": "256Mi"}},
			"livenessProbe":  map[string]any{"httpGet": map[string]any{"path": "/healthz", "port": int64(8080)}},
			"readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/ready", "port": int64(8080)}},
		}
		statuses[i] = map[string]any{"name": name, "ready": true, "restartCount": int64(1), "state": map[string]any{"running": map[string]any{"startedAt": "2026-12-20T09:30:00Z"}},
			"lastState": map[string]any{"terminated": map[string]any{"exitCode": int64(137), "reason": "OOMKilled", "finishedAt": "2026-12-20T09:29:58Z"}}}
	}
	return map[string]any{
		"kind": "Pod", "apiVersion": "v1", "metadata": map[string]any{"name": "large", "namespace": "shop", "labels": labels, "annotations": notes},
		"spec": map[string]any{"containers": containers, "volumes": volumes}, "status": map[string]any{"containerStatuses": statuses},
	}
}

func overviewTemplate(t testing.TB) *Template {
	set := Load(Input{App: os.DirFS("builtin")})
	i := slices.IndexFunc(set.Templates, func(t *Template) bool { return t.ID == "overview" })
	testza.AssertGreaterOrEqual(t, i, 0)
	return set.Templates[i]
}

func overviewOf(pod map[string]any) *Bindings {
	b := &Bindings{Object: pod, Host: Host{Plugin: App, GVR: "core.v1.pods", Now: fixedNow, Capabilities: []string{"portForward", "exec"}}}
	for i := range 10 {
		b.Overview = append(b.Overview, OverviewField{Label: fmt.Sprintf("Field %d", i), Value: "value"})
	}
	return b
}

// A pod of 50 containers and 300 labels has all of its page: what is not drawn
// at first is there on demand.
func TestOverview_LargePod(t *testing.T) {
	tmpl := overviewTemplate(t)
	b := overviewOf(largePod(50))
	r := Evaluate(context.Background(), tmpl, b)
	testza.AssertNotNil(t, r.Model, r.Message)
	testza.AssertLen(t, r.Model.Notices, 0)
	testza.AssertLen(t, r.Diagnostics, 0)
	group := r.Model.Blocks[1].Items.([]RepeatItem)[0].Blocks[0]
	testza.AssertEqual(t, "Containers (50)", group.Title)
	cards := group.Blocks[0]
	testza.AssertEqual(t, 40, cards.More)

	b.Tabs = map[string]string{cards.K: fmt.Sprint(cards.Next)}
	r = Evaluate(context.Background(), tmpl, b)
	testza.AssertNotNil(t, r.Model, r.Message)
	testza.AssertLen(t, r.Model.Notices, 0, fmt.Sprint(r.Model.Notices, len(r.JSON)))
	all := r.Model.Blocks[1].Items.([]RepeatItem)[0].Blocks[0].Blocks[0].Items.([]RepeatItem)
	testza.AssertLen(t, all, 50)

	// What a card says of its variables is there once it is asked for.
	var tabs *Block
	for _, x := range all[0].Blocks[0].Blocks[0].Blocks {
		if x.T == "tabs" {
			tabs = x
		}
	}
	testza.AssertEqual(t, 0, len(tabs.Tabs[1].Blocks))
	b.Tabs = maps.Clone(b.Tabs)
	b.Tabs[tabs.K] = "env"
	r = Evaluate(context.Background(), tmpl, b)
	testza.AssertNotNil(t, r.Model, r.Message)
	testza.AssertLen(t, r.Diagnostics, 0, fmt.Sprint(r.Diagnostics))
	testza.AssertContains(t, string(r.JSON), "VARIABLE_29", tabs.K, fmt.Sprint(len(r.JSON), r.Model.Notices))
}

func BenchmarkOverview(b *testing.B) {
	tmpl := overviewTemplate(b)
	for _, n := range []int{1, 3, 50} {
		b.Run(fmt.Sprintf("containers=%d", n), func(b *testing.B) {
			in := overviewOf(largePod(n))
			for b.Loop() {
				r := Evaluate(context.Background(), tmpl, in)
				if r.Model == nil {
					b.Fatal(r.Message)
				}
				b.ReportMetric(float64(len(r.JSON))/1024, "KiB")
			}
		})
	}
}

func BenchmarkDiagnosis(b *testing.B) {
	set := Load(Input{App: os.DirFS("builtin")})
	tmpl := set.Templates[slices.IndexFunc(set.Templates, func(t *Template) bool { return t.ID == "pod-diagnosis" })]
	in := overviewOf(largePod(3))
	for b.Loop() {
		if r := Evaluate(context.Background(), tmpl, in); r.Message != "" {
			b.Fatal(r.Message)
		}
	}
}
