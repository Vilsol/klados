package yamledit

import (
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/json"
)

// LastApplied is the annotation in which kubectl apply keeps what it was given.
const LastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// Drift is the configuration that obj was last applied with, nil if there is
// none, and what obj has now of the fields that it sets. unset counts the
// fields beside those, which are in now only if all: what the cluster filled
// in, or somebody added. Neither has what the cluster writes by itself, the
// status say. An item of a list that the configuration does not have is no such
// field: it is in now.
func Drift(obj map[string]any, all bool) (applied, now map[string]any, unset int) {
	raw := (&unstructured.Unstructured{Object: obj}).GetAnnotations()[LastApplied]
	if raw == "" || json.Unmarshal([]byte(raw), &applied) != nil || applied == nil {
		return nil, nil, 0
	}
	now = runtime.DeepCopyJSON(obj)
	unstructured.RemoveNestedField(now, "metadata", "annotations", LastApplied)
	for _, o := range []map[string]any{applied, now} {
		delete(o, "status")
		for _, field := range []string{"resourceVersion", "uid", "creationTimestamp", "generation", "selfLink", "managedFields"} {
			unstructured.RemoveNestedField(o, "metadata", field)
		}
		if notes, _, _ := unstructured.NestedMap(o, "metadata", "annotations"); len(notes) == 0 {
			unstructured.RemoveNestedField(o, "metadata", "annotations")
		}
		withoutNulls(o)
	}
	set := settled(applied, now, &unset).(map[string]any)
	if !all {
		now = set
	}
	return applied, now, unset
}

// withoutNulls takes out what is there without a value: that sets nothing.
func withoutNulls(v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, child := range v {
			if child == nil {
				delete(v, k)
			}
			withoutNulls(child)
		}
	case []any:
		for _, child := range v {
			withoutNulls(child)
		}
	}
}

// settled is what is has of the fields of want.
func settled(want, is any, unset *int) any {
	switch is := is.(type) {
	case map[string]any:
		want, ok := want.(map[string]any)
		if !ok {
			return is
		}
		out := map[string]any{}
		for k, v := range is {
			if w, ok := want[k]; ok {
				out[k] = settled(w, v, unset)
			} else {
				*unset++
			}
		}
		return out
	case []any:
		want, ok := want.([]any)
		if !ok {
			return is
		}
		key := keyOf(want)
		out := slices.Clone(is)
		for i, v := range is {
			at := i
			if key != "" {
				at = slices.IndexFunc(want, func(w any) bool { return named(w, key) == named(v, key) })
			}
			if at >= 0 && at < len(want) {
				out[i] = settled(want[at], v, unset)
			}
		}
		return out
	}
	return is
}

// keyOf is the field that tells the items of a list apart, "" for their place
// in it. The API server has these as merge keys.
func keyOf(list []any) string {
	for _, key := range []string{"mountPath", "name", "containerPort", "port", "ip", "topologyKey"} {
		seen := map[any]bool{}
		for _, item := range list {
			if n := named(item, key); n != nil {
				seen[n] = true
			}
		}
		if len(seen) == len(list) {
			return key
		}
	}
	return ""
}

func named(item any, key string) any {
	m, _ := item.(map[string]any)
	switch v := m[key].(type) {
	case string, int64:
		return v
	}
	return nil
}
