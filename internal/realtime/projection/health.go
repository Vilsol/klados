package projection

import (
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

var (
	positiveConditions = map[string]bool{
		"Ready": true, "Available": true, "Initialized": true, "ContainersReady": true, "PodScheduled": true,
		"Succeeded": true, "Complete": true, "Synced": true, "Established": true, "NamesAccepted": true,
	}
	negativeConditions = map[string]bool{
		"Degraded": true, "MemoryPressure": true, "DiskPressure": true, "PIDPressure": true,
		"NetworkUnavailable": true, "Failed": true, "ReplicaFailure": true, "Stalled": true,
	}
	progressingConditions = map[string]bool{"Progressing": true, "Reconciling": true}
)

// health(status) is computeHealth() of frontend/src/lib/kubernetes/
// conditions.ts as {level, reason}, or null where that says "unknown" (the
// list shows no dot then).
func health(v ref.Val) ref.Val {
	status, ok := v.Value().(map[string]any)
	if !ok {
		return types.NullValue
	}
	level, reason := computeHealth(status)
	if level == "" {
		return types.NullValue
	}
	return types.DefaultTypeAdapter.NativeToValue(map[string]any{"level": level, "reason": reason})
}

func computeHealth(status map[string]any) (level, reason string) {
	if phase, ok := status["phase"].(string); ok {
		switch phase {
		case "Succeeded":
			return "healthy", "Succeeded"
		case "Failed":
			return "unhealthy", "Failed"
		case "Pending":
			return "progressing", "Pending"
		}
	}
	conditions, _ := status["conditions"].([]any)
	var negativeTrue, positiveFalse, positiveTrue, progressingTrue bool
	for _, raw := range conditions {
		c, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typ, ok1 := c["type"].(string)
		st, ok2 := c["status"].(string)
		if !ok1 || !ok2 {
			continue
		}
		negativeTrue = negativeTrue || (negativeConditions[typ] && st == "True")
		positiveFalse = positiveFalse || (positiveConditions[typ] && st == "False")
		positiveTrue = positiveTrue || (positiveConditions[typ] && st == "True")
		progressingTrue = progressingTrue || (progressingConditions[typ] && st == "True")
	}
	switch {
	case negativeTrue || positiveFalse:
		return "unhealthy", "negative condition active"
	case positiveTrue:
		return "healthy", "positive conditions met"
	case progressingTrue:
		return "progressing", "progressing"
	}
	return "", ""
}
