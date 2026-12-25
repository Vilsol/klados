package celenv

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func conds(pairs ...string) []any {
	var out []any
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, map[string]any{"type": pairs[i], "status": pairs[i+1]})
	}
	return out
}

// rollout are the conditions of a Deployment that has the pods it needs.
func rollout(status, reason string) []any {
	return append(conds("Available", "True"), map[string]any{"type": "Progressing", "status": status, "reason": reason})
}

func TestComputeHealth(t *testing.T) {
	cases := []struct {
		status        map[string]any
		level, reason string
	}{
		{map[string]any{"phase": "Succeeded", "conditions": conds("Ready", "False")}, "healthy", "Succeeded"},
		{map[string]any{"phase": "Failed"}, "unhealthy", "Failed"},
		{map[string]any{"phase": "Pending"}, "progressing", "Pending"},
		{map[string]any{"phase": "Running"}, "", ""},
		{map[string]any{"conditions": conds("Available", "True", "Progressing", "True")}, "healthy", "positive conditions met"},
		{map[string]any{"conditions": rollout("True", "ReplicaSetUpdated")}, "progressing", "rollout in progress"},
		{map[string]any{"conditions": rollout("True", "NewReplicaSetAvailable")}, "healthy", "positive conditions met"},
		{map[string]any{"conditions": rollout("False", "ProgressDeadlineExceeded")}, "unhealthy", "rollout stalled"},
		{map[string]any{"conditions": rollout("False", "ReplicaSetCreateError")}, "unhealthy", "rollout stalled"},
		{map[string]any{"conditions": rollout("False", "AsExpected")}, "healthy", "positive conditions met"},
		{map[string]any{"conditions": append(rollout("True", "ReplicaSetUpdated"), conds("ReplicaFailure", "True")...)}, "unhealthy", "negative condition active"},
		{map[string]any{"conditions": conds("Available", "True", "ReplicaFailure", "True")}, "unhealthy", "negative condition active"},
		{map[string]any{"conditions": conds("Ready", "False")}, "unhealthy", "negative condition active"},
		{map[string]any{"conditions": conds("Reconciling", "True")}, "progressing", "progressing"},
		{map[string]any{"conditions": conds("FilesystemReadOnly", "False")}, "", ""},
		{map[string]any{"conditions": []any{"x", map[string]any{"type": int64(1), "status": "True"}}}, "", ""},
		{map[string]any{"phase": int64(3), "conditions": "nope"}, "", ""},
	}
	for _, c := range cases {
		level, reason := computeHealth(c.status)
		testza.AssertEqual(t, [2]string{c.level, c.reason}, [2]string{level, reason}, c.status)
	}
}
