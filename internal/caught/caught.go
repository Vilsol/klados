// Package caught keeps a panic to the part of klados it happens in. Every
// goroutine that works on what comes from a cluster, a plugin, a file or the user
// has one of these at its start, and its part says that it failed: a list its
// status, a request its error, a tab a text in its place. What nobody else can say
// goes to OnPanic.
//
// It is for what can fail alone. A panic that leaves an invariant of the process
// broken, or would have klados show or write wrong data, is not to be caught.
//
// Under go test nothing is caught, so that a mistake fails the test that finds it,
// unless a test says that it panics on purpose (Expect).
package caught

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vilsol/slox"
)

// Err is what became of something that panicked, for the user.
var Err = errors.New("klados failed at this because of a mistake in klados itself. Its log says where")

// Panic, deferred, ends a panic: it logs where it was, and gives failed Err. With a
// nil failed, whoever listens to OnPanic is told of where, which completes "klados
// failed at …".
func Panic(ctx context.Context, where string, failed func(error)) {
	if !Stops() {
		return
	}
	r := recover()
	if r == nil {
		return
	}
	Log(ctx, where, r)
	if failed != nil {
		failed(Err)
		return
	}
	tell(where)
}

func tell(where string) {
	if fn := told.Load(); fn != nil {
		(*fn)(where)
	}
}

// Do is what fn returns, or Err if it panicked.
func Do[T any](ctx context.Context, where string, fn func() (T, error)) (v T, err error) {
	defer Panic(ctx, where, func(failed error) { err = failed })
	return fn()
}

// Loop runs fn, which lasts until ctx ends, and again after a panic: at once, and
// then a little later each time, unless fn went well for a minute. fn must be able to
// begin anew. If that does not help, OnPanic is told.
func Loop(ctx context.Context, where string, fn func()) {
	for wait := time.Duration(0); ; wait = min(2*wait+100*time.Millisecond, time.Minute) {
		panicked, began := false, time.Now()
		func() {
			defer Panic(ctx, where, func(error) { panicked = true })
			fn()
		}()
		if !panicked {
			return
		}
		if time.Since(began) > time.Minute {
			wait = 0
		}
		if wait > 0 {
			tell(where)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Group is a sync.WaitGroup for the helpers of a goroutine: a panic of one of them
// becomes one of that goroutine, in Wait, and is caught where that has its net.
type Group struct {
	wg       sync.WaitGroup
	panicked atomic.Bool
}

func (g *Group) Go(ctx context.Context, where string, fn func()) {
	g.wg.Go(func() {
		defer Panic(ctx, where, func(error) { g.panicked.Store(true) })
		fn()
	})
}

func (g *Group) Wait() {
	g.wg.Wait()
	if g.panicked.Load() {
		panic(logged{})
	}
}

// logged is the panic of a Group, whose cause was logged.
type logged struct{}

var (
	told atomic.Pointer[func(where string)]

	mu   sync.Mutex
	seen = map[string]int{}
)

// OnPanic has fn told of what failed where nothing else says so. It runs on the
// goroutine that panicked.
func OnPanic(fn func(where string)) {
	if fn == nil {
		told.Store(nil)
		return
	}
	told.Store(&fn)
}

// Log logs a panic, from a function that is deferred: with its stack the first time
// that one comes from its line, then only how many there were, more and more
// seldom. A panic's value may quote the object that caused it, so only its type is
// logged, or the text of a runtime error, which quotes nothing.
func Log(ctx context.Context, where string, r any) {
	if _, ok := r.(logged); ok {
		return
	}
	expected.caught.Add(1)
	what := fmt.Sprintf("%T", r)
	if re, ok := r.(runtime.Error); ok {
		what = re.Error()
	}
	at := origin()
	mu.Lock()
	seen[at]++
	n := seen[at]
	mu.Unlock()
	switch {
	case n == 1:
		slox.Error(ctx, "klados caught a panic", "in", where, "panic", what, "at", at, "stack", string(debug.Stack()))
	case bits.OnesCount(uint(n)) == 1:
		slox.Error(ctx, "klados caught a panic again", "in", where, "panic", what, "at", at, "times", n)
	}
}

// origin is the line that panicked, as far as it is not the runtime's.
func origin() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	at, panicking := "unknown", false
	for {
		f, more := frames.Next()
		inRuntime := strings.HasPrefix(f.Function, "runtime.")
		if panicking && !inRuntime {
			return fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		panicking = panicking || f.Function == "runtime.gopanic"
		if !more {
			return at
		}
	}
}

var expected struct{ tests, caught atomic.Int64 }

// Stops says whether panics are caught.
func Stops() bool { return expected.tests.Load() > 0 || !testing.Testing() }

// Expect has panics caught until the test is over, as outside of go test, and
// returns how many there were since.
func Expect(t interface{ Cleanup(func()) }) (count func() int) {
	expected.tests.Add(1)
	mu.Lock()
	clear(seen) // each test has its own log
	mu.Unlock()
	t.Cleanup(func() { expected.tests.Add(-1) })
	before := expected.caught.Load()
	return func() int { return int(expected.caught.Load() - before) }
}
