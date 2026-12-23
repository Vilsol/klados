package plugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

// fakeRunner is a module whose data functions are scripted.
type fakeRunner struct {
	mu       sync.Mutex
	calls    []plugin.DataCall
	settings []string
	busy     int
	overlaps int
	answer   func(ctx context.Context, n int, c plugin.DataCall) (string, error)
	degraded []func(string)
}

func (f *fakeRunner) Data(ctx context.Context, c plugin.DataCall, settings string) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls, f.settings = append(f.calls, c), append(f.settings, settings)
	n, answer := len(f.calls), f.answer
	if f.busy++; f.busy > 1 {
		f.overlaps++
	}
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.busy--; f.mu.Unlock() }()
	if answer == nil {
		return json.RawMessage(fmt.Sprint(n)), nil
	}
	out, err := answer(ctx, n, c)
	return json.RawMessage(out), err
}

func (f *fakeRunner) OnDegrade(fn func(string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.degraded = append(f.degraded, fn)
}

func (f *fakeRunner) script(answer func(ctx context.Context, n int, c plugin.DataCall) (string, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = answer
}

func (f *fakeRunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// functionsRig runs under synctest, so its time is the test's.
type functionsRig struct {
	*plugin.DataFunctions
	run      *fakeRunner
	settings string
	warned   []string
	told     int
}

func newFunctions(t *testing.T) *functionsRig {
	r := &functionsRig{DataFunctions: plugin.NewDataFunctions(context.Background()), run: &fakeRunner{}}
	var mu sync.Mutex
	r.Warn = func(_, text string) { mu.Lock(); defer mu.Unlock(); r.warned = append(r.warned, text) }
	t.Cleanup(r.Close)
	r.SetPlugin("p", r.run, func() string { return r.settings })
	return r
}

func call(fn, args string) plugin.DataCall {
	return plugin.DataCall{Plugin: "p", Context: "k1", Fn: types.DataFunction{Name: fn}, Args: json.RawMessage(args)}
}

func (r *functionsRig) watch(c plugin.DataCall) *plugin.DataWatch {
	return r.Watch(c, func() {})
}

func value(w *plugin.DataWatch) any {
	synctest.Wait()
	return w.Result().Value
}

func TestDataIsSharedAndKeptForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		a, b := r.watch(call("f", `{"n":1}`)), r.watch(call("f", `{"n":1}`))
		testza.AssertEqual(t, int64(1), value(a))
		testza.AssertEqual(t, int64(1), value(b))
		time.Sleep(time.Second)
		other := call("f", `{"n":1}`)
		other.Context = "k2"
		testza.AssertEqual(t, int64(2), value(r.watch(other)), "another cluster")
		time.Sleep(time.Second)
		testza.AssertEqual(t, int64(3), value(r.watch(call("f", `{"n":2}`))), "other arguments")

		a.Close()
		b.Close()
		time.Sleep(59 * time.Second)
		c := r.watch(call("f", `{"n":1}`))
		testza.AssertEqual(t, int64(1), value(c), "kept for a minute")
		c.Close()
		time.Sleep(61 * time.Second)
		testza.AssertEqual(t, int64(4), value(r.watch(call("f", `{"n":1}`))))
	})
}

func TestDataIsComputedAnewWhenItMustBe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		target := func(rv string) *plugin.Target {
			return &plugin.Target{GVR: "core.v1.pods", Namespace: "default", Name: "web", UID: "u1", ResourceVersion: rv}
		}
		c := call("f", `{"n":1}`)
		c.Target = target("1")
		w := r.watch(c)
		n := int64(1)
		again := func(what string, anew bool) {
			t.Helper()
			time.Sleep(time.Second)
			if anew {
				n++
			}
			testza.AssertEqual(t, n, value(w), what)
			testza.AssertTrue(t, w.Result().Since.IsZero(), what)
		}
		again("nothing", false)
		w.Retarget(target("1"))
		again("the same version", false)
		w.Retarget(target("2"))
		again("the object changed", true)
		testza.AssertEqual(t, "2", r.run.calls[n-1].Target.ResourceVersion)
		w.Refresh()
		again("somebody asked", true)
		for _, inv := range []struct {
			fn, args string
			anew     bool
		}{{"f", "", true}, {"", "", true}, {"f", `{ "n": 1 }`, true}, {"f", "null", true}, {"g", "", false}, {"f", `{"n":2}`, false}} {
			testza.AssertNoError(t, r.Invalidate("p", inv.fn, json.RawMessage(inv.args)))
			again("invalidated "+inv.fn+inv.args, inv.anew)
		}
		testza.AssertNotNil(t, r.Invalidate("p", "f", json.RawMessage(`{`)))
		testza.AssertNotNil(t, r.Invalidate("p", "f", json.RawMessage(`"`+strings.Repeat("x", ui.MaxFnArgs)+`"`)))
		r.SettingsChanged("p")
		again("the same settings", false)
		r.settings = `{"a":1}`
		r.SettingsChanged("p")
		again("other settings", true)
		testza.AssertEqual(t, `{"a":1}`, r.run.settings[n-1])
		r.ContextChanged("k1", false)
		again("its cluster is back", true)
		r.ContextChanged("k2", true)
		again("another cluster", false)
		r.ContextChanged("k1", true)
		testza.AssertFalse(t, w.Result().Known, "nothing is shown of a cluster that is gone")
		again("its cluster is gone", true)

		w.Want(false)
		w.Refresh()
		again2 := r.run.count()
		time.Sleep(time.Minute)
		testza.AssertEqual(t, again2, r.run.count(), "nobody looks")
		w.Want(true)
		again("somebody looks", true)
	})
}

// What a plugin may have read in a Secret is not kept.
func TestDataAboutASecretIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		c := call("f", "")
		c.Shown = "core.v1.secrets"
		other := r.watch(call("f", ""))
		w := r.watch(c)
		testza.AssertEqual(t, int64(1), value(w), "the same question")
		w.Close()
		other.Close()
		time.Sleep(time.Second)
		testza.AssertEqual(t, int64(2), value(r.watch(c)))
	})
}

func TestDataOfAModuleWithout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		r.run.script(func(context.Context, int, plugin.DataCall) (string, error) { return "", plugin.ErrNoData })
		w := r.watch(call("f", ""))
		time.Sleep(time.Hour)
		testza.AssertContains(t, w.Result().Unavailable, "rebuild it with the current klados plugin SDK")
		testza.AssertEqual(t, 1, r.run.count())
	})
}

func TestDataRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		c := call("f", "")
		c.Fn.Refresh = new("30s")
		w := r.watch(c)
		time.Sleep(95 * time.Second)
		testza.AssertEqual(t, int64(4), value(w))
		w.Want(false)
		time.Sleep(10 * time.Minute)
		testza.AssertEqual(t, 4, r.run.count(), "a hidden panel costs nothing")
	})
}

func TestDataWhileItIsComputedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		w := r.watch(call("f", ""))
		testza.AssertEqual(t, int64(1), value(w))
		release := make(chan struct{})
		r.run.script(func(_ context.Context, n int, _ plugin.DataCall) (string, error) { <-release; return fmt.Sprint(n), nil })
		at := time.Now()
		w.Refresh()
		time.Sleep(time.Minute)
		res := w.Result()
		testza.AssertEqual(t, int64(1), res.Value, "the last one stays")
		testza.AssertTrue(t, res.Since.Equal(at))
		// What becomes out of date meanwhile is computed once more.
		w.Refresh()
		close(release)
		time.Sleep(5 * time.Minute)
		testza.AssertEqual(t, int64(3), value(w))
		testza.AssertEqual(t, 3, r.run.count())
	})
}

func TestDataThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		var fails atomic.Bool
		fails.Store(true)
		r.run.script(func(_ context.Context, n int, _ plugin.DataCall) (string, error) {
			if fails.Load() {
				return "", &plugin.DataError{Message: "no luck"}
			}
			return fmt.Sprint(n), nil
		})
		w := r.watch(call("f", ""))
		synctest.Wait()
		testza.AssertEqual(t, plugin.DataResult{Error: "no luck", Version: w.Result().Version}, w.Result())
		time.Sleep(71 * time.Second) // after 10, 30 and 70 s
		testza.AssertEqual(t, 4, r.run.count())
		testza.AssertEqual(t, 1, len(r.warned), "the plugin's page says so once")
		testza.AssertEqual(t, "data function f failed: it answered with an error", r.warned[0], "its words may quote an object")
		fails.Store(false)
		time.Sleep(80 * time.Second)
		testza.AssertEqual(t, int64(5), value(w))
		testza.AssertEqual(t, "", w.Result().Error)
		time.Sleep(time.Hour)
		testza.AssertEqual(t, 5, r.run.count())

		fails.Store(true)
		at := time.Now()
		w.Refresh()
		time.Sleep(time.Second)
		res := w.Result()
		testza.AssertEqual(t, int64(5), res.Value, "the last good one stays")
		testza.AssertEqual(t, "no luck", res.Error)
		testza.AssertTrue(t, res.Since.Equal(at))
		time.Sleep(24 * time.Hour)
		testza.AssertTrue(t, r.run.count() < 5+24*12+10, "at most every 5 minutes: %d", r.run.count())
	})
}

// A plugin's functions are called one at a time, 10 a second, and half of the
// time at most.
func TestDataCallsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		for i := range 100 {
			defer r.watch(call("f", fmt.Sprintf(`{"n":%d}`, i))).Close()
		}
		time.Sleep(2500 * time.Millisecond)
		testza.AssertEqual(t, 30, r.run.count())
		time.Sleep(time.Minute)
		testza.AssertEqual(t, 100, r.run.count())
		synctest.Wait()
		testza.AssertEqual(t, 0, r.run.overlaps)

		r.run.script(func(ctx context.Context, n int, _ plugin.DataCall) (string, error) {
			time.Sleep(2 * time.Second)
			return fmt.Sprint(n), nil
		})
		testza.AssertNoError(t, r.Invalidate("p", "", nil))
		time.Sleep(20 * time.Second)
		testza.AssertEqual(t, 105, r.run.count(), "it rests for as long as it ran")
		time.Sleep(time.Minute)
		synctest.Wait()
		testza.AssertEqual(t, 1, len(r.warned))
		testza.AssertContains(t, r.warned[0], "wanted more often")
	})
}

func TestDataFloodOfInvalidations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		w := r.watch(call("f", ""))
		testza.AssertEqual(t, int64(1), value(w))
		for range 1000 {
			for i := range 100 {
				testza.AssertNoError(t, r.Invalidate("p", "", json.RawMessage(fmt.Sprintf(`{"n":%d}`, i))))
			}
			testza.AssertNoError(t, r.Invalidate("p", "f", nil))
			time.Sleep(10 * time.Millisecond)
			since := w.Result().Since // once: the next call may end meanwhile
			testza.AssertTrue(t, since.IsZero() || time.Since(since) < time.Second)
		}
		testza.AssertTrue(t, r.run.count() <= 41, "every 250 ms at most: %d in 10 s", r.run.count())
	})
}

func TestDataHasBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		var watches []*plugin.DataWatch
		for i := range 512 {
			watches = append(watches, r.watch(call("f", fmt.Sprintf(`{"n":%d}`, i))))
		}
		over := r.watch(call("f", `{"n":600}`))
		testza.AssertContains(t, over.Result().Error, "at most 512 results")
		over.Refresh()
		over.Close()
		time.Sleep(time.Minute)
		watches[7].Close()
		testza.AssertEqual(t, "", r.watch(call("f", `{"n":600}`)).Result().Error, "the one nobody reads makes room")
		for _, w := range watches {
			w.Close()
		}
		time.Sleep(2 * time.Minute)

		// Memory: 200 KiB each.
		r.run.script(func(_ context.Context, n int, _ plugin.DataCall) (string, error) {
			return `"` + strings.Repeat("x", 200<<10) + `"`, nil
		})
		var big []*plugin.DataWatch
		for i := range 200 {
			big = append(big, r.watch(call("big", fmt.Sprintf(`{"n":%d}`, i))))
		}
		time.Sleep(25 * time.Second)
		known, full := 0, 0
		for _, w := range big {
			res := w.Result()
			if res.Known {
				known++
			} else if strings.Contains(res.Error, "at most 32 MiB") {
				full++
			}
		}
		testza.AssertEqual(t, 32<<20/(200<<10+16), known)
		testza.AssertEqual(t, 200, known+full)
	})
}

func TestDataOfAPluginThatStopsAndIsLoadedAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		w := r.watch(call("f", ""))
		testza.AssertEqual(t, int64(1), value(w))
		r.run.script(func(ctx context.Context, _ int, _ plugin.DataCall) (string, error) {
			<-ctx.Done()
			return `"of the old one"`, nil
		})
		w.Refresh()
		synctest.Wait()
		r.RemovePlugin("p")
		synctest.Wait()
		testza.AssertFalse(t, w.Result().Known)
		time.Sleep(time.Minute)
		anew := &fakeRunner{answer: func(context.Context, int, plugin.DataCall) (string, error) { return `"new"`, nil }}
		r.SetPlugin("p", anew, func() string { return "" })
		testza.AssertEqual(t, "new", value(w))
		testza.AssertEqual(t, 0, len(r.warned), "that it was away is no trouble")

		anew.degraded[0]("plugin_data timed out")
		synctest.Wait()
		testza.AssertEqual(t, "the plugin was stopped: plugin_data timed out", w.Result().Unavailable)
		w.Refresh()
		time.Sleep(time.Hour)
		testza.AssertEqual(t, 1, anew.count())
		r.run.degraded[0]("the old one")
		testza.AssertContains(t, w.Result().Unavailable, "timed out")
	})
}

func TestDataAfterClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newFunctions(t)
		w := r.watch(call("f", ""))
		synctest.Wait()
		r.Close()
		w.Refresh()
		testza.AssertNoError(t, r.Invalidate("p", "", nil))
		w.Close()
		r.watch(call("g", "")).Close()
		time.Sleep(time.Hour)
		testza.AssertEqual(t, 1, r.run.count())
	})
}

// The real module, and what a data function may come to.
func TestDataFunctionsOfAGuest(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	ask := func(fn string, target *plugin.Target) (any, error) {
		out, err := r.Data(t.Context(), plugin.DataCall{Context: kindA, Fn: types.DataFunction{Name: fn}, Args: json.RawMessage(`{"ns":"default"}`), Target: target}, `{"unit":"GiB"}`)
		var v any
		_ = json.Unmarshal(out, &v)
		return v, err
	}
	got, err := ask("echo", cm)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]any{"calls": 1.0, "context": kindA, "contextName": "kind-a", "args": map[string]any{"ns": "default"}, "settings": map[string]any{"unit": "GiB"},
		"target": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "uid": "u1", "resourceVersion": "7"}}, got)
	got, err = ask("pods", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []any{map[string]any{"name": "web", "ns": "default"}}, got.(map[string]any)["pods"])

	_, err = ask("fail", nil)
	testza.AssertEqual(t, &plugin.DataError{Message: "no luck today"}, err)
	_, err = ask("nothing", nil)
	testza.AssertEqual(t, `the plugin's module has no data function "nothing"`, err.Error())
	for range 3 {
		_, err = ask("oversize", nil)
		testza.AssertErrorIs(t, err, plugin.ErrTooLarge)
	}
	for range 10 {
		_, err = ask("fail", nil)
	}
	active, _ := r.State()
	testza.AssertTrue(t, active, "what a function says is no failure of the plugin")

	_, err = ask("trap", nil)
	testza.AssertErrorIs(t, err, plugin.ErrDegraded)
	_, err = ask("echo", nil)
	testza.AssertTrue(t, plugin.NotRun(err))
	testza.AssertTrue(t, errors.Is(err, plugin.ErrDegraded))
}

func TestDataFunctionThatHangs(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	_, err := r.Data(t.Context(), plugin.DataCall{Context: kindA, Fn: types.DataFunction{Name: "loop", Timeout: "100ms"}, Args: json.RawMessage("{}")}, "")
	testza.AssertErrorIs(t, err, plugin.ErrDegraded)
	testza.AssertContains(t, err.Error(), "timed out after 100ms")
}

// Data functions that are always out of date leave the plugin's enricher its
// share.
func TestDataFunctionsLeaveTheEnricherItsShare(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-slow", "uid")}})
	rt := r.plugin(t, "slow", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	f := plugin.NewDataFunctions(t.Context())
	defer f.Close()
	f.SetPlugin("p", rt, func() string { return "" })
	for i := range 20 {
		w := f.Watch(call("echo", fmt.Sprintf(`{"n":%d}`, i)), func() {})
		defer w.Close()
	}
	st := r.load(t, "core.v1.pods", 100)
	waitFor(t, time.Minute, "every pod's cell", func() bool {
		_ = f.Invalidate("p", "", nil)
		return count(st, 100, "guest-slow/out", isUID) == 100
	})
}

// A module from before them loads and runs, and says what it lacks.
func TestModuleWithoutDataAndActions(t *testing.T) {
	r := plugin.NewWithoutExports(t.Context())
	_, err := r.Data(t.Context(), plugin.DataCall{}, "")
	testza.AssertErrorIs(t, err, plugin.ErrNoData)
	testza.AssertFalse(t, r.HasAction())
	_, err = r.Action(t.Context(), plugin.ActionCall{})
	testza.AssertTrue(t, plugin.NotRun(err))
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

// A data function that changes its plugin's settings, on which its result depends,
// would be called again for good.
func TestDataFunctionCannotChangeItsSettings(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	a.storage.Set("settings", `{"n":0}`)
	out, err := a.Data(t.Context(), plugin.DataCall{Context: kindA, Fn: types.DataFunction{Name: "restless"}}, "")
	testza.AssertNoError(t, err)
	for _, method := range []string{"settings.set", "storage.set", "storage.delete"} {
		testza.AssertContains(t, string(out), method+" refused: a data function does not change the plugin's settings")
	}
	settings, _ := a.storage.Get("settings")
	testza.AssertEqual(t, `{"n":0}`, settings)
}
