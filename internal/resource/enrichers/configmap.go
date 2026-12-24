package enrichers

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type ConfigMapEnricher struct{}

func (e *ConfigMapEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	data, _, _ := nestedObject(obj.Object, "data")
	binary, _, _ := nestedObject(obj.Object, "binaryData")
	_ = unstructured.SetNestedField(obj.Object, int64(len(data)+len(binary)), "status", "dataKeysCount")
	return nil
}
