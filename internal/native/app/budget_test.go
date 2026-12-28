//go:build unix

package app

import (
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/budget"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// From the start of the services to the frame with the list of clusters. The
// process before that, and a screen, are in native:startup.
func TestBudget_Start(t *testing.T) {
	budget.Test(t)
	budget.Steps(t, "start", 5, 2, func(int) time.Duration {
		m := uitest.New(t, two())
		from := time.Now()
		r := open(t, m, 1920, 1080)
		_, err := soft.NewRenderer(r.w, 1)
		testza.AssertNoError(t, err)
		r.w.InvalidateLayout()
		r.w.FrameFn()
		took := time.Since(from)
		testza.AssertTrue(t, r.sh.Place().Context == "")
		r.close()
		return took
	})
}

// A list of 100,000 pods in a window at 4K, and pages over it.
func TestBudget_List(t *testing.T) {
	budget.Test(t)
	const pods = 100_000
	r := open(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(pods)}), 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(t, err)
	before := budget.Heap()
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool {
		return r.list != nil && r.list.T.Total() == pods && !r.list.T.Provisional() && r.sh.Snapshot().KindsKnown
	})
	budget.Check(t, "list/heap", budget.Heap()-before)

	frame := func() time.Duration {
		r.w.InvalidateLayout()
		r.w.FrameFn()
		took := r.w.Timings()
		return took.ViewGen + took.LayoutArrange + took.RenderBuild
	}
	budget.Steps(t, "list/scroll", 8, 100, func(i int) time.Duration {
		r.list.T.ScrollBy([]float64{100, -100}[i/100%2]*20, false)
		return frame()
	})
	budget.Check(t, "list/scroll/commands", float64(len(r.w.Renderers())))
	budget.Steps(t, "list/redraw", 8, 100, func(int) time.Duration { return frame() })

	// A slider on the page of the components is dragged, and the list gets another size.
	r.setTheme(r.w, "dark") // no system says which one it has
	step := func(i int) float64 { return float64(look.ButtonPadX.Least + float32(i%40)) }
	budget.Steps(t, "sizes/list", 4, 40, func(i int) time.Duration {
		from := time.Now()
		testza.AssertNoError(t, r.setSize(r.w, look.ButtonPadX, step(i)))
		testza.AssertTrue(t, r.w.FrameFn())
		return time.Since(from)
	})
	r.openSettings("", prefs.Components)
	r.toComponent(foundComponent{Component: look.ButtonPadX.Of})
	r.settle()
	budget.Steps(t, "sizes/drag", 4, 40, func(i int) time.Duration {
		from := time.Now()
		testza.AssertNoError(t, r.size(r.w, look.ButtonPadX, step(i)))
		testza.AssertTrue(t, r.w.FrameFn())
		return time.Since(from)
	})
	r.toComponent(foundComponent{Component: look.ListPadX.Of})
	r.settle()
	budget.Steps(t, "sizes/demo", 4, 40, func(i int) time.Duration {
		from := time.Now()
		testza.AssertNoError(t, r.size(r.w, look.ListPadX, step(i)))
		testza.AssertTrue(t, r.w.FrameFn())
		return time.Since(from)
	})
	r.resetAllSizes(r.w)
	r.sh.ClosePage()
	r.settle()

	for _, tab := range []string{detail.Overview, detail.YAML} {
		r.chosen[synthetic.GVRPods] = tab
		budget.Steps(t, "open/"+tab, 6, 10, func(i int) time.Duration {
			id := r.nth(synthetic.GVRPods, i)
			from := time.Now()
			r.sh.OpenObject(id)
			for r.page == nil || r.page.o.ID != id || r.held.page != nil || !settled(r.tab()) {
				if time.Since(from) > patience {
					t.Fatalf("waited in vain for the %s of %s", tab, id)
				}
				if !r.w.FrameFn() {
					time.Sleep(50 * time.Microsecond)
				}
			}
			took := time.Since(from)
			time.Sleep(60 * time.Millisecond) // klados asks a cluster 50 times a second at the most
			return took
		})
	}
	// A list and a watch, whatever happened since.
	asked := slices.DeleteFunc(r.m.Clusters["prod"].Asked(), func(q string) bool { return q != "GET /api/v1/pods" })
	budget.Check(t, "list/requests", float64(len(asked)))
}
