package inproc

import (
	"context"

	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
)

func (b *Backend) WatchMetrics(ctx context.Context, id cluster.ContextID, fn func(metrics.MetricsCapability)) {
	b.watch(ctx, func(ctx context.Context) {
		type sources struct {
			metrics.MetricsCapability
			known bool
		}
		p := newPoker()
		defer b.hub.On("metrics:"+string(id)+":capabilities", func([]byte) { p.poke() })()
		p.poke()
		follow(ctx, b, p, func() sources {
			known := b.app.ClusterManager().MetricsKnown(string(id))
			return sources{b.metrics.GetCapabilities(string(id)), known}
		}, deepEqual, func(s sources) {
			if s.known {
				fn(s.MetricsCapability)
			}
		})
	})
}

func (b *Backend) ReadMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(*metrics.MetricsResponse, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) (*metrics.MetricsResponse, error) {
		return b.metrics.GetResourceMetrics(ctx, id, ref.GVR, ref.Namespace, ref.Name, minutes)
	}, fn)
}

func (b *Backend) ReadRowMetrics(ctx context.Context, id cluster.ContextID, gvr string, rows []realtime.ObjectKey, fn func(map[realtime.ObjectKey][]metrics.MetricResult, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (map[realtime.ObjectKey][]metrics.MetricResult, error) {
		names := make([]types.NamespacedName, len(rows))
		for i, r := range rows {
			names[i] = types.NamespacedName{Namespace: r.Namespace, Name: r.Name}
		}
		found, err := b.metrics.GetRowMetrics(ctx, id, gvr, names)
		out := map[realtime.ObjectKey][]metrics.MetricResult{}
		for _, r := range rows {
			name := r.Name
			if r.Namespace != "" {
				name = metrics.PodKey("", r.Namespace, r.Name)
			}
			if m, ok := found[name]; ok {
				out[r] = m
			}
		}
		return out, err
	}, fn)
}

func (b *Backend) ReadPluginMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(map[string][]metrics.MetricResult, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) (map[string][]metrics.MetricResult, error) {
		return b.metrics.GetPluginMetrics(ctx, id, ref.GVR, ref.Namespace, ref.Name, minutes)
	}, fn)
}
