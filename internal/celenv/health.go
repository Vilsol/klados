package celenv

import (
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"

	"github.com/Vilsol/klados/internal/tone"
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

// health(status) is computeHealth() as {level, reason}, or null where that
// says "unknown" (the list shows no dot then).
func health(v ref.Val) ref.Val {
	status, ok := asMap(v)
	if !ok {
		return types.NullValue
	}
	level, reason := computeHealth(status)
	if level == "" {
		return types.NullValue
	}
	return types.DefaultTypeAdapter.NativeToValue(map[string]any{"level": level, "reason": reason})
}

// Health is the dot of an object with that status in a list, and why; "" for none.
func Health(status any) (level, reason string) {
	m, _ := status.(map[string]any)
	return computeHealth(m)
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
	var negativeTrue, positiveFalse, positiveTrue, progressingTrue, rolling, stalled bool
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
		rolling = rolling || tone.Rolling(c)
		stalled = stalled || tone.Stalled(c)
	}
	switch {
	case stalled:
		return "unhealthy", "rollout stalled"
	case negativeTrue || positiveFalse:
		return "unhealthy", "negative condition active"
	case rolling:
		return "progressing", "rollout in progress"
	case positiveTrue:
		return "healthy", "positive conditions met"
	case progressingTrue:
		return "progressing", "progressing"
	}
	return "", ""
}
