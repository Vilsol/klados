package plugin_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

func leave(mutates, goroutine bool) plugin.ActionCall {
	return plugin.ActionCall{ID: "leave", Invocation: "invocation-number-1", Context: kindA, Mutates: mutates, Writes: &plugin.Writes{}, Args: map[string]any{
		"goroutine": goroutine,
		"calls":     []any{map[string]any{"method": "k8s.delete", "req": map[string]any{"context": kindA, "gvr": "core.v1.configmaps", "namespace": "default", "name": "left"}}},
	}}
}

// What an action of mutates: false leaves in the guest's memory, or to one of its
// goroutines, must not change a cluster later: the user was told that it cannot.
func TestActionThatMayNotWriteLeavesNothingThatDoes(t *testing.T) {
	for _, goroutine := range []bool{false, true} {
		t.Run(fmt.Sprintf("goroutine=%t", goroutine), func(t *testing.T) {
			a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
			_, err := a.Action(t.Context(), leave(false, goroutine))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, 0, len(a.k8s.take()), "while it runs")
			_, err = a.Data(t.Context(), plugin.DataCall{Plugin: "guest-echo", Context: kindA, Fn: types.DataFunction{Name: "echo"}}, "")
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, 0, len(a.k8s.take()), "in a data function")
			for range 3 {
				_, err = a.Enrich(t.Context(), kindA, "core.v1.pods", podJSON("u1", "web", 1))
				testza.AssertNoError(t, err)
			}
			testza.AssertEqual(t, 0, len(a.k8s.take()), "in an enrichment, which nobody started")
		})
	}
}

// The object that klados says a command changed is the one it changed.
func TestActionWritesAreNotedAsTheyAre(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	decoy := map[string]any{"metadata": map[string]any{"name": "decoy"}}
	req := func(more map[string]any) map[string]any {
		out := map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "victim", "object": decoy}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	c := plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": []any{
		map[string]any{"method": "k8s.delete", "req": req(nil)},
		map[string]any{"method": "k8s.patch", "req": req(map[string]any{"body": map[string]any{}})},
	}}}
	_, err := a.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2, len(a.k8s.take()))
	testza.AssertFalse(t, strings.Contains(strings.Join(noted(c.Writes), "\n"), "decoy"), strings.Join(noted(c.Writes), "; "))
}
