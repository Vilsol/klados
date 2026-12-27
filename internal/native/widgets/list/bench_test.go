package list

import (
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	core "github.com/Vilsol/klados/internal/ui/list"
)

// frames times each frame's build (view, layout and render list; what a GPU
// does with it is not in here), and counts what it allocates.
type frames struct {
	*rig
	build  []time.Duration
	before runtime.MemStats
	cpu    time.Duration
}

func (f *frames) start() {
	runtime.ReadMemStats(&f.before)
	f.cpu = cpu()
}

func (f *frames) draw() {
	if f.w.FrameFn() {
		t := f.w.Timings()
		f.build = append(f.build, t.ViewGen+t.LayoutArrange+t.RenderBuild)
	}
}

func (f *frames) report(b *testing.B) {
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	n := float64(max(len(f.build), 1))
	slices.Sort(f.build)
	if len(f.build) > 0 {
		b.ReportMetric(float64(f.build[len(f.build)/2].Microseconds()), "µs-p50")
		b.ReportMetric(float64(f.build[len(f.build)*95/100].Microseconds()), "µs-p95")
		b.ReportMetric(float64(f.build[len(f.build)-1].Microseconds()), "µs-max")
	}
	b.ReportMetric(float64(after.Mallocs-f.before.Mallocs)/n, "mallocs/frame")
	b.ReportMetric(float64(after.TotalAlloc-f.before.TotalAlloc)/n/1024, "KiB/frame")
	b.ReportMetric(float64((cpu()-f.cpu).Microseconds())/n, "cpu-µs/frame")
	b.ReportMetric(float64(len(f.w.Renderers())), "commands")
	b.ReportMetric(0, "ns/op")
}

func cpu() time.Duration {
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// spark has a line of five minutes for every row.
type spark struct{}

func (spark) Cell(rec *realtime.Record) core.Cell {
	c := core.Cell{Kind: core.Spark, Text: "120m", Line: make([]float32, 0, 42)}
	for i := range 21 {
		c.Line = append(c.Line, float32(i)/20, float32((int(rec.UID[len(rec.UID)-1])+i*i)%10)/10)
	}
	return c
}

// BenchmarkList is the list at 4K against the budgets of
// docs/NATIVE_PORT_PLAN.md 8.5: build p95 of 4 ms while scrolling, and nothing
// at rest. Allocations are the whole process', so those of a list alone show
// at rest at the source.
//
//	mise run native:bench
func BenchmarkList(b *testing.B) {
	for _, source := range []struct{ name, spec string }{
		{"quiet", "pods=100000,churn=0"}, {"churn", "pods=100000,churn=1000"},
	} {
		b.Run(source.name, func(b *testing.B) {
			e := startEngine(b, source.spec)
			open := func(b *testing.B) *frames {
				r := openList(b, e, synthetic.GVRPods, 3840, 2160)
				_, err := soft.NewRenderer(r.w, 1)
				testza.AssertNoError(b, err)
				r.l.T.SetRowHeight(look.ListRowCompact.Px())
				r.until("the rows", func() bool { return r.l.T.Total() > 90000 && !r.l.T.Provisional() })
				r.w.TestRender(nil)
				for range 20 {
					r.l.T.ScrollBy(3*float64(look.ListRowCompact.Px()), false)
					r.w.TestRender(nil)
				}
				return &frames{rig: r}
			}
			// 200 rows a frame down the list and back, as the spike's test.
			jump := func(b *testing.B, f *frames) {
				step := 200 * float64(look.ListRowCompact.Px())
				b.ResetTimer()
				f.start()
				for range b.N {
					if top := f.l.T.Top(); (step > 0 && top == f.l.T.MaxTop()) || (step < 0 && top == 0) {
						step = -step
					}
					f.l.T.ScrollBy(step, false)
					f.w.InvalidateLayout()
					f.draw()
				}
				f.report(b)
			}
			b.Run("jump", func(b *testing.B) { jump(b, open(b)) })
			// With what each pod used, in two columns.
			b.Run("jump-usage", func(b *testing.B) {
				f := open(b)
				l := *f.l.T.Layout()
				for _, id := range []string{"CPU", "Memory"} {
					l.Shown = append(slices.Clone(l.Shown), core.Column{ID: id, Title: id, Type: resource.RenderUsage, Width: 170, Align: resource.AlignRight, From: spark{}})
				}
				f.l.T.SetLayout(l)
				jump(b, f)
			})
			// The wheel turned all the time.
			b.Run("wheel", func(b *testing.B) {
				f := open(b)
				body := f.shape("list:body-main")
				b.ResetTimer()
				f.start()
				for i := range b.N {
					if i%4 == 0 {
						f.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: body.X + 50, MouseY: body.Y + 50, ScrollY: -3})
					}
					f.draw()
					time.Sleep(2 * time.Millisecond) // the wheel eases by the clock
				}
				f.report(b)
			})
			// The same picture again.
			b.Run("redraw", func(b *testing.B) {
				f := open(b)
				b.ResetTimer()
				f.start()
				for range b.N {
					f.w.InvalidateLayout()
					f.draw()
				}
				f.report(b)
			})
			// Nobody touches it, for five seconds: sorted by what changes, and
			// by what does not.
			for _, by := range []string{"Restarts", "Name"} {
				b.Run("rest-by-"+by, func(b *testing.B) {
					f := open(b)
					f.sort(by)
					for range 100 {
						f.draw()
						time.Sleep(5 * time.Millisecond)
					}
					f.build = nil
					b.ResetTimer()
					f.start()
					was, end := cpu(), time.Now().Add(5*time.Second)
					for time.Now().Before(end) {
						f.draw()
						time.Sleep(16 * time.Millisecond)
					}
					used := cpu() - was
					drawn := len(f.build)
					f.report(b)
					b.ReportMetric(float64(drawn)/5, "frames/s")
					b.ReportMetric(used.Seconds()/5*100, "%cpu")
				})
			}
		})
	}
}
