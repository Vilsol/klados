package inproc

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestReadMetrics(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	c := start(t, m)
	prom := uitest.NewPrometheus(t, "app", "sidecar")
	a := m.Clusters["a"]
	var seen []metrics.MetricsCapability
	c.WatchMetrics(t.Context(), a.ID, func(s metrics.MetricsCapability) { seen = append(seen, s) })
	a.UsePrometheus(t, c.svc, prom)
	c.onScreen("a")
	c.Until(t, "the sources", func() bool { return len(seen) > 0 && seen[len(seen)-1].HasPrometheus })
	testza.AssertFalse(t, seen[len(seen)-1].HasMetricsServer)

	ref := c.nth(synthetic.GVRPods, 1)
	var got *metrics.MetricsResponse
	c.ReadMetrics(t.Context(), ref, 60, func(r *metrics.MetricsResponse, err error) {
		testza.AssertNoError(t, err)
		got = r
	})
	c.Until(t, "the metrics", func() bool { return got != nil })
	testza.AssertEqual(t, metrics.SourcePrometheus, got.Source)
	testza.AssertLen(t, got.Metrics[0].Series, 2)
	testza.AssertLen(t, got.Thresholds, 8)

	// A slow Prometheus is left alone once nobody wants its answer.
	left, release := prom.Slow()
	defer release()
	before := len(prom.Ranges())
	ctx, cancel := context.WithCancel(t.Context())
	c.ReadMetrics(ctx, ref, 360, func(*metrics.MetricsResponse, error) { t.Error("nobody waits for it") })
	c.Until(t, "the question", func() bool { c.Post(func() {}); return len(prom.Ranges()) > before })
	cancel()
	<-left
	c.Drain()
	testza.AssertLen(t, a.Writes(), 0)
}

func TestReadMetrics_MetricsServer(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	m.Clusters["a"].ServeMetrics("app")
	c := start(t, m)
	var seen *metrics.MetricsCapability
	c.WatchMetrics(t.Context(), m.Clusters["a"].ID, func(s metrics.MetricsCapability) { seen = &s })
	c.onScreen("a")
	c.Until(t, "the sources", func() bool { return seen != nil })
	testza.AssertTrue(t, seen.HasMetricsServer && !seen.HasPrometheus)
	var got *metrics.MetricsResponse
	c.ReadMetrics(t.Context(), c.nth(synthetic.GVRPods, 1), 15, func(r *metrics.MetricsResponse, err error) {
		testza.AssertNoError(t, err)
		got = r
	})
	c.Until(t, "the metrics", func() bool { return got != nil })
	testza.AssertEqual(t, 0.25, got.Metrics[0].Series[0].Points[0].Value)
}
