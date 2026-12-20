package loadtest

import (
	"context"
	"flag"
	"net/http/httptest"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// New columns on a list of pods (docs/PLUGIN_UI.md, T12; REALTIME_REDESIGN.md
// 6.3): the cells of T0's tracer, a ready count with filter and the image
// tag with split, then two more. They are required as cel: ids, which is
// what a plugin load does to the column set too, so the same figures come
// from a build without template cells.
var (
	newColumns = flag.Int("columns", 1, "how many cel: columns to add (1 to 4)")
	coldCols   = flag.Bool("cold", false, "require the columns before the list loads, instead of on the warm Store")
	maxPeakMiB = flag.Int64("max_peak_mib", 0, "fail when the heap rose more than this many MiB above the live heap during the pass (0: report only)")
	bfProfile  = flag.String("backfillprofile", "", "write a CPU profile of the backfill here")
)

var columnExprs = []string{
	"status.containerStatuses.filter(c, c.ready).size()",
	"spec.containers[0].image.split(':')[1]",
	"metadata.labels.team + '/' + metadata.name",
	"size(spec.containers) + size(status.conditions)",
}

type projectCount struct {
	realtime.Projector
	calls atomic.Int64
	last  atomic.Int64
}

func (p *projectCount) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	if gvr == synthetic.GVRPods {
		p.calls.Add(1)
		p.last.Store(time.Now().UnixNano())
	}
	return p.Projector.Project(contextName, gvr, cols, obj, partial)
}

func readMetric(name string) uint64 {
	s := []metrics.Sample{{Name: name}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// sampleHeap samples the heap's object bytes and the live heap of the last
// collection until stop.
func sampleHeap() (stop func() (peakObjects, peakLive uint64)) {
	var po, pl atomic.Uint64
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		for {
			if v := readMetric("/memory/classes/heap/objects:bytes"); v > po.Load() {
				po.Store(v)
			}
			if v := readMetric("/gc/heap/live:bytes"); v > pl.Load() {
				pl.Store(v)
			}
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	return func() (uint64, uint64) { close(done); <-finished; return po.Load(), pl.Load() }
}

// TestLoadColumns measures adding -columns cel: columns to a list of -pods
// pods: with -cold, required before the list loads (a plugin loaded before
// the list); otherwise required on the warm Store (a plugin loaded while the
// list is open), measuring the backfill: the time until a window of 100 rows
// in the middle of the list shows the new cells, until every pod has them,
// the CPU, the bytes allocated and the heap above the live heap.
func TestLoadColumns(t *testing.T) {
	if !*load {
		t.Skip("run with -load (mise run load:columns)")
	}
	n := *pods
	ids := make([]string, 0, *newColumns)
	for _, x := range columnExprs[:*newColumns] {
		ids = append(ids, realtime.CELCellID(x))
	}
	cluster := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRNodes: min(5000, max(3, n/100)), synthetic.GVRDeployments: max(1, n/20)},
		Namespaces: 40, History: 1 << 18})
	srv := httptest.NewServer(cluster.Handler())
	t.Cleanup(srv.Close)
	conn, err := synthetic.HTTPConnector(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := resource.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	enr := resource.NewEnricherRegistry()
	if err := resource.RegisterBuiltin(reg, enr, nil); err != nil {
		t.Fatal(err)
	}
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	var count *projectCount
	eng := engine.New(context.Background(), engine.Config{
		Info:    info,
		Sources: source.NewFactory(conn, source.DefaultOptions(), nil),
		Descriptor: func(gvr string) *resource.Descriptor {
			d, _ := reg.Get(gvr)
			return d
		},
		Enrichers: enr,
		Budget:    *budget,
		WrapProjector: func(p realtime.Projector) realtime.Projector {
			count = &projectCount{Projector: p}
			return count
		},
	})
	t.Cleanup(eng.Close)
	scope := realtime.Scope{Context: "fake", GVR: synthetic.GVRPods}

	if *coldCols {
		release, err := eng.Columns.Require(synthetic.GVRPods, ids)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	base := heap()
	start, cpu0 := time.Now(), cpu()
	v, release, err := eng.Views.Acquire(context.Background(), realtime.Query{Scope: scope, Sort: realtime.Sort{ColumnID: "Name"}})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var firstRows time.Duration
	for {
		w := v.Window(realtime.WindowRequest{Limit: 100})
		if firstRows == 0 && len(w.Records) > 0 {
			firstRows = time.Since(start)
		}
		if v.Status().State == realtime.StateLive && w.Total == n {
			break
		}
		if time.Since(start) > 10*time.Minute {
			t.Fatal("no sync")
		}
		time.Sleep(2 * time.Millisecond)
	}
	syncTime, syncCPU := time.Since(start), cpu()-cpu0
	loaded := heap()
	calls := count.calls.Load()
	t.Logf("\nlist of %d pods (GOMAXPROCS %d)%s: first rows %.0f ms, LIVE %.2f s, %.1f s CPU, %d Project calls, heap %d MiB",
		n, runtime.GOMAXPROCS(0), map[bool]string{true: ", " + strconv.Itoa(len(ids)) + " cel: columns required before the load", false: ""}[*coldCols],
		ms(firstRows), syncTime.Seconds(), syncCPU.Seconds(), calls, (loaded-base)>>20)
	if *coldCols {
		if calls != int64(n) {
			t.Errorf("%d Project calls for %d pods: the columns cost a pass", calls, n)
		}
		return
	}

	// The warm Store gets the columns.
	time.Sleep(time.Second)
	live0 := heap()
	var ms0, ms1 runtime.MemStats
	runtime.ReadMemStats(&ms0)
	stopHeap := sampleHeap()
	stopProfile := startProfile(t, *bfProfile)
	calls0 := count.calls.Load()
	start, cpu0 = time.Now(), cpu()
	releaseCols, err := eng.Columns.Require(synthetic.GVRPods, ids)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseCols()
	computed := func(r *realtime.Record) bool {
		for _, id := range ids {
			i, ok := r.Columns.Index(id)
			if !ok || i >= len(r.Cells) || r.Cells[i].IsState() {
				return false
			}
		}
		return true
	}
	var visible, done time.Duration
	var doneCPU time.Duration
	for {
		if visible == 0 {
			w := v.Window(realtime.WindowRequest{Offset: n / 2, Limit: 100})
			all := len(w.Records) == 100
			for _, r := range w.Records {
				all = all && computed(r)
			}
			if all {
				visible = time.Since(start)
			}
		}
		c := count.calls.Load() - calls0
		if done == 0 && c >= int64(n) {
			done = time.Unix(0, count.last.Load()).Sub(start)
			doneCPU = cpu() - cpu0
		}
		if visible > 0 && done > 0 && time.Since(time.Unix(0, count.last.Load())) > 300*time.Millisecond {
			break
		}
		if time.Since(start) > 10*time.Minute {
			t.Fatalf("no backfill: %d of %d", c, n)
		}
		time.Sleep(time.Millisecond)
	}
	stopProfile()
	peakObjects, peakLive := stopHeap()
	runtime.ReadMemStats(&ms1)
	after := heap()
	w := v.Window(realtime.WindowRequest{Limit: n})
	missing := 0
	for _, r := range w.Records {
		if !computed(r) {
			missing++
		}
	}
	above := int64(peakObjects) - int64(live0)
	t.Logf("\nadding %d cel: column(s) to the warm Store of %d pods:\n"+
		"  window of 100 rows at %d shows them  %8.0f ms\n"+
		"  every pod has them                  %8.0f ms\n"+
		"  CPU                                 %8.2f s\n"+
		"  Project calls                       %8d   (%d pods)\n"+
		"  allocated                           %8d MiB in %d objects\n"+
		"  peak heap above the live heap       %8d MiB  (live %d MiB before; object bytes sampled every 10 ms)\n"+
		"  peak live heap growth               %8d MiB  (live heap of the last collection)\n"+
		"  heap after, minus before            %8d MiB  (the new cells)\n"+
		"  pods without the cells after        %8d",
		len(ids), n, n/2, ms(visible), ms(done), doneCPU.Seconds(), count.calls.Load()-calls0, n,
		(ms1.TotalAlloc-ms0.TotalAlloc)>>20, ms1.Mallocs-ms0.Mallocs,
		above>>20, live0>>20, (int64(peakLive)-int64(live0))>>20, (int64(after)-int64(live0))>>20, missing)
	if missing > 0 {
		t.Errorf("%d pods without the new cells", missing)
	}
	if *maxPeakMiB > 0 && above>>20 > *maxPeakMiB {
		t.Errorf("the heap rose %d MiB above the live heap during the pass, over the ceiling of %d MiB", above>>20, *maxPeakMiB)
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
