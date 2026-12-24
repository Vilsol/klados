package plugin_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
)

// steps is a plugin whose commands go on: it answers as told, and notes when it
// was called for what.
type steps struct {
	mu     sync.Mutex
	began  time.Time
	calls  []string
	answer func(ctx context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error)
}

func (s *steps) Action(ctx context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error) {
	s.mu.Lock()
	call := fmt.Sprintf("%s %s:%d", time.Since(s.began), c.Operation.ID, c.Operation.Step)
	if c.Operation.Cancel {
		call += " cancel"
	}
	s.calls = append(s.calls, call)
	s.mu.Unlock()
	return s.answer(ctx, c)
}

func (s *steps) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func goesOn(id string, next time.Duration) plugin.ActionAnswer {
	return plugin.ActionAnswer{Message: "going on", Operation: &plugin.OperationAnswer{ID: id, Next: next}}
}

// forGood is a plugin that never says that it is done.
func forGood(next time.Duration) *steps {
	return &steps{began: time.Now(), answer: func(_ context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error) {
		if c.Operation.Cancel {
			return plugin.ActionAnswer{Message: "cleaned up"}, nil
		}
		return goesOn("", next), nil
	}}
}

// followed is an operation, and what became of it.
type followed struct {
	plugin.OperationRun
	mu       sync.Mutex
	progress []plugin.OperationProgress
	ends     []string
}

func follow(id string, r plugin.ActionRunner) *followed {
	f := &followed{}
	f.OperationRun = plugin.OperationRun{
		ID: id, Runner: r, Call: plugin.ActionCall{ID: "drain", Context: kindA, Mutates: true, Writes: &plugin.Writes{}}, First: goesOn(id, time.Second),
		Check: func() (string, error) { return "", nil },
		Changed: func(p plugin.OperationProgress) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.progress = append(f.progress, p)
		},
		Ended: func(ans plugin.ActionAnswer, err error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.ends = append(f.ends, fmt.Sprintf("%s: %v", ans.Message, err))
		},
	}
	return f
}

func (f *followed) ended() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ends)
}

func (f *followed) changes() []plugin.OperationProgress {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.progress)
}

func TestOperationGoesOnUntilThePluginIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		half := 0.5
		r := &steps{began: time.Now()}
		r.answer = func(_ context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error) {
			switch c.Operation.Step {
			case 1:
				return plugin.ActionAnswer{Message: "half", Refresh: []string{"health"}, Operation: &plugin.OperationAnswer{ID: "another", Fraction: &half}}, nil
			case 2:
				return goesOn("", 5*time.Second), nil
			}
			return plugin.ActionAnswer{Message: "done"}, nil
		}
		f := follow("o1", r)
		plugin.NewOperations().Start(t.Context(), f.OperationRun)
		testza.AssertEqual(t, []plugin.OperationProgress{{Steps: 1, Message: "going on"}}, f.changes(), "the first call is told at once")
		time.Sleep(time.Minute)
		synctest.Wait()
		// A step without a delay comes a second later; the id stays the first one.
		testza.AssertEqual(t, []string{"1s o1:1", "2s o1:2", "7s o1:3"}, r.seen())
		testza.AssertEqual(t, []string{"done: <nil>"}, f.ended())
		testza.AssertEqual(t, []plugin.OperationProgress{
			{Steps: 1, Message: "going on"}, {Steps: 2, Message: "half", Fraction: &half, Refresh: []string{"health"}}, {Steps: 3, Message: "going on"},
		}, f.changes())
	})
}

func TestOperationIsCancelledBetweenSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &steps{began: time.Now()}
		r.answer = func(ctx context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error) {
			if c.Operation.Cancel {
				return plugin.ActionAnswer{Message: "cleaned up"}, nil
			}
			time.Sleep(3 * time.Second)
			testza.AssertNoError(t, ctx.Err(), "the step in progress is not stopped")
			return goesOn("", time.Hour), nil
		}
		f, o := follow("o1", r), plugin.NewOperations()
		o.Start(t.Context(), f.OperationRun)
		time.Sleep(2 * time.Second)
		for range 2 {
			go func() { testza.AssertTrue(t, o.Cancel("o1")) }()
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		testza.AssertEqual(t, []string{"1s o1:1", "4s o1:2 cancel"}, r.seen())
		testza.AssertEqual(t, []string{"cleaned up: it was cancelled"}, f.ended())
		testza.AssertFalse(t, o.Cancel("o1"), "it ended")
	})
}

func TestOperationThatIsDoneAsItIsCancelledIsDone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &steps{began: time.Now(), answer: func(context.Context, plugin.ActionCall) (plugin.ActionAnswer, error) {
			time.Sleep(3 * time.Second)
			return plugin.ActionAnswer{Message: "done"}, nil
		}}
		f, o := follow("o1", r), plugin.NewOperations()
		o.Start(t.Context(), f.OperationRun)
		time.Sleep(2 * time.Second)
		o.Cancel("o1")
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{"done: <nil>"}, f.ended())
	})
}

func TestOperationHasAnEnd(t *testing.T) {
	for name, c := range map[string]struct {
		next time.Duration
		why  string
		last string
	}{
		"steps": {0, "it took more than 1000 steps", "16m39s o1:1000 cancel"},
		"time":  {10 * time.Minute, "it took longer than 30 minutes", "30m0s o1:4 cancel"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := forGood(c.next)
				f := follow("o1", r)
				plugin.NewOperations().Start(t.Context(), f.OperationRun)
				time.Sleep(2 * time.Hour)
				synctest.Wait()
				testza.AssertEqual(t, []string{"cleaned up: " + c.why}, f.ended())
				calls := r.seen()
				testza.AssertEqual(t, c.last, calls[len(calls)-1])
			})
		})
	}
}

// A plugin's operations have one step at a time, and leave it as much time as
// they take.
func TestOperationsLeaveThePluginTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		busy := 0
		r := &steps{began: time.Now()}
		r.answer = func(context.Context, plugin.ActionCall) (plugin.ActionAnswer, error) {
			busy++
			testza.AssertEqual(t, 1, busy)
			time.Sleep(4 * time.Second)
			busy--
			return goesOn("", 0), nil
		}
		o := plugin.NewOperations()
		for i := range 2 {
			o.Start(t.Context(), follow(fmt.Sprint("o", i), r).OperationRun)
		}
		time.Sleep(20 * time.Second)
		var at []string
		for _, c := range r.seen() {
			when, _, _ := strings.Cut(c, " ")
			at = append(at, when)
		}
		testza.AssertEqual(t, []string{"1s", "9s", "17s"}, at)
		o.Close()()
	})
}

func TestOperationsAreFew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o, r := plugin.NewOperations(), forGood(time.Minute)
		start := func(id string, r plugin.ActionRunner) *followed {
			f := follow(id, r)
			o.Start(t.Context(), f.OperationRun)
			synctest.Wait()
			return f
		}
		for i := range 4 {
			testza.AssertEqual(t, 0, len(start(fmt.Sprint("a", i), r).ended()))
		}
		testza.AssertEqual(t, []string{"cleaned up: the plugin already runs 4 operations"}, start("a4", r).ended())
		testza.AssertEqual(t, []string{"0s a4:1 cancel"}, r.seen())
		for i := range 12 {
			if i%4 == 0 {
				r = forGood(time.Minute)
			}
			testza.AssertEqual(t, 0, len(start(fmt.Sprint("b", i), r).ended()))
		}
		testza.AssertEqual(t, []string{"cleaned up: plugins already run 16 operations"}, start("c", forGood(time.Minute)).ended())
		o.Cancel("a0")
		synctest.Wait()
		testza.AssertEqual(t, 0, len(start("d", forGood(time.Minute)).ended()), "there is room again")
		o.Close()()
	})
}

func TestOperationDoesNotOutliveItsPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in := &steps{began: time.Now(), answer: func(ctx context.Context, _ plugin.ActionCall) (plugin.ActionAnswer, error) {
			<-ctx.Done()
			return goesOn("", 0), nil
		}}
		between, other := forGood(time.Hour), forGood(time.Hour)
		o := plugin.NewOperations()
		a, b, c := follow("a", in), follow("b", between), follow("c", other)
		b.First.Operation.Next = time.Hour
		for _, f := range []*followed{a, b, c} {
			o.Start(t.Context(), f.OperationRun)
		}
		time.Sleep(2 * time.Second)
		reloaded := errors.New("the plugin was reloaded")
		o.RemovePlugin(in, reloaded)()
		o.RemovePlugin(between, reloaded)()
		testza.AssertEqual(t, []string{": the plugin was reloaded"}, a.ended())
		testza.AssertEqual(t, []string{": the plugin was reloaded"}, b.ended())
		testza.AssertEqual(t, 0, len(c.ended()))
		testza.AssertEqual(t, []string{"1s a:1"}, in.seen(), "a plugin that goes is not asked to clean up")
		testza.AssertEqual(t, 0, len(between.seen()))

		o.Close()()
		testza.AssertEqual(t, []string{": klados is closing"}, c.ended())
		d := follow("d", other)
		o.Start(t.Context(), d.OperationRun)
		synctest.Wait()
		testza.AssertEqual(t, []string{": klados is closing"}, d.ended())
		time.Sleep(time.Hour)
		testza.AssertEqual(t, 1, len(other.seen()))
	})
}

// What an operation came to is noted before klados ends.
func TestOperationsWaitForWhoIsToldOfTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o := plugin.NewOperations()
		noted := false
		run := follow("a", &steps{began: time.Now(), answer: func(context.Context, plugin.ActionCall) (plugin.ActionAnswer, error) {
			return plugin.ActionAnswer{Message: "done"}, nil
		}}).OperationRun
		run.Ended = func(plugin.ActionAnswer, error) {
			time.Sleep(time.Minute)
			noted = true
		}
		o.Start(t.Context(), run)
		time.Sleep(10 * time.Second)
		o.Close()()
		testza.AssertTrue(t, noted)
	})
}

// When its cluster is gone the plugin still hears of it, and can write nothing.
func TestOperationWhoseClusterGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := forGood(time.Hour)
		answer := r.answer
		f, o := follow("o1", r), plugin.NewOperations()
		r.answer = func(ctx context.Context, c plugin.ActionCall) (plugin.ActionAnswer, error) {
			if c.Operation.Cancel {
				testza.AssertNoError(t, ctx.Err())
				_, open := c.Writes.Continue()
				testza.AssertFalse(t, open)
			}
			return answer(ctx, c)
		}
		ctx, cancel := context.WithCancelCause(t.Context())
		o.Start(ctx, f.OperationRun)
		time.Sleep(5 * time.Second)
		cancel(errors.New("the cluster was disconnected"))
		synctest.Wait()
		testza.AssertEqual(t, []string{"cleaned up: the cluster was disconnected"}, f.ended())
	})
}

func TestOperationWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := forGood(0)
		f, o := follow("o1", r), plugin.NewOperations()
		var mu sync.Mutex
		waits, end := "the cluster does not answer", error(nil)
		f.Check = func() (string, error) {
			mu.Lock()
			defer mu.Unlock()
			return waits, end
		}
		o.Start(t.Context(), f.OperationRun)
		time.Sleep(10*time.Second + 100*time.Millisecond)
		testza.AssertEqual(t, 0, len(r.seen()))
		testza.AssertEqual(t, "the cluster does not answer", f.changes()[len(f.changes())-1].Waits)
		mu.Lock()
		waits = ""
		mu.Unlock()
		time.Sleep(500 * time.Millisecond)
		testza.AssertEqual(t, []string{"10.5s o1:1"}, r.seen())
		testza.AssertEqual(t, "", f.changes()[len(f.changes())-1].Waits)
		mu.Lock()
		end = errors.New("read-only")
		mu.Unlock()
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{"cleaned up: read-only"}, f.ended())
		testza.AssertEqual(t, 2, len(r.seen()))
	})
}

// A plugin that was busy did not run the step: it comes again.
func TestOperationOfABusyPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &steps{began: time.Now()}
		r.answer = func(context.Context, plugin.ActionCall) (plugin.ActionAnswer, error) {
			if len(r.seen()) < 3 {
				return plugin.ActionAnswer{}, plugin.NotRunForTest(context.DeadlineExceeded)
			}
			return plugin.ActionAnswer{Message: "done"}, nil
		}
		f := follow("o1", r)
		plugin.NewOperations().Start(t.Context(), f.OperationRun)
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{"1s o1:1", "2s o1:1", "3s o1:1"}, r.seen())
		testza.AssertEqual(t, []string{"done: <nil>"}, f.ended())
	})
}

func TestOperationThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &steps{began: time.Now(), answer: func(context.Context, plugin.ActionCall) (plugin.ActionAnswer, error) {
			return plugin.ActionAnswer{}, plugin.ErrDegraded
		}}
		f := follow("o1", r)
		plugin.NewOperations().Start(t.Context(), f.OperationRun)
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{": plugin is degraded"}, f.ended())
	})
}

// The SDK's side of an operation, called as Operations does.
func TestOperationOfTheSDK(t *testing.T) {
	r := newActionRig(t, map[string][]string{"core.v1.pods": {"delete"}}, plugin.Limits{}, nil)
	call := plugin.ActionCall{ID: "work", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"pods": []any{"a", "b", "c"}}}
	step := func(c plugin.ActionCall, n int, cancel bool) (plugin.ActionAnswer, error) {
		if n > 0 {
			c.Operation = &plugin.OperationStep{Step: n, Cancel: cancel}
		}
		return r.Action(t.Context(), c)
	}
	third := func(n float64) *float64 { return new(n / 3) }
	for n, want := range []plugin.ActionAnswer{
		{Message: "after a", Refresh: []string{"echo"}, Operation: &plugin.OperationAnswer{Fraction: third(1)}},
		{Message: "after b", Refresh: []string{"echo"}, Operation: &plugin.OperationAnswer{Fraction: third(2)}},
		{Message: "all is done", Data: map[string]any{"pods": int64(3)}},
		{Failed: true, Message: `the operation "work" has nothing to do`},
	} {
		got, err := step(call, n, false)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, got, n)
	}
	testza.AssertEqual(t, []string{"k8s.delete default/a", "k8s.delete default/b", "k8s.delete default/c"}, noted(call.Writes))

	// Two at once do not mix, and one that is cancelled is forgotten.
	other := call
	other.Invocation = "invocation-number-2"
	for _, c := range []plugin.ActionCall{call, other} {
		_, err := step(c, 0, false)
		testza.AssertNoError(t, err)
	}
	got, _ := step(call, 1, true)
	testza.AssertEqual(t, plugin.ActionAnswer{Message: "stopped with 2 left"}, got)
	got, _ = step(call, 2, false)
	testza.AssertTrue(t, got.Failed)
	got, _ = step(other, 1, false)
	testza.AssertEqual(t, "after b", got.Message)

	call.Args = nil
	got, _ = step(call, 0, false)
	testza.AssertEqual(t, plugin.ActionAnswer{Failed: true, Message: "there is nothing to do"}, got)
}

func TestOperationAnswersThatAreWrong(t *testing.T) {
	for answer, want := range map[string]string{
		`{"status":"running"}`: "",
		`{"status":"running","operation":{"fraction":7,"next":"-1h"}}`:               "",
		`{"status":"running","operation":{"next":"soon"}}`:                           `the next step in "soon"`,
		`{"status":"running","operation":{"fraction":"half"}}`:                       "no valid JSON",
		`{"status":"running","operation":{"id":"` + strings.Repeat("x", 300) + `"}}`: "an operation id of more than 256 bytes",
	} {
		got, err := plugin.ParseAnswer([]byte(answer))
		if want != "" {
			testza.AssertContains(t, fmt.Sprint(err), want)
			continue
		}
		testza.AssertNoError(t, err)
		testza.AssertNotNil(t, got.Operation)
		if f := got.Operation.Fraction; f != nil {
			testza.AssertEqual(t, 1.0, *f)
		}
	}
}

// A step that does not return is stopped, and its operation with it.
func TestOperationThatNeverReturns(t *testing.T) {
	r := newActionRig(t, map[string][]string{"core.v1.pods": {"delete"}}, plugin.Limits{CommandTimeout: time.Second}, nil)
	call := plugin.ActionCall{ID: "work", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"pods": []any{"a", "loop", "b"}}}
	first, err := r.Action(t.Context(), call)
	testza.AssertNoError(t, err)
	f := follow("o1", r)
	f.Call, f.First = call, first
	over := make(chan string, 1)
	f.Ended = func(_ plugin.ActionAnswer, err error) { over <- err.Error() }
	o := plugin.NewOperations()
	o.Start(t.Context(), f.OperationRun)
	testza.AssertContains(t, <-over, "plugin_action timed out after 1s")
	testza.AssertEqual(t, []string{"k8s.delete default/a"}, noted(call.Writes))
	active, _ := r.State()
	testza.AssertFalse(t, active)
}

// A step is stopped in the middle of a write: it was sent, and has no answer.
func TestOperationIsStoppedInTheMiddleOfAWrite(t *testing.T) {
	r := newActionRig(t, map[string][]string{"core.v1.pods": {"delete"}}, plugin.Limits{}, nil)
	call := plugin.ActionCall{ID: "work", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"pods": []any{"a", "b", "c"}}}
	first, err := r.Action(t.Context(), call)
	testza.AssertNoError(t, err)
	sent := make(chan struct{})
	r.k8s.mu.Lock()
	r.k8s.answer = func(ctx context.Context, _ string) error {
		testza.AssertNoError(t, plugin.LetOut(ctx))
		close(sent)
		<-ctx.Done()
		return ctx.Err()
	}
	r.k8s.mu.Unlock()
	f, o := follow("o1", r), plugin.NewOperations()
	f.Call, f.First = call, first
	o.Start(t.Context(), f.OperationRun)
	<-sent
	wait := o.RemovePlugin(r, errors.New("the plugin was reloaded"))
	testza.AssertNoError(t, r.Close())
	wait()
	testza.AssertEqual(t, []string{": the plugin was reloaded"}, f.ended())
	list := call.Writes.Close()
	testza.AssertEqual(t, 2, len(list))
	testza.AssertTrue(t, list[1].Sent)
	testza.AssertNotNil(t, list[1].Err)
}
