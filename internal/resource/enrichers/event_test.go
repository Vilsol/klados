package enrichers_test

import (
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/resource/enrichers"
)

func TestEventEnricher(t *testing.T) {
	const created = `"metadata":{"creationTimestamp":"2026-11-01T10:00:00Z"}`
	for _, tt := range []struct{ name, event, first, last, count, source string }{
		{"as the kubelet writes them", `{` + created + `,"firstTimestamp":"2026-11-01T10:00:00Z","lastTimestamp":"2026-11-01T10:05:00Z","count":7,"source":{"component":"kubelet"},"eventTime":null,"reportingComponent":"kubelet"}`,
			"2026-11-01T10:00:00Z", "2026-11-01T10:05:00Z", "7", "kubelet"},
		{"of the new API, seen once", `{` + created + `,"firstTimestamp":null,"lastTimestamp":null,"eventTime":"2026-11-01T10:01:02.123456Z","source":{},"reportingComponent":"default-scheduler"}`,
			"2026-11-01T10:01:02Z", "2026-11-01T10:01:02Z", "1", "default-scheduler"},
		{"of the new API, seen again", `{` + created + `,"firstTimestamp":null,"lastTimestamp":null,"eventTime":"2026-11-01T10:01:02.123456Z","series":{"count":4,"lastObservedTime":"2026-11-01T10:09:00.5Z"},"reportingComponent":"default-scheduler"}`,
			"2026-11-01T10:01:02Z", "2026-11-01T10:09:00Z", "4", "default-scheduler"},
		{"without a time of its own", `{` + created + `,"count":0}`, "2026-11-01T10:00:00Z", "2026-11-01T10:00:00Z", "1", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obj := &unstructured.Unstructured{}
			testza.AssertNoError(t, json.Unmarshal([]byte(tt.event), &obj.Object))
			testza.AssertNoError(t, (&enrichers.EventEnricher{}).Enrich("", obj))
			status, _ := obj.Object["status"].(map[string]any)
			testza.AssertEqual(t, tt.first, status["firstSeen"])
			testza.AssertEqual(t, tt.last, status["lastSeen"])
			testza.AssertEqual(t, tt.source, status["reporter"])
			count, _ := json.Marshal(status["count"])
			testza.AssertEqual(t, tt.count, string(count))
		})
	}
}
