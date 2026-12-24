package enrichers

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type PodEnricher struct{}

func (e *PodEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	specInit, _, _ := unstructured.NestedSlice(obj.Object, "spec", "initContainers")
	specMain, _, _ := unstructured.NestedSlice(obj.Object, "spec", "containers")
	specEph, _, _ := unstructured.NestedSlice(obj.Object, "spec", "ephemeralContainers")
	status, initializing := computePodStatus(obj)

	// As kubectl counts: sidecars are containers of the pod like the main
	// ones, and while it initializes the restarts are those of its init
	// containers.
	ready, restarts := 0, int64(0)
	containerStatuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "containerStatuses")
	total := max(len(specMain), len(containerStatuses))
	for _, cs := range containerStatuses {
		csMap, _ := cs.(map[string]any)
		if boolField(csMap, "ready") {
			ready++
		}
		if !initializing {
			restarts += intField(csMap, "restartCount")
		}
	}
	for _, c := range specInit {
		if cMap, _ := c.(map[string]any); isRestartable(cMap) {
			total++
		}
	}
	initStatuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "initContainerStatuses")
	for _, cs := range initStatuses {
		csMap, _ := cs.(map[string]any)
		sidecar := isRestartable(containerNamed(specInit, stringField(csMap, "name")))
		if sidecar && boolField(csMap, "started") && boolField(csMap, "ready") {
			ready++
		}
		if sidecar || initializing {
			restarts += intField(csMap, "restartCount")
		}
	}

	_ = unstructured.SetNestedField(obj.Object, fmt.Sprintf("%d/%d", ready, total), "status", "readyDisplay")
	_ = unstructured.SetNestedField(obj.Object, restarts, "status", "restartCount")
	_ = unstructured.SetNestedField(obj.Object, status, "status", "statusDisplay")

	count := int64(len(specInit) + len(specMain) + len(specEph))
	_ = unstructured.SetNestedField(obj.Object, count, "status", "containerCount")
	return nil
}
