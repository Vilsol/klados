package engine_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// Template cells as T0 measured them: a ready count with filter and the
// image tag with split, plus a view filter.
const (
	readyCount  = "self.status.containerStatuses.filter(c, c.ready).size()"
	imageTag    = "self.spec.containers[0].image.split(':')[1]"
	sevenFilter = "metadata.name.endsWith('7')"
)

// counted counts Project calls on pods and the ids they asked for.
type counted struct {
	realtime.Projector
	calls atomic.Int64
	mu    sync.Mutex
	ids   map[int]int64
}

func (c *counted) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	if gvr == synthetic.GVRPods {
		c.calls.Add(1)
		c.mu.Lock()
		c.ids[len(cols.IDs)]++
		c.mu.Unlock()
	}
	return c.Projector.Project(contextName, gvr, cols, obj, partial)
}

// sizes returns how many calls asked for each number of ids, and resets.
func (c *counted) sizes() map[int]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.ids
	c.ids = map[int]int64{}
	return out
}

// plugin plays plugin.Registry.MergeDescriptor: built-in pods columns plus
// the template cells of the loaded plugin.
type fakePlugin struct {
	reg   *resource.Registry
	mu    sync.Mutex
	cells []resource.Column
}

func (p *fakePlugin) load(load string, exprs ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cells = nil
	for _, x := range exprs {
		p.cells = append(p.cells, resource.Column{ID: realtime.CELCellID(x), Expr: x, TemplateOf: load})
	}
}

func (p *fakePlugin) descriptor(gvr string) *resource.Descriptor {
	d, _ := p.reg.Get(gvr)
	if gvr != synthetic.GVRPods {
		return d
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	c := *d
	c.Columns = append(slices.Clone(d.Columns), p.cells...)
	return &c
}

type templated struct {
	eng     *engine.Engine
	cluster *synthetic.Cluster
	count   *counted
	plugin  *fakePlugin
	n       int
}

func newTemplated(t *testing.T, n int, cfg func(*engine.Config)) *templated {
	reg, enr := builtins(t)
	cluster := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRNodes: 3}, Namespaces: 4, History: 4096})
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	opts := source.DefaultOptions()
	opts.Backoff = wait.Backoff{Duration: 10 * time.Millisecond, Factor: 2, Jitter: 0.1, Steps: 1 << 30, Cap: 100 * time.Millisecond}
	tp := &templated{cluster: cluster, plugin: &fakePlugin{reg: reg}, n: n}
	c := engine.Config{
		Info:       info,
		Sources:    source.NewFactory(cluster.Connector(), opts, nil),
		Descriptor: tp.plugin.descriptor,
		Enrichers:  enr,
		Grace:      time.Minute,
		WrapProjector: func(p realtime.Projector) realtime.Projector {
			tp.count = &counted{Projector: p, ids: map[int]int64{}}
			return tp.count
		},
	}
	if cfg != nil {
		cfg(&c)
	}
	tp.eng = engine.New(context.Background(), c)
	t.Cleanup(tp.eng.Close)
	return tp
}

func (tp *templated) view(t *testing.T, q realtime.Query) realtime.View {
	q.Scope = realtime.Scope{Context: ctxName, GVR: synthetic.GVRPods}
	v, release, err := tp.eng.Views.Acquire(context.Background(), q)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	return v
}

func waitLive(t *testing.T, v realtime.View, total int) {
	t.Helper()
	realtimetest.Eventually(t, "live", func() bool {
		return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{Limit: 1}).Total == total
	})
}

// A template cell the plugin brought before the list loaded is computed with
// the list's first load: no pass, whether a View shows it, sorts by it or
// filters by it, cold or warm.
func TestTemplateCellsKnownAtLoadCostNoPass(t *testing.T) {
	tp := newTemplated(t, 600, nil)
	tp.plugin.load("p#1", readyCount, imageTag, sevenFilter)
	tp.eng.Projector.Invalidate(synthetic.GVRPods)

	sorted := tp.view(t, realtime.Query{Sort: realtime.Sort{ColumnID: realtime.CELCellID(imageTag)}})
	waitLive(t, sorted, 600)
	testza.AssertEqual(t, int64(600), tp.count.calls.Load(), "one projection per pod, the template cells with it")

	filtered := tp.view(t, realtime.Query{Filter: realtime.Filter{CEL: sevenFilter}, Sort: realtime.Sort{ColumnID: realtime.CELCellID(readyCount), Descending: true}})
	realtimetest.Eventually(t, "filtered", func() bool {
		w := filtered.Window(realtime.WindowRequest{Limit: 1000})
		if filtered.Status().State != realtime.StateLive || w.Total != 60 {
			return false
		}
		for _, r := range w.Records {
			if r.Name[len(r.Name)-1] != '7' {
				return false
			}
		}
		return true
	})
	time.Sleep(50 * time.Millisecond)
	testza.AssertEqual(t, int64(600), tp.count.calls.Load(), "a sort and a filter on template cells cost nothing")

	w := sorted.Window(realtime.WindowRequest{Limit: 600})
	var tags []string
	for _, r := range w.Records {
		c, _ := r.Cell(realtime.CELCellID(imageTag))
		testza.AssertEqual(t, realtime.CellString, c.Kind())
		tags = append(tags, c.Str())
	}
	testza.AssertTrue(t, slices.IsSortedFunc(tags, realtime.CompareNatural), "sorted by the template cell")
	c, _ := w.Records[0].Cell(realtime.CELCellID(readyCount))
	testza.AssertEqual(t, realtime.CellInt, c.Kind())
}
