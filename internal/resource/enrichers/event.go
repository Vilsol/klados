package enrichers

import (
	"cmp"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// EventEnricher says when, how often and by whom an event was reported, as
// kubectl does: those of the events.k8s.io API have no lastTimestamp and no
// count.
type EventEnricher struct{}

func (e *EventEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	at := func(fields ...string) string {
		s, _, _ := unstructured.NestedString(obj.Object, fields...)
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	number := func(fields ...string) int64 {
		switch v, _, _ := unstructured.NestedFieldNoCopy(obj.Object, fields...); v := v.(type) {
		case int64:
			return v
		case float64:
			return int64(v)
		}
		return 0
	}
	first := cmp.Or(at("firstTimestamp"), at("eventTime"), at("metadata", "creationTimestamp"))
	component, _, _ := unstructured.NestedString(obj.Object, "source", "component")
	reporter, _, _ := unstructured.NestedString(obj.Object, "reportingComponent")
	return unstructured.SetNestedMap(obj.Object, map[string]any{
		"firstSeen": first,
		"lastSeen":  cmp.Or(at("series", "lastObservedTime"), at("lastTimestamp"), first),
		"count":     cmp.Or(number("series", "count"), number("count"), 1),
		"reporter":  cmp.Or(component, reporter),
	}, "status")
}
