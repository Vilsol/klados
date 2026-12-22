package projection_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/resource"
)

func benchPod(b *testing.B) *unstructured.Unstructured {
	for _, f := range loadFixtures(b) {
		if f.GVR == "core.v1.pods" {
			return decode(b, f.Object)
		}
	}
	b.Fatal("no pod fixture")
	return nil
}

// BenchmarkProjectPod is one pod's ingest projection: the pod enricher (with
// the containers input) and every cell of the pod column set (10 descriptor
// columns, the controller column, the containers input, their sort cells).
func BenchmarkProjectPod(b *testing.B) {
	reg, enr := builtins(b)
	for _, bc := range []struct {
		name string
		enr  *resource.EnricherRegistry
	}{{"enrichers+cells", enr}, {"cells", nil}} {
		b.Run(bc.name, func(b *testing.B) {
			p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: bc.enr})
			cols := p.Columns("core.v1.pods")
			src := benchPod(b)
			objs := make([]*unstructured.Unstructured, 1024)
			for i := range objs {
				objs[i] = src.DeepCopy()
				if bc.enr == nil {
					for _, e := range enr.GetAll("core.v1.pods") {
						_ = e.Enrich("", objs[i])
						_ = e.(resource.ProjectionEnricher).EnrichProjection("", objs[i])
					}
				}
			}
			b.ReportMetric(float64(len(cols.IDs)), "cells")
			b.ResetTimer()
			i := 0
			for b.Loop() {
				p.Project("", "core.v1.pods", cols, objs[i%len(objs)], nil)
				i++
			}
		})
	}
}

// BenchmarkCompileBuiltins compiles every cell of every built-in kind: its
// columns, inputs and sort cells, overview fields and actions.
func BenchmarkCompileBuiltins(b *testing.B) {
	reg, _ := builtins(b)
	descs := resource.BuiltinDescriptors()
	exprs := 0
	for _, d := range descs {
		exprs += len(descriptorExprs(d))
	}
	b.ReportMetric(float64(exprs), "exprs")
	for b.Loop() {
		p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg)})
		for _, d := range descs {
			release, err := p.Require(d.GVR(), onDemandIDs(d))
			if err != nil {
				b.Fatal(err)
			}
			p.Columns(d.GVR())
			release()
		}
	}
}

// BenchmarkProjectPodMetadata is BenchmarkProjectPod/enrichers+cells for the
// pod's metadata object under a first sweep (section 22.6).
func BenchmarkProjectPodMetadata(b *testing.B) {
	reg, enr := builtins(b)
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	cols := p.Columns("core.v1.pods")
	src := benchPod(b)
	meta := &unstructured.Unstructured{Object: map[string]any{"apiVersion": src.GetAPIVersion(), "kind": src.GetKind(), "metadata": src.Object["metadata"]}}
	objs := make([]*unstructured.Unstructured, 1024)
	for i := range objs {
		objs[i] = meta.DeepCopy()
	}
	partial := &realtime.Partial{Upgrades: true}
	i := 0
	for b.Loop() {
		p.Project("", "core.v1.pods", cols, objs[i%len(objs)], partial)
		i++
	}
}

type benchSource struct{ sinks chan realtime.Sink }

func (s *benchSource) Run(ctx context.Context, sink realtime.Sink) {
	s.sinks <- sink
	<-ctx.Done()
}

// 100,000 pods through a Store with the real Projector, enrichers and
// descriptors: what a user waits for.
func BenchmarkIngest100kPods(b *testing.B) {
	reg, enr := builtins(b)
	const n, chunk = 100_000, 5_000
	for range b.N {
		b.StopTimer()
		ctx := context.Background()
		p := projection.New(ctx, projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
		src := &benchSource{sinks: make(chan realtime.Sink, 1)}
		stores := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: p, Budget: -1,
			Sources: func(realtime.SourceKey, realtime.LoadStep) (realtime.Source, error) { return src, nil }})
		acquired, release, err := stores.Acquire(ctx, realtime.SourceKey{Context: "c", GVR: "core.v1.pods"})
		if err != nil {
			b.Fatal(err)
		}
		st, sink := acquired.(*store.Store), <-src.sinks
		tmpl := benchPod(b)
		runtime.GC()
		for start := 0; start < n; start += chunk {
			b.StopTimer()
			objs := make([]*unstructured.Unstructured, chunk)
			for i := range objs {
				o := tmpl.DeepCopy()
				o.SetName(fmt.Sprintf("web-%06d", start+i))
				o.SetUID(types.UID(fmt.Sprintf("uid-%d", start+i)))
				o.SetResourceVersion(fmt.Sprint(start + i + 1))
				objs[i] = o
			}
			b.StartTimer()
			for _, o := range objs {
				sink.Upsert(o)
			}
			for st.Len() < start+chunk {
				time.Sleep(50 * time.Microsecond)
			}
		}
		b.StopTimer()
		release()
		stores.Close()
	}
}

// Every built-in kind, with its overview fields and actions, as a mixed ingest.
func BenchmarkProjectAllKinds(b *testing.B) {
	reg, enr := builtins(b)
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	type job struct {
		gvr  string
		cols *realtime.ColumnSet
		obj  *unstructured.Unstructured
	}
	var jobs []job
	for _, f := range loadFixtures(b) {
		d, _ := reg.Get(f.GVR)
		release, err := p.Require(f.GVR, onDemandIDs(d))
		if err != nil {
			b.Fatal(err)
		}
		defer release()
		jobs = append(jobs, job{f.GVR, p.Columns(f.GVR), decode(b, f.Object)})
	}
	b.ResetTimer()
	for b.Loop() {
		for _, j := range jobs {
			p.Project("", j.gvr, j.cols, j.obj, nil)
		}
	}
}
