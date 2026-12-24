package store_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// benchSource hands its Sink to the benchmark, which upserts from its own
// goroutine; the Sink serialises calls.
type benchSource struct{ sinks chan realtime.Sink }

func (s *benchSource) Run(ctx context.Context, sink realtime.Sink) {
	s.sinks <- sink
	<-ctx.Done()
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// BenchmarkIngest100k streams 100,000 synthetic objects of one shape into a
// Store and reports ingest throughput and heap per object in the default
// form and in rows-only mode (section 3.1). Run it with -benchtime=1x.
func BenchmarkIngest100k(b *testing.B) {
	shapes := []struct {
		name, tmpl, gvr string
		cols            []string
	}{
		{"pod", podTemplate, "core.v1.pods", podColumns},
		{"node", nodeTemplate(), "core.v1.nodes", nodeColumns},
	}
	for _, shape := range shapes {
		b.Run(shape.name, func(b *testing.B) {
			for range b.N {
				benchIngest(b, newGenerator(shape.tmpl), shape.gvr, shape.cols, 100_000)
			}
		})
	}
}

func benchIngest(b *testing.B, gen *generator, gvr string, cols []string, n int) {
	ctx := context.Background()
	proj := realtimetest.NewProjector()
	proj.SetColumns(gvr, cols)
	src := &benchSource{sinks: make(chan realtime.Sink, 1)}
	stores := store.New(ctx, store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: proj,
		Sources:   func(realtime.SourceKey, realtime.LoadStep) (realtime.Source, error) { return src, nil },
		Budget:    -1,
	})
	defer stores.Close()
	key := realtime.SourceKey{Context: "c", GVR: gvr}

	before := heap()
	acquired, release, err := stores.Acquire(ctx, key)
	if err != nil {
		b.Fatal(err)
	}
	defer release()
	st := acquired.(*store.Store)
	sink := <-src.sinks

	const chunk = 5000
	var elapsed time.Duration
	objs := make([]*unstructured.Unstructured, chunk)
	for start := 0; start < n; start += chunk {
		b.StopTimer()
		for i := range objs {
			objs[i] = gen.make(start + i)
		}
		b.StartTimer()
		t0 := time.Now()
		for _, o := range objs {
			sink.Upsert(o)
		}
		for st.Len() < start+chunk {
			time.Sleep(100 * time.Microsecond)
		}
		elapsed += time.Since(t0)
	}
	clear(objs)
	b.StopTimer()

	full := heap()
	var stored int
	sample := 0
	for i := 0; i < n; i += 97 {
		if r := st.GetByName(namespaceOf(gen, i), nameOf(gen, i)); r != nil {
			stored += r.Object.Size()
			sample++
		}
	}
	estimate := st.Bytes()

	stores.SetBudget(estimate / 2)
	for !st.RowsOnly() || st.Bytes() > estimate/2 {
		time.Sleep(time.Millisecond)
	}
	rows := heap()
	if st.Len() != n || st.Status().State == realtime.StateTooLarge {
		b.Fatalf("rows-only store has %d records, state %v", st.Len(), st.Status().State)
	}

	b.ReportMetric(float64(elapsed.Microseconds())/float64(n), "µs/object")
	b.ReportMetric(float64(n)/elapsed.Seconds(), "objects/s")
	b.ReportMetric(float64(gen.size), "json-bytes")
	if sample > 0 {
		b.ReportMetric(float64(stored)/float64(sample), "stored-bytes")
	}
	b.ReportMetric(float64(full-before)/float64(n), "heap-B/object")
	b.ReportMetric(float64(estimate)/float64(n), "estimate-B/object")
	b.ReportMetric(float64(rows-before)/float64(n), "rows-only-heap-B/object")
}

func nameOf(gen *generator, i int) string {
	o := gen.make(i)
	return o.GetName()
}

func namespaceOf(gen *generator, i int) string {
	o := gen.make(i)
	return o.GetNamespace()
}

func TestSyntheticShapes(t *testing.T) {
	for _, tmpl := range []string{podTemplate, nodeTemplate()} {
		gen := newGenerator(tmpl)
		a, b := gen.make(1), gen.make(2)
		if a.GetUID() == b.GetUID() || a.GetName() == b.GetName() {
			t.Fatal("generator does not make distinct objects")
		}
		if a.GetName() == "" || a.GetUID() == "" {
			t.Fatalf("placeholders left: %v", a.Object["metadata"])
		}
		t.Log(fmt.Sprintf("%s: %d bytes of JSON", a.GetKind(), gen.size))
	}
}
