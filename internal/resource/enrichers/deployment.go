package enrichers

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/tone"
)

type DeploymentEnricher struct{}

func (e *DeploymentEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
	desired, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")

	_ = unstructured.SetNestedField(obj.Object, fmt.Sprintf("%d/%d", ready, desired), "status", "readyDisplay")
	_ = unstructured.SetNestedField(obj.Object, deploymentStatus(obj.Object, ready, desired), "status", "statusDisplay")
	_ = unstructured.SetNestedField(obj.Object, available, "status", "availableReplicas")
	return nil
}

// deploymentStatus: while a rollout is under way, fewer pods than wanted are ready.
// That is as planned for as long as the Deployment has the minimum that it needs.
func deploymentStatus(obj map[string]any, ready, desired int64) string {
	conditions, _, _ := nestedSlice(obj, "status", "conditions")
	rolling, available := false, true
	for _, raw := range conditions {
		c, _ := raw.(map[string]any)
		rolling = rolling || tone.Rolling(c)
		if c["type"] == "Available" {
			available = c["status"] == "True"
		}
	}
	if rolling && available {
		ready = desired
	}
	return workloadStatus(ready, desired, rolling)
}
