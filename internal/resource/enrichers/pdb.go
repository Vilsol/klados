package enrichers

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type PDBEnricher struct{}

func (e *PDBEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	display := "<no pods>" // what a budget without a selector covers
	if _, found, _ := unstructured.NestedFieldNoCopy(obj.Object, "spec", "selector"); found {
		display = selectorDisplay(obj, "spec", "selector")
	}
	_ = unstructured.SetNestedField(obj.Object, display, "status", "podSelectorDisplay")
	return nil
}
