package usage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type read struct {
	ctx     context.Context
	minutes int
	answer  func(*metrics.MetricsResponse, error)
}

type wait struct {
	d  time.Duration
	fn func()
}

// desk has what the feed asked for and nobody answered yet.
type desk struct {
	watched context.Context
	sources func(metrics.MetricsCapability)
	reads   []read
	plugins []func(map[string][]metrics.MetricResult, error)
	waits   []wait
	changed int
}

func (d *desk) WatchMetrics(ctx context.Context, _ cluster.ContextID, fn func(metrics.MetricsCapability)) {
	d.watched, d.sources = ctx, fn
}

func (d *desk) ReadMetrics(ctx context.Context, _ realtime.ObjectRef, minutes int, fn func(*metrics.MetricsResponse, error)) {
	d.reads = append(d.reads, read{ctx, minutes, fn})
}

func (d *desk) ReadPluginMetrics(_ context.Context, _ realtime.ObjectRef, _ int, fn func(map[string][]metrics.MetricResult, error)) {
	d.plugins = append(d.plugins, fn)
}

func (d *desk) answer(r *metrics.MetricsResponse, err error) {
	next := d.reads[0]
	d.reads = d.reads[1:]
	next.answer(r, err)
}

func (d *desk) later(t *testing.T, want time.Duration) {
	t.Helper()
	testza.AssertLen(t, d.waits, 1)
	next := d.waits[0]
	d.waits = nil
	testza.AssertEqual(t, want, next.d)
	next.fn()
}

func start(t *testing.T, opt Options) (*Feed, *desk) {
	d := &desk{}
	opt.Changed = func() { d.changed++ }
	opt.After = func(after time.Duration, fn func()) { d.waits = append(d.waits, wait{after, fn}) }
	f := New(d, realtime.ObjectRef{Context: "k1", GVR: "core.v1.pods", Namespace: "shop", Name: "web"}, opt)
	f.Start(t.Context())
	return f, d
}

func series(labels map[string]string, from int64, values ...float64) metrics.TimeSeries {
	s := metrics.TimeSeries{Labels: labels}
	for i, v := range values {
		s.Points = append(s.Points, metrics.TimeSeriesPoint{Timestamp: from + int64(i)*15, Value: v})
	}
	return s
}

func pod(source string, from int64, values ...float64) *metrics.MetricsResponse {
	web, side := map[string]string{"container": "web"}, map[string]string{"container": "sidecar"}
	return &metrics.MetricsResponse{Source: source, Metrics: []metrics.MetricResult{
		{Name: "CPU Usage", Unit: "cores", Series: []metrics.TimeSeries{series(web, from, values...), series(side, from, values...), series(map[string]string{"container": ""}, from, 9)}},
		{Name: "Memory Usage", Unit: "bytes", Series: []metrics.TimeSeries{series(web, from, values...), series(side, from, values...)}},
		{Name: "CPU Throttling", Unit: "ratio"},
	}, Thresholds: []metrics.ThresholdLine{
		{Label: "CPU Request:web", Series: []metrics.TimeSeriesPoint{{Timestamp: from, Value: 1}}}, {Label: "CPU Limit:sidecar", Series: []metrics.TimeSeriesPoint{{Timestamp: from, Value: 2}}},
		{Label: "Memory Limit:web", Series: []metrics.TimeSeriesPoint{{Timestamp: from, Value: 3}}},
	}, Annotations: []metrics.Annotation{{Timestamp: from, Label: "OOMKilled", Severity: "error"}, {Timestamp: from, Label: "BackOff", Severity: "warning"}, {Timestamp: from, Label: "Pulled", Severity: "info"}}}
}

func outline(groups []Group) string {
	var b strings.Builder
	for _, g := range groups {
		fmt.Fprintf(&b, "%s/%s/%v:", g.Heads, g.Title, g.Small)
		for _, c := range g.Charts {
			fmt.Fprintf(&b, " %s[%s %s", c.Key, c.Title, c.Unit)
			for _, s := range c.Series {
				fmt.Fprintf(&b, " %s=%d", s.Name, len(s.Points))
			}
			for _, l := range c.Limits {
				fmt.Fprintf(&b, " <%s>", l.Label)
			}
			fmt.Fprintf(&b, " %d]", len(c.Marks))
		}
		b.WriteString("\n")
	}
	return b.String()
}

var both = metrics.MetricsCapability{HasPrometheus: true, HasMetricsServer: true}

func TestFeed_Prometheus(t *testing.T) {
	f, d := start(t, Options{Minutes: 15})
	testza.AssertEqual(t, Loading, f.Body())
	testza.AssertLen(t, d.reads, 0, "where from is not known yet")
	d.sources(both)
	testza.AssertEqual(t, Loading, f.Body())
	testza.AssertTrue(t, f.Ranged())
	d.answer(pod("prometheus", 0, 1, 2, 3), nil)
	testza.AssertEqual(t, Charts, f.Body())
	testza.AssertEqual(t, "prometheus", f.Source())
	testza.AssertEqual(t, `//false: cpu[CPU Usage cores web=3 sidecar=3 <Request web> <Limit sidecar> 3] memory[Memory Usage bytes web=3 sidecar=3 <Limit web> 3]
Per container/web/true: cpu[CPU cores web=3 <Request> 3] memory[Memory bytes web=3 <Limit> 3]
/sidecar/true: cpu[CPU cores sidecar=3 <Limit> 3] memory[Memory bytes sidecar=3 3]
`, outline(f.Groups(true)))
	first := f.Groups(true)[0].Charts[0]
	testza.AssertEqual(t, []list.Tone{list.Bad, list.Warn, list.Info}, []list.Tone{first.Marks[0].Tone, first.Marks[1].Tone, first.Marks[2].Tone})
	testza.AssertEqual(t, []chart.Point{{T: 0, V: 2}, {T: 15, V: 4}, {T: 30, V: 6}}, f.Total("CPU", true).Points)

	d.later(t, 15*time.Second)
	d.answer(nil, errors.New("timeout"))
	testza.AssertNotNil(t, f.Err())
	testza.AssertEqual(t, Charts, f.Body(), "what there is stays")
	d.later(t, 15*time.Second)
	old := d.reads[0]
	f.SetRange(1440)
	testza.AssertNotNil(t, old.ctx.Err(), "nobody waits for it any more")
	testza.AssertEqual(t, 1440, d.reads[1].minutes)
	testza.AssertTrue(t, f.Pending())
	d.reads = d.reads[1:]
	d.answer(pod("prometheus", 0, 1), nil)
	testza.AssertFalse(t, f.Pending())
	testza.AssertNil(t, f.Err())
	d.later(t, time.Minute)

	running := d.reads[0]
	f.Stop()
	testza.AssertNotNil(t, running.ctx.Err())
	testza.AssertNotNil(t, d.watched.Err())
	testza.AssertEqual(t, Charts, f.Body())
	f.Start(t.Context())
	testza.AssertNil(t, d.watched.Err())
}

func TestFeed_MetricsServer(t *testing.T) {
	f, d := start(t, Options{Minutes: 15})
	d.sources(metrics.MetricsCapability{HasMetricsServer: true})
	testza.AssertFalse(t, f.Ranged())
	testza.AssertEqual(t, "metrics-server (live only)", f.Source())
	d.answer(pod("metrics-server", 100, 1), nil)
	d.later(t, 15*time.Second)
	d.answer(pod("metrics-server", 115, 2), nil)
	testza.AssertEqual(t, []chart.Point{{T: 100, V: 1}, {T: 115, V: 2}}, f.Groups(true)[0].Charts[0].Series[0].Points)
	for i := range 100 {
		d.later(t, 15*time.Second)
		d.answer(pod("metrics-server", 130+int64(i)*15, 3), nil)
	}
	testza.AssertLen(t, f.Groups(true)[0].Charts[0].Series[0].Points, 60)

	// A Prometheus is configured meanwhile.
	d.waits = nil
	d.sources(both)
	testza.AssertLen(t, d.reads, 1)
	d.answer(pod("prometheus", 0, 1, 2, 3, 4), nil)
	testza.AssertLen(t, f.Groups(true)[0].Charts[0].Series[0].Points, 4)
}

func TestFeed_Nothing(t *testing.T) {
	f, d := start(t, Options{Minutes: 15})
	d.sources(metrics.MetricsCapability{})
	testza.AssertEqual(t, NoSource, f.Body())
	testza.AssertLen(t, d.reads, 0)
	d.sources(both)
	d.answer(&metrics.MetricsResponse{Source: "prometheus", Metrics: []metrics.MetricResult{{Name: "CPU Usage", Unit: "cores"}}}, nil)
	testza.AssertEqual(t, Empty, f.Body())
	testza.AssertEqual(t, "//false: cpu[CPU Usage cores 0] memory[Memory Usage bytes 0]\n", outline(f.Groups(true)))
}

func TestFeed_Plugins(t *testing.T) {
	f, d := start(t, Options{Minutes: 15, Plugins: true})
	d.sources(both)
	d.answer(&metrics.MetricsResponse{Source: "prometheus", Metrics: []metrics.MetricResult{{Name: "CPU Usage", Unit: "cores", Series: []metrics.TimeSeries{series(map[string]string{"pod": "web-1"}, 0, 1)}}}}, nil)
	d.waits = nil
	d.plugins[0](map[string][]metrics.MetricResult{"mesh": {{Name: "Requests", Unit: "req/s", Series: []metrics.TimeSeries{series(nil, 0, 5), series(map[string]string{"code": "500"}, 0, 5)}}}}, nil)
	testza.AssertEqual(t, `//false: cpu[CPU Usage cores web-1=1 0] memory[Memory Usage bytes 0]
Per pod/web-1/true: cpu[CPU cores web-1=1 0] memory[Memory bytes 0]
/mesh/false: 0[Requests (req/s) req/s series 1=1 500=1 0]
`, outline(f.Groups(true)))
	d.later(t, 15*time.Second)
	d.plugins[1](nil, errors.New("bad query"))
	testza.AssertLen(t, f.Groups(true), 3)
	testza.AssertNil(t, f.Err())

	var span chart.Span
	Shows(&span, f.Groups(true))
	testza.AssertEqual(t, chart.Range{From: -60, To: 0}, span.Shown())
}
