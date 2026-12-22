package panel

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	rtsource "github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// podTab reads about what a pod's detail tab does.
const podTab = `let: {ready: "status.?containerStatuses.orValue([]).filter(c, c.ready).size()"}
blocks:
  - text: "${metadata.resourceVersion}"
  - fields:
      items:
        - {label: Phase, value: {badge: status.phase, tone: "toneOf(status.phase)"}}
        - {label: Ready, value: {text: "string(let.ready) + ' of ' + string(size(spec.containers))"}}
        - {label: Node, value: {ref: "ref('core.v1.nodes', '', spec.nodeName)"}}
        - {label: Address, value: {text: "status.?podIP.orValue('none')"}}
        - {label: Age, value: {time: metadata.creationTimestamp}}
        - {label: Labels, value: {labels: metadata.labels}}
  - table:
      rows: "status.?conditions.orValue([])"
      columns:
        - {label: Type, value: {text: row.type}}
        - {label: Status, value: {badge: row.status}}
  - table:
      rows: spec.containers
      columns:
        - {label: Name, value: {text: row.name}}
        - {label: Image, value: {text: "row.image.split(':')[0]"}}
`

func processCPU(b *testing.B) time.Duration {
	var u syscall.Rusage
	testza.AssertNoError(b, syscall.Getrusage(syscall.RUSAGE_SELF, &u))
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// BenchmarkObjectChange changes one pod at the API server and waits until every
// panel has the model for it. own: each panel is an evaluation of its own over
// that pod; shared: they are windows of one; typing: windows of one panel, each
// with values in its form. The panels are quiet before each change. Reported:
// the process's CPU for one change, the API server's and the engine's part
// included (panels=0 is that part alone), and the time from the change to the
// last panel's model.
func BenchmarkObjectChange(b *testing.B) {
	for _, c := range []struct {
		name   string
		panels int
		kind   string
	}{
		{"panels=0", 0, ""}, {"own/panels=1", 1, "own"}, {"own/panels=10", 10, "own"}, {"own/panels=100", 100, "own"},
		{"shared/panels=10", 10, ""}, {"shared/panels=100", 100, ""}, {"typing/panels=10", 10, "typing"}, {"typing/panels=100", 100, "typing"},
	} {
		b.Run(c.name, func(b *testing.B) { benchObjectChange(b, c.panels, c.kind) })
	}
}

func benchObjectChange(b *testing.B, panels int, kind string) {
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 100, synthetic.GVRNodes: 3}, Namespaces: 1, History: 1024})
	reg, err := resource.NewRegistry()
	testza.AssertNoError(b, err)
	enrichers := resource.NewEnricherRegistry()
	testza.AssertNoError(b, resource.RegisterBuiltin(reg, enrichers, nil))
	eng := engine.New(context.Background(), engine.Config{
		Info: realtimetest.NewClusterInfo(), Sources: rtsource.NewFactory(api.Connector(), rtsource.DefaultOptions(), nil), Enrichers: enrichers,
		Descriptor: func(gvr string) *resource.Descriptor { d, _ := reg.Get(gvr); return d },
	})
	defer eng.Close()
	w := newWorld(b)
	w.install("test-plugin", map[string]string{"t": podTab})
	w.m = New(context.Background(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: eng.Objects, Views: eng.Views})
	defer w.m.Close()

	ref := realtime.ObjectRef{Context: "k1", GVR: synthetic.GVRPods, Namespace: api.Namespace(synthetic.GVRPods, 1), Name: api.Name(synthetic.GVRPods, 1)}
	var seen atomic.Int64
	done := make(chan struct{}, 1)
	var version atomic.Pointer[string] // what every panel must show
	none := ""
	version.Store(&none)
	arrived := func() {
		if seen.Add(1) == int64(max(panels, 1)) {
			done <- struct{}{}
		}
	}
	watch, release, err := eng.Objects.Watch(context.Background(), ref, realtime.FidelityFull, nil)
	testza.AssertNoError(b, err)
	defer release()
	current := func() string {
		if rec, _ := watch.Current(); rec != nil {
			return rec.ResourceVersion
		}
		return ""
	}
	for current() == "" {
		time.Sleep(time.Millisecond)
	}
	before := current()
	if panels == 0 {
		defer watch.Subscribe(func() {
			if v := current(); v != *version.Load() {
				version.Store(&v)
				arrived()
			}
		})()
	}
	for i := range panels {
		req := tab("t", ref.Name)
		req.Target.Namespace = ref.Namespace
		if kind == "own" {
			req.Host.Locale = fmt.Sprintf("en-x-%d", i)
		}
		var p atomic.Pointer[realtime.Panel]
		last := before
		opened, err := w.m.Open(context.Background(), req, func() {
			panel := p.Load()
			if panel == nil {
				return
			}
			// Each model starts with the version of the pod it shows.
			model := string((*panel).Current().Model)
			if _, rest, ok := strings.Cut(model, `"text":"`); ok {
				if v, _, _ := strings.Cut(rest, `"`); v != last {
					last = v
					arrived()
				}
			}
		})
		testza.AssertNoError(b, err)
		p.Store(&opened)
		if kind == "typing" {
			opened.SetInput(realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"q": fmt.Sprint(i)}})
		}
	}
	time.Sleep(200 * time.Millisecond)
	seen.Store(0)
	select {
	case <-done:
	default:
	}

	var took []time.Duration
	var cpu time.Duration
	for b.Loop() {
		time.Sleep(Interval + 10*time.Millisecond)
		was, start := processCPU(b), time.Now()
		testza.AssertNoError(b, api.Update(synthetic.GVRPods, 1))
		<-done
		took = append(took, time.Since(start))
		time.Sleep(5 * time.Millisecond) // for what still runs of it
		cpu += processCPU(b) - was
		seen.Store(0)
	}
	slices.Sort(took)
	b.ReportMetric(float64(cpu.Microseconds())/float64(b.N), "cpu-us/op")
	b.ReportMetric(float64(took[len(took)/2].Microseconds()), "p50-us")
	b.ReportMetric(float64(took[len(took)*95/100].Microseconds()), "p95-us")
	b.ReportMetric(0, "ns/op")
}
