package enrichers

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestPodResources(t *testing.T) {
	c := func(cpu, memory, restart string) map[string]any {
		out := map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": cpu, "memory": memory}}}
		if restart != "" {
			out["restartPolicy"] = restart
		}
		return out
	}
	pod := map[string]any{"spec": map[string]any{
		"initContainers": []any{c("100m", "10Mi", "Always"), c("2", "1Mi", "")},
		"containers":     []any{c("500m", "128Mi", ""), c("250m", "", ""), map[string]any{}},
		"overhead":       map[string]any{"cpu": "50m"},
	}, "status": map[string]any{"phase": "Running"}}
	got := podResources(pod, "requests")
	testza.AssertInRange(t, got["cpu"].(float64), 2.149, 2.151, "the largest one that prepares it, beside the sidecar, and the overhead")
	testza.AssertEqual(t, float64(138<<20), got["memory"], "the containers and the sidecar")
	testza.AssertEqual(t, map[string]any{"cpu": 0.05, "memory": 0.0}, podResources(pod, "limits"))

	pod["status"] = map[string]any{"phase": "Succeeded"}
	testza.AssertEqual(t, 0, len(podResources(pod, "requests")))
}

func TestWorkloadStatus(t *testing.T) {
	testza.AssertEqual(t, []string{"ScaledDown", "Ready", "NotReady", "Updating"}, []string{workloadStatus(0, 0, true), workloadStatus(3, 3, false), workloadStatus(2, 3, true), workloadStatus(3, 3, true)})
}

func TestRollouts(t *testing.T) {
	condition := func(kind, status, reason string) any {
		return map[string]any{"type": kind, "status": status, "reason": reason}
	}
	available, short := condition("Available", "True", ""), condition("Available", "False", "")
	rolling, done, stuck := condition("Progressing", "True", "ReplicaSetUpdated"), condition("Progressing", "True", "NewReplicaSetAvailable"), condition("Progressing", "False", "ProgressDeadlineExceeded")
	for _, c := range []struct {
		name, want string
		enrich     interface {
			Enrich(string, *unstructured.Unstructured) error
		}
		spec, status map[string]any
	}{
		{"a new version beside the old one", "Updating", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(3), "conditions": []any{available, rolling}}},
		{"one less for a while, as planned", "Updating", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(2), "conditions": []any{available, rolling}}},
		{"less than it needs", "NotReady", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(1), "conditions": []any{short, rolling}}},
		{"all are of the new version", "Ready", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(3), "conditions": []any{available, done}}},
		{"it does not get on", "Stalled", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(2), "conditions": []any{available, stuck}}},
		{"it does not get on beside the old one", "Stalled", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(3), "conditions": []any{available, stuck}}},
		{"it does not get on, and less than it needs", "NotReady", &DeploymentEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(1), "conditions": []any{short, stuck}}},
		{"nothing is wanted of it", "ScaledDown", &DeploymentEnricher{}, map[string]any{"replicas": int64(0)}, map[string]any{"conditions": []any{available, stuck}}},
		{"a StatefulSet, pod by pod", "Updating", &StatefulSetEnricher{}, map[string]any{"replicas": int64(3)}, map[string]any{"readyReplicas": int64(3), "updatedReplicas": int64(1), "currentRevision": "a", "updateRevision": "b"}},
		{"its partition is reached", "Ready", &StatefulSetEnricher{}, map[string]any{"replicas": int64(3), "updateStrategy": map[string]any{"rollingUpdate": map[string]any{"partition": int64(2)}}}, map[string]any{"readyReplicas": int64(3), "updatedReplicas": int64(1), "currentRevision": "a", "updateRevision": "b"}},
		{"its pods wait to be deleted", "Ready", &StatefulSetEnricher{}, map[string]any{"replicas": int64(3), "updateStrategy": map[string]any{"type": "OnDelete"}}, map[string]any{"readyReplicas": int64(3), "currentRevision": "a", "updateRevision": "b"}},
		{"a DaemonSet, node by node", "Updating", &DaemonSetEnricher{}, nil, map[string]any{"numberReady": int64(3), "desiredNumberScheduled": int64(3), "updatedNumberScheduled": int64(1)}},
		{"on all nodes", "Ready", &DaemonSetEnricher{}, nil, map[string]any{"numberReady": int64(3), "desiredNumberScheduled": int64(3), "updatedNumberScheduled": int64(3)}},
	} {
		obj := &unstructured.Unstructured{Object: map[string]any{"spec": c.spec, "status": c.status}}
		testza.AssertNoError(t, c.enrich.Enrich("", obj), c.name)
		got, _, _ := unstructured.NestedString(obj.Object, "status", "statusDisplay")
		testza.AssertEqual(t, c.want, got, c.name)
	}
}
