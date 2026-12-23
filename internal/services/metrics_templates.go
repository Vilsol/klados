package services

import (
	"context"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// AskMetrics answers what a template asks of the metrics of its panel's cluster
// (docs/PLUGIN_UI.md 3.4.2). It only asks the query API of the Prometheus that
// klados uses for the cluster, or for the usage of the panel's object what the
// metrics tab does.
func (s *MetricsService) AskMetrics(ctx context.Context, q ui.MetricQuery, b metrics.Bounds) ([]metrics.TimeSeries, error) {
	return Ask(ctx, s.appService, cluster.Request{Context: q.Context}, func(ctx context.Context, id string) ([]metrics.TimeSeries, error) {
		if q.Usage != "" {
			return s.usage(ctx, id, q)
		}
		provider, err := s.getPrometheusProvider(id)
		if err != nil {
			return nil, err
		}
		return provider.Ask(ctx, q.Query, q.Minutes, b)
	})
}

func (s *MetricsService) usage(ctx context.Context, id string, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
	conn, err := s.appService.ClusterManager().GetConnection(id)
	if err != nil {
		return nil, err
	}
	of, sources := q.Target, s.GetCapabilities(id)
	vars := queryVars(ctx, conn, of.GVR, of.Namespace, of.Name)
	if sources.HasPrometheus {
		var found []metrics.MetricResult
		provider, err := s.getPrometheusProvider(id)
		if err == nil && q.Minutes > 0 {
			start, end, step := metrics.Window(q.Minutes)
			found, err = provider.QueryBuiltinRange(ctx, of.GVR, vars, start, end, step)
		} else if err == nil {
			found, err = provider.QueryBuiltinInstant(ctx, of.GVR, vars)
		}
		if total := metrics.Usage(found, q.Usage, q.By); len(total) > 0 || !sources.HasMetricsServer {
			return total, err
		}
	}
	resp, err := s.presentUsage(ctx, id, of.GVR, of.Namespace, of.Name, vars)
	if err != nil {
		return nil, err
	}
	return metrics.Usage(resp.Metrics, q.Usage, q.By), nil
}
