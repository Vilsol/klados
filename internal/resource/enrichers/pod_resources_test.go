package enrichers

import (
	"testing"

	"github.com/MarvinJWendt/testza"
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
	testza.AssertEqual(t, []string{"ScaledDown", "Ready", "NotReady"}, []string{workloadStatus(0, 0), workloadStatus(3, 3), workloadStatus(2, 3)})
}
