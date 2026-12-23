package app

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// BenchmarkWindow is what the CPU does for a frame of the whole window at 4K,
// with a sidebar of 300 custom kinds that is open, 100,000 pods and an object
// beside them. The budget is that of docs/NATIVE_PORT_PLAN.md 8.5: a p95 of
// 4 ms.
//
//	mise run native:bench
func BenchmarkWindow(b *testing.B) {
	cfg := uitest.Pods(100_000)
	cfg.Churn = 100
	m := uitest.New(b, map[string]synthetic.Config{"prod": cfg})
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(300, api) })
	r := open(b, m, 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool {
		return r.list != nil && r.list.T.Total() == 100_000 && !r.list.T.Provisional() && r.sh.Snapshot().KindsKnown
	})
	for _, row := range r.sh.Sidebar.Rows(r.sh.Snapshot()) {
		if !row.Open && row.GVR == "" {
			r.sh.Sidebar.Toggle(row.Key)
		}
	}
	pod := shell.ObjectID{GVR: synthetic.GVRPods, Namespace: "ns-001", Name: "pod-0000001"}
	for _, bench := range []struct {
		name  string
		setup func()
		step  func(i int)
	}{
		{"scroll", nil, func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/500%2]*20, false) }},
		{"scroll-beside", func() {
			r.sh.OpenObject(pod)
			r.toYAML()
		}, func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/500%2]*20, false) }},
		{"scroll-beside-overview", func() { r.choose(r.w, detail.Overview); r.reads(detail.Overview) }, func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/500%2]*20, false) }},
		{"redraw", nil, func(int) {}},
		{"palette", func() { r.openOverlay(r.w, overlay{kind: overPalette, palette: r.sh.OpenPalette(r.offered(r.w))}) }, func(i int) { r.overlay.palette.SetQuery([]string{"", "p", "po", "pod", "kind", "kind01"}[i%6]) }},
		{"places", func() { r.closeOverlay(r.w); r.sh.CloseObject() }, func(i int) {
			r.sh.OpenKind([]string{synthetic.GVRDeployments, synthetic.GVRPods}[i%2])
		}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			if bench.setup != nil {
				bench.setup()
			}
			r.frames(b, bench.step)
		})
	}
}

// frames reports what a frame costs after each step.
func (r *rig) frames(b *testing.B, step func(i int)) {
	r.settle()
	var build []time.Duration
	b.ResetTimer()
	for i := range b.N {
		step(i)
		r.w.InvalidateLayout()
		if r.w.FrameFn() {
			t := r.w.Timings()
			build = append(build, t.ViewGen+t.LayoutArrange+t.RenderBuild)
		}
	}
	slices.Sort(build)
	if n := len(build); n > 0 {
		b.ReportMetric(float64(build[n/2].Microseconds()), "µs-p50")
		b.ReportMetric(float64(build[n*95/100].Microseconds()), "µs-p95")
		b.ReportMetric(float64(build[n-1].Microseconds()), "µs-max")
	}
	b.ReportMetric(0, "ns/op")
}

// BenchmarkEvents is BenchmarkWindow for the page of 50,000 events, to which come
// 100 new ones a second.
func BenchmarkEvents(b *testing.B) {
	first := make([]uitest.Event, 50_000)
	write := func(i int, at time.Time) uitest.Event {
		e := uitest.Event{
			Name: fmt.Sprintf("pod-%07d.%d", i%10_000, i), Namespace: fmt.Sprintf("ns-%03d", i%3), Object: fmt.Sprintf("Pod/pod-%07d", i%10_000),
			Reason: []string{"Pulled", "Created", "Started", "BackOff"}[i%4], Message: "Back-off restarting failed container app in pod " + strconv.Itoa(i), Last: at,
		}
		if i%4 == 3 {
			e.Type = "Warning"
		}
		return e
	}
	for i := range first {
		first[i] = write(i, time.Now().Add(-time.Duration(i)*70*time.Millisecond))
	}
	m := uitest.New(b, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	events := m.Clusters["prod"].WriteEvents(first...)
	r := open(b, m, 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.sh.OpenKind(synthetic.GVREvents)
	r.until("the events", func() bool {
		return r.list != nil && r.list.T.Total() == len(first) && r.list.T.Status().Label == "Live"
	})
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for i := len(first); ; i++ {
			select {
			case <-tick.C:
				events.Put(write(i, time.Now()))
			case <-done:
				return
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	for _, bench := range []struct {
		name  string
		setup func()
		step  func(i int)
	}{
		{"follow", nil, func(int) { time.Sleep(time.Millisecond) }},
		{"scroll", nil, func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/500%2]*20, false) }},
		{"brush", nil, func(i int) { r.key([]gui.KeyCode{gui.KeyLeft, gui.KeyRight}[i/20%2], gui.ModShift) }},
		{"beside", func() {
			r.clearRange()
			r.followEvents(r.w)
			r.settle()
			r.key(gui.KeyDown, 0)
			r.key(gui.KeyEnter, 0)
			r.reads(detail.Overview)
		}, func(int) { time.Sleep(time.Millisecond) }},
	} {
		b.Run(bench.name, func(b *testing.B) {
			if bench.name == "brush" {
				r.w.SetFocus(eventsTime)
			}
			if bench.setup != nil {
				bench.setup()
			}
			r.frames(b, bench.step)
			b.ReportMetric(float64(r.list.T.Total()), "events")
		})
	}
}

// BenchmarkViewTable is BenchmarkWindow for a page with a table over all of the
// pods, and for the list of the same pods, which it may not take longer than.
func BenchmarkViewTable(b *testing.B) {
	cfg := uitest.Pods(100_000)
	cfg.Churn = 100
	r := openTabler(b, uitest.New(b, map[string]synthetic.Config{"prod": cfg}), strings.ReplaceAll(tablerTab, "[metadata.namespace]", "[]"), 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool { return r.list != nil && r.list.T.Total() == 100_000 && !r.list.T.Provisional() })
	notch := func(i int) { r.wheelAt(1920, 500, []float32{1, -1}[i/500%2]) }
	b.Run("list", func(b *testing.B) { r.frames(b, notch) })
	r.chosen[synthetic.GVRPods] = "pods"
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 0))
	r.sh.SetFull(true)
	r.see("The end")
	r.see("100,000 items")
	b.Run("table", func(b *testing.B) { r.frames(b, notch) })
	b.Run("table-redraw", func(b *testing.B) { r.frames(b, func(int) {}) })
}

// wheelAt turns the wheel by notches there, without easing, as a touchpad does.
func (r *rig) wheelAt(x, y, notches float32) {
	r.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: x, MouseY: y, ScrollY: -notches, ScrollPrecise: true})
}

// BenchmarkOpen is the time from the click on a row to the frame that has the
// content of its tab, over a list of 10,000 pods that change, without what a GPU
// does. The web app needs 4 to 14 ms.
func BenchmarkOpen(b *testing.B) {
	cfg := uitest.Pods(10_000)
	cfg.Churn, cfg.BareKinds = 100, 200
	r := open(b, uitest.New(b, map[string]synthetic.Config{"prod": cfg}), 1920, 1080)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(10_000)
	for _, bench := range []struct{ name, gvr, tab string }{
		{"overview", synthetic.GVRPods, detail.Overview}, {"events", synthetic.GVRPods, detail.Events}, {"yaml", synthetic.GVRPods, detail.YAML}, {"template", gvrBudgets, "pdb"},
	} {
		b.Run(bench.name, func(b *testing.B) {
			r.sh.OpenKind(bench.gvr)
			r.until("the rows", func() bool { return r.list != nil && r.sh.List().GVR == bench.gvr && r.list.T.Total() > 0 })
			r.chosen[bench.gvr] = bench.tab
			took := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := range b.N {
				id := r.nth(bench.gvr, i%200)
				if o := r.sh.Object(); o != nil && o.ID == id {
					continue
				}
				from := time.Now()
				r.sh.OpenObject(id)
				for r.page == nil || r.page.o.ID != id || r.held.page != nil || !settled(r.tab()) {
					if !r.w.FrameFn() {
						time.Sleep(50 * time.Microsecond)
					}
				}
				took = append(took, time.Since(from))
				time.Sleep(60 * time.Millisecond) // klados asks a cluster 50 times a second at the most
			}
			slices.Sort(took)
			if n := len(took); n > 0 {
				b.ReportMetric(float64(took[n/2].Microseconds())/1000, "ms-p50")
				b.ReportMetric(float64(took[n*95/100].Microseconds())/1000, "ms-p95")
			}
			b.ReportMetric(0, "ns/op")
		})
	}
}
