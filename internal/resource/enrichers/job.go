package enrichers

import (
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type JobEnricher struct{}

func (e *JobEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	succeeded, _, _ := unstructured.NestedInt64(obj.Object, "status", "succeeded")
	desired, fixed, _ := unstructured.NestedInt64(obj.Object, "spec", "completions")
	completions := fmt.Sprintf("%d/%d", succeeded, desired)
	if !fixed { // done as soon as one pod succeeded and all have ended
		completions = fmt.Sprintf("%d/1", succeeded)
		if parallelism, _, _ := unstructured.NestedInt64(obj.Object, "spec", "parallelism"); parallelism > 1 {
			completions += fmt.Sprintf(" of %d", parallelism)
		}
	}
	_ = unstructured.SetNestedField(obj.Object, completions, "status", "completionDisplay")

	startTimeStr, _, _ := unstructured.NestedString(obj.Object, "status", "startTime")
	endTimeStr, _, _ := unstructured.NestedString(obj.Object, "status", "completionTime")

	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	statusDisplay := "Running"
	for _, c := range conditions {
		cMap, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if s, _ := cMap["status"].(string); s != "True" {
			continue
		}
		if t, _ := cMap["type"].(string); t == "Complete" {
			statusDisplay = "Complete"
			break
		} else if t == "Failed" {
			statusDisplay = "Failed"
			if endTimeStr == "" { // a failed job has no completionTime
				endTimeStr = stringField(cMap, "lastTransitionTime")
			}
		} else if t == "Suspended" && statusDisplay == "Running" {
			statusDisplay = "Suspended"
		}
	}
	// While the job runs this is when it started, which the column, one of an
	// age, shows as the time since then.
	durationDisplay := startTimeStr
	if start, err := time.Parse(time.RFC3339, startTimeStr); err == nil {
		if end, err := time.Parse(time.RFC3339, endTimeStr); err == nil {
			durationDisplay = formatDuration(end.Sub(start))
		}
	}
	_ = unstructured.SetNestedField(obj.Object, durationDisplay, "status", "durationDisplay")
	_ = unstructured.SetNestedField(obj.Object, statusDisplay, "status", "statusDisplay")

	return nil
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
}
