package chart

import (
	"fmt"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	core "github.com/Vilsol/klados/internal/ui/chart"
)

// BenchmarkCharts is a page of six at 4K, with five series of 2,000 samples each:
// a frame in which nothing changed, one for each move of the pointer (without
// a GPU), and one with new samples in a chart.
//
//	mise run native:bench
func BenchmarkCharts(b *testing.B) {
	var page []core.Data
	for i := range 6 {
		d := core.Data{Title: fmt.Sprint("Chart ", i), Unit: core.Cores, FromZero: true}
		for j := range 5 {
			d.Series = append(d.Series, series(fmt.Sprint("series-", j), 2000, 15, 0.1*float64(j+1), float64(i+j)))
		}
		page = append(page, d)
	}
	for _, c := range []struct {
		name string
		do   func(r *rig, i int)
	}{
		{"rest", func(*rig, int) {}},
		{"cursor", func(r *rig, i int) { r.charts[i%6].point(r.w, r.charts[i%6].px.gutter+float32(i%1800)) }},
		{"data", func(r *rig, i int) { r.charts[i%6].Set(page[i%6]) }},
	} {
		b.Run(c.name, func(b *testing.B) {
			r := open(b, 3840, 2160, page...)
			_, err := soft.NewRenderer(r.w, 1) // real texts
			testza.AssertNoError(b, err)
			r.settle()
			var took []time.Duration
			before := cpuTime()
			for i := range b.N {
				c.do(r, i)
				r.w.InvalidateLayout()
				r.w.FrameFn()
				t := r.w.Timings()
				took = append(took, t.ViewGen+t.LayoutArrange+t.RenderBuild)
			}
			b.ReportMetric(float64((cpuTime()-before).Microseconds())/float64(b.N), "cpu-µs/frame")
			slices.Sort(took)
			b.ReportMetric(float64(took[len(took)/2].Microseconds()), "µs-p50")
			b.ReportMetric(float64(took[len(took)*95/100].Microseconds()), "µs-p95")
			b.ReportMetric(0, "ns/op")
		})
	}
}

// cpuTime is what this process has worked, which other work on the machine does
// not change much.
func cpuTime() time.Duration {
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
