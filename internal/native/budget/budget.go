//go:build unix

// Package budget is for the tests that guard how fast the native client is and
// how much memory it takes (mise run native:budget), against limits.txt.
//
// What they measure has to hold on a machine that is busy with something else:
// allocations and draw commands do not know of it, and of times it is the best of
// many.
package budget

import (
	_ "embed"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

//go:embed limits.txt
var limits string

// Test skips t unless the budgets are measured in this run.
func Test(t testing.TB) {
	if os.Getenv("NATIVE_BUDGET") == "" {
		t.Skip("mise run native:budget")
	}
}

// Check fails t if got, in the unit that limits.txt has it in, is over the limit
// of what.
func Check(t testing.TB, what string, got float64) {
	t.Helper()
	for line := range strings.Lines(limits) {
		if f := strings.Fields(line); len(f) > 2 && f[0] == what {
			limit, err := strconv.ParseFloat(f[1], 64)
			if err != nil {
				t.Fatalf("limits.txt: %s", line)
			}
			if got > limit {
				t.Errorf("OVER BUDGET: %s took %.5g %s, and the limit is %.5g (internal/native/budget/limits.txt)", what, got, f[2], limit)
			} else {
				t.Logf("%-28s %9.5g of %6.5g %s", what, got, limit, f[2])
			}
			return
		}
	}
	t.Errorf("limits.txt has no %s: %.4g", what, got)
}

// Steps does step n times in each of some rounds and checks what one takes:
// what/ms is the time of the fastest of all, and what/cpu, what/allocs and
// what/KiB, which are of the whole process, are those of the round that took the
// least. A step says how long it took, by a clock of its own.
func Steps(t testing.TB, what string, rounds, n int, step func(i int) time.Duration) {
	t.Helper()
	inf := math.Inf(1)
	ms, used, allocs, size := inf, inf, inf, inf
	for round := range rounds {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		from := cpu()
		for i := range n {
			ms = min(ms, step(round*n+i).Seconds()*1000)
		}
		used = min(used, (cpu()-from).Seconds()*1000/float64(n))
		runtime.ReadMemStats(&after)
		allocs = min(allocs, float64(after.Mallocs-before.Mallocs)/float64(n))
		size = min(size, float64(after.TotalAlloc-before.TotalAlloc)/float64(n)/1024)
	}
	Check(t, what+"/ms", ms)
	Check(t, what+"/cpu", used)
	Check(t, what+"/allocs", allocs)
	Check(t, what+"/KiB", size)
}

// cpu is the time that the process has computed, which other processes make no
// longer than sharing a core and its caches does.
func cpu() time.Duration {
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// Heap is what is in use now, in MiB: the least of several looks, as work that is
// about to end holds some too.
func Heap() float64 {
	least := math.Inf(1)
	for range 10 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		least = min(least, float64(m.HeapAlloc)/(1<<20))
		time.Sleep(100 * time.Millisecond)
	}
	return least
}
