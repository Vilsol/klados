package plugin_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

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

// A data function that changes its plugin's settings must not run for good, as
// one that invalidates itself must not.
func TestDataFunctionThatChangesItsSettingsDoesNotRunForGood(t *testing.T) {
	functions := plugin.NewDataFunctions(t.Context())
	t.Cleanup(functions.Close)
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	a.storage.OnSet(func(key string) {
		if key == "settings" {
			functions.SettingsChanged("guest-echo")
		}
	})
	functions.SetPlugin("guest-echo", a, func() string { v, _ := a.storage.Get("settings"); return v })
	w := functions.Watch(plugin.DataCall{Plugin: "guest-echo", Context: kindA, Fn: types.DataFunction{Name: "restless"}}, func() {})
	defer w.Close()
	waitFor(t, time.Minute, "the data function", func() bool { return w.Result().Known })
	time.Sleep(2 * time.Second)
	calls, _ := w.Result().Value.(map[string]any)["calls"].(int64)
	testza.AssertTrue(t, calls <= 3, "LOG called %d times in 2 s", calls)
}

// One command makes at most 1,000 changes, and klados counts them.
func TestActionMakesNoMoreThanSoManyWrites(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	calls := make([]any, 1005)
	for i := range calls {
		calls[i] = map[string]any{"method": "k8s.delete", "req": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "x"}}
	}
	c := plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": calls}}
	got, err := a.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1000, len(a.k8s.take()))
	testza.AssertEqual(t, 1001, len(c.Writes.List()), "and one that says that there were too many")
	testza.AssertContains(t, got.Data["answers"].([]any)[1004], "at most 1000 changes")
}

// Whoever gave up while the call was in the queue was told that nothing is done.
func TestActionThatWaitedInTheQueueDoesNotRunLater(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	a.storage.Delete("ran")
	release := hold(t, a.WasmRuntime)
	ctx, leave := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := a.Action(ctx, plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": []any{
			map[string]any{"method": "storage.set", "req": map[string]any{"key": "ran", "value": "yes"}},
		}}})
		got <- err
	}()
	time.Sleep(100 * time.Millisecond) // it is in the queue now
	leave()
	testza.AssertTrue(t, plugin.NotRun(<-got))
	release()
	_, err := a.Action(t.Context(), do(true, cm, nil, "delete"))
	testza.AssertNoError(t, err)
	_, ran := a.storage.Get("ran")
	testza.AssertFalse(t, ran)
}

// Nothing is even tried once the caller has left.
func TestActionTriesNoWriteWithoutItsCaller(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	ctx, leave := context.WithCancel(t.Context())
	a.k8s.answer = func(context.Context, string) error { leave(); return nil }
	_, err := a.Action(ctx, do(true, cm, nil, "create", "delete"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(a.k8s.take()))
}

// What a function said of one object is not shown for another.
func TestDataOfOneObjectIsNotThatOfAnother(t *testing.T) {
	functions := plugin.NewDataFunctions(t.Context())
	t.Cleanup(functions.Close)
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	functions.SetPlugin("guest-echo", a, func() string { return "" })
	watches := map[string]*plugin.DataWatch{}
	for _, uid := range []string{"u1", "u2"} {
		target := *cm
		target.UID = uid
		w := functions.Watch(plugin.DataCall{Plugin: "guest-echo", Context: kindA, Fn: types.DataFunction{Name: "echo"}, Target: &target}, func() {})
		defer w.Close()
		watches[uid] = w
	}
	for uid, w := range watches {
		waitFor(t, time.Minute, uid, func() bool { return w.Result().Known })
		testza.AssertEqual(t, uid, w.Result().Value.(map[string]any)["target"].(map[string]any)["uid"])
	}
}
