package enrichers_test

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/resource/enrichers"
)

// The cases mirror containerSquares in frontend/src/lib/__tests__/containers.test.ts.

func running(name string, ready bool, extra map[string]any) map[string]any {
	m := map[string]any{"name": name, "ready": ready, "restartCount": int64(0), "state": map[string]any{"running": map[string]any{"startedAt": "2026-07-28T14:03:11Z"}}}
	maps.Copy(m, extra)
	return m
}

func waiting(name, reason string, extra ...map[string]any) map[string]any {
	m := map[string]any{"name": name, "ready": false, "restartCount": int64(0), "state": map[string]any{"waiting": map[string]any{"reason": reason}}}
	for _, e := range extra {
		maps.Copy(m, e)
	}
	return m
}

func terminated(name string, exit int64) map[string]any {
	reason := "Error"
	if exit == 0 {
		reason = "Completed"
	}
	return map[string]any{"name": name, "ready": false, "restartCount": int64(0), "state": map[string]any{"terminated": map[string]any{
		"exitCode": exit, "reason": reason, "finishedAt": "2026-07-28T14:02:58Z", "message": "long termination log",
	}}}
}

func named(names ...string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = map[string]any{"name": n}
	}
	return out
}

func list(items ...map[string]any) []any {
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out
}

func pod(spec, status, metadata map[string]any) map[string]any {
	s := map[string]any{"nodeName": "node-1", "restartPolicy": "Always"}
	maps.Copy(s, spec)
	if status == nil {
		status = map[string]any{}
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	return map[string]any{"metadata": metadata, "spec": s, "status": status}
}

func squares(p map[string]any) []enrichers.Square {
	return enrichers.ContainerSquares(p).Containers
}

func states(p map[string]any) []string {
	var out []string
	for _, s := range squares(p) {
		out = append(out, s.State)
	}
	return out
}

func TestContainerSquaresStates(t *testing.T) {
	cases := []struct {
		name string
		pod  map[string]any
		want []string
	}{
		{"healthy, starting, crashloop, blocked and creating", pod(
			map[string]any{"containers": named("a", "b", "c", "d", "e")},
			map[string]any{"containerStatuses": list(running("a", true, nil), running("b", false, nil), waiting("c", "CrashLoopBackOff"), waiting("d", "ImagePullBackOff"), waiting("e", "ContainerCreating"))}, nil),
			[]string{"healthy", "starting", "crashloop", "blocked", "creating"}},
		{"completed and failed when settled", pod(
			map[string]any{"containers": named("ok", "bad"), "restartPolicy": "Never"},
			map[string]any{"containerStatuses": list(terminated("ok", 0), terminated("bad", 1))}, nil),
			[]string{"completed", "failed"}},
		{"empty nodeName is unscheduled", pod(map[string]any{"nodeName": "", "containers": named("a", "b")}, nil, nil),
			[]string{"unscheduled", "unscheduled"}},
		{"creating without a status", pod(map[string]any{"containers": named("a")}, nil, nil), []string{"creating"}},
		{"starting while started is false", pod(map[string]any{"containers": named("a")},
			map[string]any{"containerStatuses": list(running("a", true, map[string]any{"started": false}))}, nil), []string{"starting"}},
		{"sidecar SIGTERMed during shutdown", pod(
			map[string]any{"initContainers": list(map[string]any{"name": "sidecar", "restartPolicy": "Always"}), "containers": named("job")},
			map[string]any{"phase": "Succeeded", "initContainerStatuses": list(terminated("sidecar", 143)), "containerStatuses": list(terminated("job", 0))}, nil),
			[]string{"completed", "completed"}},
		{"successful init container in a Running pod", pod(
			map[string]any{"initContainers": named("init-a"), "containers": named("app")},
			map[string]any{"phase": "Running", "initContainerStatuses": list(terminated("init-a", 0)), "containerStatuses": list(running("app", true, nil))}, nil),
			[]string{"completed", "healthy"}},
		{"terminated native sidecar in a Running pod", pod(
			map[string]any{"initContainers": list(map[string]any{"name": "sidecar", "restartPolicy": "Always"}), "containers": named("app")},
			map[string]any{"phase": "Running", "initContainerStatuses": list(terminated("sidecar", 0)), "containerStatuses": list(running("app", true, nil))}, nil),
			[]string{"creating", "healthy"}},
		{"terminated ephemeral container is settled", pod(
			map[string]any{"containers": named("app"), "ephemeralContainers": named("debug")},
			map[string]any{"phase": "Running", "containerStatuses": list(running("app", true, nil)), "ephemeralContainerStatuses": list(terminated("debug", 0))}, nil),
			[]string{"healthy", "completed"}},
		{"clean exit under restartPolicy Always", pod(map[string]any{"containers": named("a")},
			map[string]any{"phase": "Running", "containerStatuses": list(terminated("a", 0))}, nil), []string{"creating"}},
		{"unrecognised waiting reason", pod(map[string]any{"containers": named("a")},
			map[string]any{"containerStatuses": list(waiting("a", "SomeFutureKubeletReason"))}, nil), []string{"blocked"}},
		{"status without state", pod(map[string]any{"containers": named("a")},
			map[string]any{"containerStatuses": list(map[string]any{"name": "a", "ready": false, "restartCount": int64(0)})}, nil), []string{"unscheduled"}},
		{"spec order over alphabetical statuses", pod(map[string]any{"containers": named("zebra", "alpha")},
			map[string]any{"containerStatuses": list(running("alpha", true, nil), running("zebra", false, nil))}, nil), []string{"starting", "healthy"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			testza.AssertEqual(t, c.want, states(c.pod))
		})
	}
}

func TestContainerSquaresFields(t *testing.T) {
	lost := squares(pod(map[string]any{"containers": named("a")}, map[string]any{"reason": "NodeLost", "containerStatuses": list(running("a", true, nil))}, nil))
	testza.AssertEqual(t, "unscheduled", lost[0].State)
	testza.AssertEqual(t, "node unreachable", lost[0].Message)

	terminating := enrichers.ContainerSquares(pod(map[string]any{"containers": named("a")}, map[string]any{"phase": "Running", "containerStatuses": list(running("a", true, nil))},
		map[string]any{"deletionTimestamp": "2026-07-28T14:05:00Z"}))
	testza.AssertTrue(t, terminating.Terminating)

	groups := squares(pod(map[string]any{"initContainers": named("i"), "containers": named("m"), "ephemeralContainers": named("e")}, nil, nil))
	testza.AssertEqual(t, []string{"init", "main", "ephemeral"}, []string{groups[0].Group, groups[1].Group, groups[2].Group})

	restarted := squares(pod(map[string]any{"containers": named("a", "b", "c", "d")}, map[string]any{"containerStatuses": list(
		running("a", true, map[string]any{"restartCount": int64(3)}), running("b", true, nil), running("c", true, map[string]any{"restartCount": "3"}),
		running("d", true, map[string]any{"restartCount": "lots"}))}, nil))
	testza.AssertEqual(t, []any{int64(3), int64(0), int64(3), nil}, []any{restarted[0].Restarts, restarted[1].Restarts, restarted[2].Restarts, restarted[3].Restarts})
}

// The cases mirror squareTooltip in containers.test.ts; message is the
// tooltip without the name line and the restart suffix.
func TestContainerSquaresMessages(t *testing.T) {
	one := func(spec, status map[string]any) string { return squares(pod(spec, status, nil))[0].Message }
	cases := []struct{ name, got, want string }{
		{"running, ready, start time", one(map[string]any{"containers": named("a")},
			map[string]any{"containerStatuses": list(running("a", true, map[string]any{"restartCount": int64(3)}))}),
			"running · ready\nStarted at: 2026-07-28T14:03:11Z"},
		{"waiting with a decoded last exit", one(map[string]any{"containers": named("a")},
			map[string]any{"containerStatuses": list(waiting("a", "CrashLoopBackOff", map[string]any{"restartCount": int64(7), "lastState": map[string]any{"terminated": map[string]any{"exitCode": int64(137), "reason": "OOMKilled"}}}))}),
			"waiting · CrashLoopBackOff\nLast exit: OOMKilled (137) — SIGKILL (out of memory)"},
		{"terminated with finish time", one(map[string]any{"containers": named("a"), "restartPolicy": "Never"},
			map[string]any{"containerStatuses": list(terminated("a", 0))}),
			"terminated · Completed (0) — success\nFinished at: 2026-07-28T14:02:58Z"},
		{"no node assigned", one(map[string]any{"nodeName": "", "containers": named("a")}, nil), "no node assigned"},
		{"no status yet", one(map[string]any{"containers": named("a")}, nil), "waiting · ContainerCreating"},
		{"exit code without a gloss", one(map[string]any{"containers": named("a"), "restartPolicy": "Never"},
			map[string]any{"containerStatuses": list(terminated("a", 5))}),
			"terminated · Error (5)\nFinished at: 2026-07-28T14:02:58Z"},
		{"signal", one(map[string]any{"containers": named("a"), "restartPolicy": "Never"},
			map[string]any{"containerStatuses": list(terminated("a", 130))}),
			"terminated · Error (130) — signal 2\nFinished at: 2026-07-28T14:02:58Z"},
		{"not ready", one(map[string]any{"containers": named("a")}, map[string]any{"containerStatuses": list(running("a", false, nil))}),
			"running · not ready\nStarted at: 2026-07-28T14:03:11Z"},
		{"blocked without last exit", one(map[string]any{"containers": named("a")}, map[string]any{"containerStatuses": list(
			waiting("a", "ImagePullBackOff", map[string]any{"lastState": map[string]any{"terminated": map[string]any{"exitCode": int64(1), "reason": "Error"}}}))}),
			"waiting · ImagePullBackOff"},
		{"no timestamp", one(map[string]any{"containers": named("a")}, map[string]any{"containerStatuses": list(
			map[string]any{"name": "a", "ready": true, "restartCount": int64(0), "state": map[string]any{"running": map[string]any{}}})}),
			"running · ready"},
	}
	for _, c := range cases {
		testza.AssertEqual(t, c.want, c.got, c.name)
	}
	sidecar := squares(pod(
		map[string]any{"initContainers": list(map[string]any{"name": "sidecar", "restartPolicy": "Always"}), "containers": named("job")},
		map[string]any{"phase": "Succeeded", "initContainerStatuses": list(terminated("sidecar", 143)), "containerStatuses": list(terminated("job", 0))}, nil))
	testza.AssertEqual(t, "terminated · stopped with the pod (143)\nFinished at: 2026-07-28T14:02:58Z", sidecar[0].Message)
}

func TestContainerSquaresOddData(t *testing.T) {
	odd := []map[string]any{
		{},
		{"spec": "not a map", "status": int64(3)},
		{"spec": map[string]any{"nodeName": "n", "containers": []any{"x", nil, int64(1), map[string]any{"name": int64(5)}}}},
		{"spec": map[string]any{"nodeName": "n", "restartPolicy": "Never", "containers": named("a")}, "status": map[string]any{"containerStatuses": []any{
			map[string]any{"name": "a", "restartCount": "lots", "state": map[string]any{"terminated": map[string]any{"exitCode": "boom"}}},
		}}},
	}
	for _, p := range odd {
		_, err := json.Marshal(enrichers.ContainerSquares(p).Native())
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, []string{"failed"}, states(odd[3]))
}

func TestPodEnrichProjection(t *testing.T) {
	obj := &unstructured.Unstructured{Object: pod(map[string]any{"containers": named("a")}, map[string]any{"containerStatuses": list(running("a", true, nil))}, nil)}
	testza.AssertNoError(t, (&enrichers.PodEnricher{}).EnrichProjection("", obj))
	_ = obj.DeepCopy()
	raw, err := json.Marshal(obj.Object["status"].(map[string]any)["containerSquares"])
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"containers":[{"group":"main","message":"running · ready\nStarted at: 2026-07-28T14:03:11Z","name":"a","restarts":0,"state":"healthy"}],"terminating":false}`, string(raw))

	bare := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"containers": named("a")}}}
	testza.AssertNoError(t, (&enrichers.PodEnricher{}).EnrichProjection("", bare))
	testza.AssertNotNil(t, bare.Object["status"])
}
