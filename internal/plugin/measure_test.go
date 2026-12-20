package plugin_test

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// The T9 measurements (docs/PLUGIN_UI.md 14.2.1), over the synthetic cluster
// served on loopback through the real REST client, as the T0 tracer ran
// them. Set KLADOS_T9_NODES to measure reopening a node tab (time to the
// first plugin value), KLADOS_T9_PODS for the output's memory and the
// update path under churn at that many pods; unset, skipped.

const measureCtx = "fake"

type measured struct {
	eng *engine.Engine
	e   *plugin.Enrichment
	cl  *synthetic.Cluster
	cnt *countingProjector
}

// measureObjects, when set (the retained-output build), wraps the engine's
// object watches.
var measureObjects func(*plugin.Enrichment) func(realtime.Objects) realtime.Objects

func newMeasured(t *testing.T, spec synthetic.Config) *measured {
	cl := synthetic.New(spec)
	api := httptest.NewServer(cl.Handler())
	t.Cleanup(api.Close)
	conn, err := synthetic.HTTPConnector(api.URL)
	testza.AssertNoError(t, err)
	reg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	enr := resource.NewEnricherRegistry()
	testza.AssertNoError(t, resource.RegisterBuiltin(reg, enr, nil))
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	m := &measured{e: plugin.NewEnrichment(t.Context()), cl: cl}
	t.Cleanup(m.e.Close)
	cfg := engine.Config{
		Info:    info,
		Sources: source.NewFactory(conn, source.DefaultOptions(), nil),
		Descriptor: func(gvr string) *resource.Descriptor {
			d, _ := reg.Get(gvr)
			return d
		},
		Enrichers: enr,
		Budget:    1 << 30,
		WrapProjector: func(p realtime.Projector) realtime.Projector {
			m.cnt = &countingProjector{Projector: m.e.WrapProjector(p)}
			return m.cnt
		},
		WrapStores: m.e.WrapStores,
	}
	if measureObjects != nil {
		setWrapObjects(&cfg, measureObjects(m.e))
	}
	m.eng = engine.New(t.Context(), cfg)
	t.Cleanup(m.eng.Close)
	return m
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func TestMeasureReopenNodeTab(t *testing.T) {
	nodes, _ := strconv.Atoi(os.Getenv("KLADOS_T9_NODES"))
	if nodes == 0 {
		t.Skip("set KLADOS_T9_NODES to run")
	}
	m := newMeasured(t, synthetic.Config{Count: map[string]int{synthetic.GVRNodes: nodes, synthetic.GVRPods: 3, synthetic.GVRDeployments: 1}, Namespaces: 4, History: 1 << 16})
	dir := filepath.Join("..", "..", "examples", "plugin-node-annotator")
	ps := plugin.NewPermissionSet(&types.Permissions{Resources: []types.ResourcePermission{{Version: "v1", Resource: "nodes", Verbs: []types.ResourcePermissionVerbsElem{"get", "list", "watch"}}}})
	rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), buildWasm(t, dir), "node-annotator", ps, nil, plugin.HostAPIDeps{}, plugin.DefaultLimits())
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	testza.AssertEqual(t, 0, len(m.e.SetPlugin("node-annotator", rt, []string{synthetic.GVRNodes}, ps)))

	key := realtime.SourceKey{Context: measureCtx, GVR: synthetic.GVRNodes}
	cell := realtime.CELCellID("plugins.nodeAnnotator.readinessSummary")
	node := m.cl.Name(synthetic.GVRNodes, 7)
	ref := realtime.ObjectRef{Context: measureCtx, GVR: synthetic.GVRNodes, Name: node}
	// open is the node list plus the node's tab reading its plugin output as a
	// cel: cell of the object watch, as T0's panel did.
	open := func() (func(), func() bool, time.Time) {
		start := time.Now()
		st, releaseStore, err := m.eng.Stores.Acquire(t.Context(), key)
		testza.AssertNoError(t, err)
		w, releaseWatch, err := m.eng.Objects.Watch(t.Context(), ref, realtime.FidelityFull, []string{cell})
		testza.AssertNoError(t, err)
		_ = st
		has := func() bool {
			rec, _ := w.Current()
			if rec == nil {
				return false
			}
			c, ok := rec.Cell(cell)
			return ok && c.Kind() == realtime.CellString
		}
		return func() { releaseWatch(); releaseStore() }, has, start
	}

	closeTab, has, start := open()
	waitFor(t, 5*time.Minute, "first value", has)
	t.Logf("cold: first plugin value after %v", time.Since(start))
	waitFor(t, 5*time.Minute, "every node enriched", func() bool { return m.e.Calls("node-annotator", synthetic.GVRNodes) >= int64(nodes) })
	time.Sleep(time.Second)
	closeTab()
	time.Sleep(time.Second)

	for run := range 3 {
		calls := m.e.Calls("node-annotator", synthetic.GVRNodes)
		closeTab, has, start = open()
		var direct time.Duration
		if measureRead != nil {
			rec := m.eng.Stores.Lookup(key).GetByName("", node)
			waitFor(t, time.Minute, "direct read", func() bool { return measureRead(m.e, synthetic.GVRNodes, rec.UID) })
			direct = time.Since(start)
		}
		waitFor(t, 5*time.Minute, "value after reopening", has)
		took := time.Since(start)
		time.Sleep(time.Second)
		t.Logf("reopen %d at %d nodes: cel cell %v, direct read %v, plugin calls %d", run, nodes, took, direct, m.e.Calls("node-annotator", synthetic.GVRNodes)-calls)
		fmt.Printf("T9 reopen nodes=%d run=%d cel_ms=%.2f direct_ms=%.3f calls=%d\n", nodes, run, ms(took), ms(direct), m.e.Calls("node-annotator", synthetic.GVRNodes)-calls)
		closeTab()
		time.Sleep(time.Second)
	}
}

// measureRead, when set, reports whether the direct read of an object's
// node-annotator output has a value.
var measureRead func(e *plugin.Enrichment, gvr, uid string) bool

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func heapAlloc() uint64 {
	runtime.GC()
	runtime.GC()
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	return s.HeapAlloc
}

func TestMeasurePodOutputs(t *testing.T) {
	pods, _ := strconv.Atoi(os.Getenv("KLADOS_T9_PODS"))
	if pods == 0 {
		t.Skip("set KLADOS_T9_PODS to run")
	}
	const churn = 1000
	m := newMeasured(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: pods, synthetic.GVRNodes: max(3, pods/100), synthetic.GVRDeployments: max(1, pods/20)},
		Namespaces: 40, Churn: churn * 75 / 70, History: 1 << 18})
	key := realtime.SourceKey{Context: measureCtx, GVR: synthetic.GVRPods}
	st, release, err := m.eng.Stores.Acquire(t.Context(), key)
	testza.AssertNoError(t, err)
	defer release()
	waitFor(t, 10*time.Minute, "pods LIVE", func() bool { return st.Status().State == realtime.StateLive })
	time.Sleep(2 * time.Second)
	base := heapAlloc()

	r := &rig{e: m.e, stores: m.eng.Stores, k8s: &fakeK8s{}}
	start := time.Now()
	r.plugin(t, "echo", podGet, []string{synthetic.GVRPods}, plugin.Limits{})
	waitFor(t, 30*time.Minute, "every pod enriched", func() bool { return m.e.Calls("guest-echo", synthetic.GVRPods) >= int64(pods) })
	time.Sleep(2 * time.Second)
	enriched := heapAlloc()
	t.Logf("%d pods enriched in %v; heap +%.1f MiB (%.0f bytes per pod)", pods, time.Since(start), float64(enriched-base)/(1<<20), float64(enriched-base)/float64(pods))
	if measureStats != nil {
		t.Log(measureStats(m.e))
	}

	m.cl.Start(t.Context())
	time.Sleep(2 * time.Second)
	calls, changes, cpu := m.e.Calls("guest-echo", synthetic.GVRPods), m.cl.Changes(), cpuTime()
	p0, _ := m.cnt.counts()
	time.Sleep(10 * time.Second)
	p1, _ := m.cnt.counts()
	used := cpuTime() - cpu
	fmt.Printf("T9 pods=%d heap_mib=%.1f bytes_per_pod=%.0f churn_changes=%d calls=%d projects=%d cpu_s=%.2f cores=%.2f\n",
		pods, float64(enriched-base)/(1<<20), float64(enriched-base)/float64(pods), m.cl.Changes()-changes,
		m.e.Calls("guest-echo", synthetic.GVRPods)-calls, p1-p0, used.Seconds(), used.Seconds()/10)
}

var measureStats func(*plugin.Enrichment) string
