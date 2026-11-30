package store_test

import (
	"context"
	"os"
	"runtime/pprof"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// BenchmarkIngest100kMetadataFirst loads 100,000 pods by a metadata-first
// plan: the metadata sweep, then the full one, then retirement; it reports
// heap per object after retirement, to compare with BenchmarkIngest100k's
// single sweep. KLADOS_BENCH_HEAPPROFILE names a file for the heap profile
// taken at that point. Run it with -benchtime=1x.
func BenchmarkIngest100kMetadataFirst(b *testing.B) {
	for range b.N {
		benchMetadataFirst(b, newGenerator(podTemplate), "core.v1.pods", podColumns, 100_000)
	}
}

func metadataOf(o *unstructured.Unstructured) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{"apiVersion": o.GetAPIVersion(), "kind": o.GetKind(), "metadata": o.Object["metadata"]}}
}

func benchMetadataFirst(b *testing.B, gen *generator, gvr string, cols []string, n int) {
	ctx := context.Background()
	proj := realtimetest.NewProjector()
	proj.SetColumns(gvr, cols)
	sinks := map[realtime.Fidelity]chan realtime.Sink{realtime.FidelityMetadata: make(chan realtime.Sink, 1), realtime.FidelityFull: make(chan realtime.Sink, 1)}
	plans := realtimetest.NewPlans()
	plans.Set("c", gvr, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways))
	stores := store.New(ctx, store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: proj,
		Sources: func(_ realtime.SourceKey, step realtime.LoadStep) (realtime.Source, error) {
			return &benchSource{sinks: sinks[step.Fidelity]}, nil
		},
		Plans:  plans,
		Budget: -1,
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
	sweep := func(sink realtime.Sink, meta bool) {
		const chunk = 5000
		objs := make([]*unstructured.Unstructured, chunk)
		sink.BeginReplace()
		for start := 0; start < n; start += chunk {
			b.StopTimer()
			for i := range objs {
				objs[i] = gen.make(start + i)
				if meta {
					objs[i] = metadataOf(objs[i])
				}
			}
			b.StartTimer()
			for _, o := range objs {
				sink.Upsert(o)
			}
		}
		sink.EndReplace("1")
		sink.SetStatus(realtime.Status{State: realtime.StateLive})
	}
	t0 := time.Now()
	sweep(<-sinks[realtime.FidelityMetadata], true)
	sweep(<-sinks[realtime.FidelityFull], false)
	for st.Status().Details != (realtime.Details{}) || st.Status().State != realtime.StateLive {
		time.Sleep(time.Millisecond)
	}
	elapsed := time.Since(t0)
	b.StopTimer()
	after := heap()
	if path := os.Getenv("KLADOS_BENCH_HEAPPROFILE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			b.Fatal(err)
		}
		if err := pprof.WriteHeapProfile(f); err != nil {
			b.Fatal(err)
		}
		_ = f.Close()
	}
	if st.Len() != n {
		b.Fatalf("%d records", st.Len())
	}
	b.ReportMetric(elapsed.Seconds(), "s-to-retired")
	b.ReportMetric(float64(after-before)/float64(n), "heap-B/object")
	b.ReportMetric(float64(st.Bytes())/float64(n), "estimate-B/object")
}
