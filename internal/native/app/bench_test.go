package app

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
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
			r.until("the YAML", func() bool { return r.yaml.HasText() })
		}, func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/500%2]*20, false) }},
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
			r.settle()
			var build []time.Duration
			b.ResetTimer()
			for i := range b.N {
				bench.step(i)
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
		})
	}
}
