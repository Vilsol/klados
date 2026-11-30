package projection_test

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime/projection"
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
