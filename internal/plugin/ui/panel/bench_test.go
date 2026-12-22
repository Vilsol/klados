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

// editForm is a form of ten inputs, with what a form asks of the host.
const editForm = `  - form:
      id: f
      inputs:
        - {id: q, type: text, label: Name, required: true, format: dns1123Label, validate: [{rule: "input.q != metadata.name", message: Taken}]}
        - {id: replicas, type: number, label: Replicas, default: size(spec.containers), min: 0, max: 100}
        - {id: container, type: select, label: Container, options: "spec.containers.map(c, c.name)"}
        - {id: image, type: text, label: Image, default: "spec.containers[0].image", validate: [{rule: "input.image.contains(':')", message: Name a tag}]}
        - {id: memory, type: quantity, label: Memory, unit: bytes, max: 4Gi}
        - {id: ttl, type: duration, label: Keep for, default: "'720h'"}
        - {id: labels, type: keyValue, label: Labels, default: metadata.labels, keyFormat: labelKey}
        - {id: why, type: textarea, label: Why, when: input.force}
        - {id: force, type: toggle, label: Force}
        - {id: token, type: text, label: Token, sensitive: true}
      validate: [{rule: "input.replicas > 0 || input.force", message: Nothing would run}]
      submit: {label: Send, command: stats, mutates: false}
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
	template := podTab
	if kind == "typing" {
		template += editForm
	}
	w.install("test-plugin", map[string]string{"t": template})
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

// BenchmarkTyping has every window of one panel send a keystroke of its form at
// once, and waits until each has its answer. Reported: the process's CPU for one
// keystroke, and the time to the last answer.
func BenchmarkTyping(b *testing.B) {
	for _, windows := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("windows=%d", windows), func(b *testing.B) {
			w := newWorld(b)
			w.install("test-plugin", map[string]string{"t": podTab + editForm})
			defer w.m.Close()
			containers := []any{map[string]any{"name": "app", "image": "registry.example.com/shop/app:1.27.0"}, map[string]any{"name": "sidecar", "image": "registry.example.com/proxy:2.4.1"}}
			w.put(pod("web"), "u1", map[string]any{
				"spec":   map[string]any{"nodeName": "worker-a", "containers": containers},
				"status": map[string]any{"phase": "Running", "conditions": []any{map[string]any{"type": "Ready", "status": "True"}, map[string]any{"type": "Initialized", "status": "True"}}},
			})
			var rev atomic.Uint32
			var open atomic.Int64
			done := make(chan struct{}, 1)
			var panels []realtime.Panel
			for range windows {
				answered := uint32(0)
				var p atomic.Pointer[realtime.Panel]
				panel, err := w.m.Open(context.Background(), tab("t", "web"), func() {
					if at := p.Load(); at != nil && rev.Load() > answered && strings.Contains(string((*at).Current().Model), fmt.Sprintf(`"inputRev":%d`, rev.Load())) {
						answered = rev.Load()
						if open.Add(-1) == 0 {
							done <- struct{}{}
						}
					}
				})
				testza.AssertNoError(b, err)
				p.Store(&panel)
				panels = append(panels, panel)
			}
			var took, cpu time.Duration
			for b.Loop() {
				time.Sleep(Interval + 10*time.Millisecond)
				n := rev.Add(1)
				open.Store(int64(windows))
				was, start := processCPU(b), time.Now()
				for i, p := range panels {
					p.SetInput(realtime.PanelInput{Form: "f", Rev: n, Values: map[string]any{"q": fmt.Sprintf("n-%d-%d", i, n), "force": n%2 == 0, "token": "x"}})
				}
				<-done
				took += time.Since(start)
				cpu += processCPU(b) - was
			}
			b.ReportMetric(float64(cpu.Microseconds())/float64(b.N)/float64(windows), "cpu-us/key")
			b.ReportMetric(float64(took.Microseconds())/float64(b.N), "answer-us")
			b.ReportMetric(0, "ns/op")
		})
	}
}
