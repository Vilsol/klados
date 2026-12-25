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
// That is as planned for as long as the Deployment has the minimum that it needs. A
// rollout that does not get on is told even while the old pods do all the work.
func deploymentStatus(obj map[string]any, ready, desired int64) string {
	conditions, _, _ := nestedSlice(obj, "status", "conditions")
	rolling, stalled, available := false, false, true
	for _, raw := range conditions {
		c, _ := raw.(map[string]any)
		rolling = rolling || tone.Rolling(c)
		stalled = stalled || tone.Stalled(c)
		if c["type"] == "Available" {
			available = c["status"] == "True"
		}
	}
	if stalled && available && desired > 0 {
		return "Stalled"
	}
	if rolling && available {
		ready = desired
	}
	return workloadStatus(ready, desired, rolling)
}
