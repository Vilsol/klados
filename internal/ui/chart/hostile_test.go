package chart

import (
	"math"
	"runtime/debug"
	"testing"
	"time"
)

// Whoever writes a plugin, or what Prometheus reads, has the values. An axis is
// drawn on the UI goroutine.
func TestAxesOfExtremeValues(t *testing.T) {
	debug.SetMemoryLimit(1 << 30)
	far := []float64{0, 1, -1, 1e-300, 1e15, 1e16, 1e17, -1e17, 1e18, 1e19, 1e300, -1e300, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64}
	done := make(chan string, 1)
	go func() {
		for _, unit := range []Unit{"", Cores, Bytes, Ratio} {
			for _, v := range far {
				for _, by := range []float64{0, 1, 16, 1e3, v / 10, math.Abs(v), math.Nextafter(v, math.Inf(1)) - v} {
					c := New(Data{Kind: Line, Unit: unit, Series: []Series{{Points: []Point{{1, v}, {2, v + by}, {3, v}}}}})
					values := c.Values(Range{1, 3}, func(int) bool { return false })
					if n := len(unit.Ticks(values, 5)); n > 8 {
						done <- "too many ticks"
						return
					}
					if n := len(TimeTicks(Range{v, v + by}, 5, time.UTC)); n > 8 {
						done <- "too many times"
						return
					}
				}
			}
		}
		done <- ""
	}()
	select {
	case why := <-done:
		if why != "" {
			t.Fatal(why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it does not end")
	}
}
