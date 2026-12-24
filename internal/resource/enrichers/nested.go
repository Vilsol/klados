package enrichers

import "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

// nestedSlice and nestedObject are unstructured.NestedSlice and NestedMap
// without the deep copy, for reading: enrichers run for each change of each
// object, and copied every container of a pod and every schema of a CRD.
func nestedSlice(obj map[string]any, fields ...string) ([]any, bool, error) {
	return nested[[]any](obj, fields)
}

func nestedObject(obj map[string]any, fields ...string) (map[string]any, bool, error) {
	return nested[map[string]any](obj, fields)
}

func nested[T any](obj map[string]any, fields []string) (T, bool, error) {
	v, _, err := unstructured.NestedFieldNoCopy(obj, fields...)
	t, ok := v.(T)
	return t, ok, err
}
