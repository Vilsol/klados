package metrics

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestMetricsResponse_HasData(t *testing.T) {
	cases := []struct {
		name string
		resp *MetricsResponse
		want bool
	}{
		{"nil response", nil, false},
		{"no metrics", &MetricsResponse{}, false},
		{
			// What a Prometheus range query returns when the built-in PromQL
			// matches nothing: the metric shells are present, the series are
			// not. Callers must treat this as "no data", not as success.
			"metrics with nil series",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Unit: "cores", Series: nil},
				{Name: "Memory Usage", Unit: "bytes", Series: nil},
			}},
			false,
		},
		{
			"series present but empty",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Series: []TimeSeries{}},
			}},
			false,
		},
		{
			"series with no points",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Series: []TimeSeries{{Points: nil}}},
			}},
			false,
		},
		{
			"one point in one series",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Series: []TimeSeries{{Points: []TimeSeriesPoint{{Timestamp: 1, Value: 0.5}}}}},
			}},
			true,
		},
		{
			"data in a later metric only",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Series: nil},
				{Name: "Memory Usage", Series: []TimeSeries{{Points: []TimeSeriesPoint{{Timestamp: 1, Value: 42}}}}},
			}},
			true,
		},
		{
			// A zero-valued sample is still data — an idle container reading
			// 0 cores must not be mistaken for an empty result.
			"zero-valued point counts as data",
			&MetricsResponse{Metrics: []MetricResult{
				{Name: "CPU Usage", Series: []TimeSeries{{Points: []TimeSeriesPoint{{Timestamp: 1, Value: 0}}}}},
			}},
			true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testza.AssertEqual(t, tc.want, tc.resp.HasData())
		})
	}
}
