package enrichers

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// selectorDisplay is the label selector at path as kubectl writes one:
// "app=web, tier in (a, b), !canary"; "<all pods>" for one that asks nothing.
func selectorDisplay(obj *unstructured.Unstructured, path ...string) string {
	raw, _, _ := unstructured.NestedFieldNoCopy(obj.Object, path...)
	selector, _ := raw.(map[string]any)
	matchLabels, _ := selector["matchLabels"].(map[string]any)
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(matchLabels)) {
		parts = append(parts, fmt.Sprintf("%s=%v", k, matchLabels[k]))
	}
	expressions, _ := selector["matchExpressions"].([]any)
	for _, e := range expressions {
		expr, _ := e.(map[string]any)
		key := stringField(expr, "key")
		values, _ := expr["values"].([]any)
		var of []string
		for _, v := range values {
			of = append(of, fmt.Sprint(v))
		}
		switch op := stringField(expr, "operator"); op {
		case "Exists":
			parts = append(parts, key)
		case "DoesNotExist":
			parts = append(parts, "!"+key)
		default:
			parts = append(parts, fmt.Sprintf("%s %s (%s)", key, strings.ToLower(op), strings.Join(of, ", ")))
		}
	}
	if len(parts) == 0 {
		return "<all pods>"
	}
	return strings.Join(parts, ", ")
}
