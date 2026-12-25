package enrichers

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type StatefulSetEnricher struct{}

func (e *StatefulSetEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
	desired, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")

	_ = unstructured.SetNestedField(obj.Object, fmt.Sprintf("%d/%d", ready, desired), "status", "readyDisplay")
	_ = unstructured.SetNestedField(obj.Object, workloadStatus(ready, desired, statefulSetUpdates(obj.Object, desired)), "status", "statusDisplay")
	return nil
}

// statefulSetUpdates says whether pods are being replaced. Those below the partition
// stay as they are, and with OnDelete all do, until somebody deletes them.
func statefulSetUpdates(obj map[string]any, desired int64) bool {
	current, _, _ := unstructured.NestedString(obj, "status", "currentRevision")
	next, _, _ := unstructured.NestedString(obj, "status", "updateRevision")
	updated, _, _ := unstructured.NestedInt64(obj, "status", "updatedReplicas")
	partition, _, _ := unstructured.NestedInt64(obj, "spec", "updateStrategy", "rollingUpdate", "partition")
	strategy, _, _ := unstructured.NestedString(obj, "spec", "updateStrategy", "type")
	return next != "" && current != next && strategy != "OnDelete" && updated < desired-partition
}
