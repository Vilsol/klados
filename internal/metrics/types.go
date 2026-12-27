package metrics

import (
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
)

var ErrNotSupported = errors.New("not supported by this provider")

var ErrTooManyResources = errors.New("too many resources for sparkline query (>200)")

// The columns of what a pod or a node uses, which lists of them can have and be
// sorted by.
const (
	CPUColumn    = "use:cpu"
	MemoryColumn = "use:memory"
)

// UsageColumn is one of them: Name and Unit are those of its MetricResult.
type UsageColumn struct{ ID, Name, Unit string }

var UsageColumns = []UsageColumn{{CPUColumn, "CPU", "cores"}, {MemoryColumn, "Memory", "bytes"}}

// IsUsage says whether a column is one of them.
func IsUsage(column string) bool { return column == CPUColumn || column == MemoryColumn }

// HasUsage says whether objects of a kind use something.
func HasUsage(gvr string) bool { return gvr == "core.v1.pods" || gvr == "core.v1.nodes" }

// MostUsed is how many pods are asked about at once. An answer about so many is 6
// MB from metrics-server, and 160 ms of Prometheus' time for 110 MB of its
// memory (docs/REALTIME_REDESIGN.md, 23.4).
const MostUsed = 20_000

// Rounded is a value of a column without what is noise in it: to the thousandth
// of a CPU, or to the MiB, so that pods that do nothing are equal.
func Rounded(column string, v float64) float64 {
	const mebi = 1 << 20
	if column == CPUColumn {
		return math.Round(v*1000) / 1000
	}
	return math.Round(v/mebi) * mebi
}

// TimeSeriesPoint is a single (timestamp, value) sample.
type TimeSeriesPoint struct {
	Timestamp int64   `json:"t"`
	Value     float64 `json:"v"`
}

// TimeSeries is a labeled series of points.
type TimeSeries struct {
	Labels map[string]string `json:"labels"`
	Points []TimeSeriesPoint `json:"points"`
}

// Usage is what an object uses of cpu or memory: one series of it all, or with
// by container one for each. None when nothing is known.
func Usage(results []MetricResult, resource, by string) []TimeSeries {
	unit, word := "bytes", "mem"
	if resource == "cpu" {
		unit, word = "cores", "cpu"
	}
	i := slices.IndexFunc(results, func(r MetricResult) bool {
		return r.Unit == unit || strings.Contains(strings.ToLower(r.Name), word)
	})
	if i < 0 {
		return nil
	}
	if by != "" {
		return results[i].Series
	}
	sums := map[int64]float64{}
	for _, s := range results[i].Series {
		for _, p := range s.Points {
			sums[p.Timestamp] += p.Value
		}
	}
	if len(sums) == 0 {
		return nil
	}
	out := TimeSeries{Labels: map[string]string{}}
	for _, at := range slices.Sorted(maps.Keys(sums)) {
		out.Points = append(out.Points, TimeSeriesPoint{at, sums[at]})
	}
	return []TimeSeries{out}
}

// MetricResult is the response for a single metric query.
type MetricResult struct {
	Name   string       `json:"name"`
	Unit   string       `json:"unit"`
	Series []TimeSeries `json:"series"`
}

// ThresholdLine is a horizontal overlay (requests/limits).
type ThresholdLine struct {
	Label  string            `json:"label"`
	Series []TimeSeriesPoint `json:"series"`
}

// Annotation is a vertical event marker on the graph.
type Annotation struct {
	Timestamp int64  `json:"t"`
	Label     string `json:"label"`
	Severity  string `json:"severity"`
}

// The metric sources a MetricsResponse names.
const (
	SourcePrometheus    = "prometheus"
	SourceMetricsServer = "metrics-server"
)

// MetricsResponse is the full response for a resource's metrics tab.
type MetricsResponse struct {
	// Source is where the samples are from: a range from Prometheus, or the
	// present values from metrics-server.
	Source      string          `json:"source"`
	Metrics     []MetricResult  `json:"metrics"`
	Thresholds  []ThresholdLine `json:"thresholds"`
	Annotations []Annotation    `json:"annotations"`
}

// HasData reports whether any metric carries at least one sample. A range
// query whose PromQL matches nothing still succeeds and still returns the
// metric shells with nil series, so callers cannot treat a nil error as
// "this source answered" — they must check for actual samples before
// preferring the result over another source.
func (r *MetricsResponse) HasData() bool {
	if r == nil {
		return false
	}
	for _, m := range r.Metrics {
		for _, s := range m.Series {
			if len(s.Points) > 0 {
				return true
			}
		}
	}
	return false
}

// MetricQuery is a PromQL template registered by built-in code or plugins.
type MetricQuery struct {
	Name  string `json:"name"`
	Query string `json:"query"`
	// Fallback runs when Query matches nothing in the whole range.
	Fallback string            `json:"fallback,omitempty"`
	Unit     string            `json:"unit"`
	Vars     map[string]string `json:"vars"`
	Source   string            `json:"source"`
}

// MetricsCapability describes what metric sources are available for a cluster.
type MetricsCapability struct {
	HasMetricsServer bool   `json:"hasMetricsServer"`
	HasPrometheus    bool   `json:"hasPrometheus"`
	PrometheusURL    string `json:"prometheusUrl,omitempty"`
	HasKSM           bool   `json:"hasKsm"` // kube-state-metrics is available
}

// MarshalJSON leaves the credentials out of the URL: a capability is sent to
// the frontend and published as an event, and neither connects to Prometheus.
func (c MetricsCapability) MarshalJSON() ([]byte, error) {
	type plain MetricsCapability
	if c.PrometheusURL != "" {
		c.PrometheusURL = RedactURL(c.PrometheusURL)
	}
	return json.Marshal(plain(c))
}
