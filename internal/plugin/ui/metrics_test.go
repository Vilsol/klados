package ui

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/metrics"
)

func series(pod string, values ...float64) metrics.TimeSeries {
	s := metrics.TimeSeries{Labels: map[string]string{"pod": pod, "ns": "shop"}}
	for i, v := range values {
		s.Points = append(s.Points, metrics.TimeSeriesPoint{Timestamp: 1_766_239_200 + int64(60*i), Value: v})
	}
	return s
}

func TestMetricSources(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `data:
  now: {metric: {query: "up{pod=\"${metadata.name}\"}"}, refresh: 1m}
  past: {metric: {query: "rate(up[${'5m'}])", type: range, range: 6h}}
  used: {metric: {usage: memory, type: range}}
  bad: {metric: {query: "up[${metadata.name}]"}}
blocks:
  - text: "${string(size(data.now))} ${data.now[0].labels.pod} ${string(data.now[0].v)} ${data.now[0].t}"
  - text: "${string(data.past[1].points[0].v)}"
  - fields: {items: [{label: A, value: {sparkline: {metric: used}}}, {label: B, value: {sparkline: {metric: past}}}, {label: C, value: {sparkline: {metric: now}}}]}
`)
	b := baseBindings()
	reqs := map[string]SourceRequest{}
	for _, r := range Sources(context.Background(), tm, b) {
		reqs[r.Name] = r
	}
	testza.AssertEqual(t, MetricQuery{Context: b.Host.ClusterID, Query: `up{pod="web-1"}`, Refresh: time.Minute}, reqs["now"].Metric)
	testza.AssertEqual(t, MetricQuery{Context: b.Host.ClusterID, Query: "rate(up[5m])", Minutes: 360, Refresh: 30 * time.Second}, reqs["past"].Metric)
	testza.AssertEqual(t, MetricQuery{Context: b.Host.ClusterID, Usage: "memory", Minutes: 60, Refresh: 30 * time.Second, Target: ObjectRef{Context: b.Host.ClusterID, GVR: "core.v1.pods", Namespace: "shop", Name: "web-1"}}, reqs["used"].Metric)
	testza.AssertContains(t, reqs["bad"].Failed.Error, `a duration is written as 5m or 1h30m, not as "web-1"`)

	answer := func(s ...metrics.TimeSeries) *MetricAnswer { return &MetricAnswer{Known: true, Series: s} }
	b.Data = map[string]DataResult{
		"now":  answer(series("a", 1), series("b", 2)).Result(reqs["now"].Metric),
		"past": answer(series("a", 1, 2), series("b", 3, 4)).Result(reqs["past"].Metric),
		"used": answer(series("", 5, 6)).Result(reqs["used"].Metric),
	}
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, "2 a 1 2025-12-20T14:00:00Z", r.Model.Blocks[0].Text)
	testza.AssertEqual(t, "3", r.Model.Blocks[1].Text)
	fields := jsonOf(t, r.Model.Blocks[2])
	testza.AssertContains(t, fields, `"points":[5,6]`)
	testza.AssertContains(t, fields, "a sparkline draws one line, and the query gives 2: add them up, as sum(…) does")
	testza.AssertContains(t, fields, `"points":[1,2]`)
}

func TestChartOfQueries(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - chart:
      range: 15m
      series: [{label: Requests, query: "rate(requests{pod=~\"${metadata.name}.*\"}[5m])", unit: count}]
  - chart: {range: 15m, series: [{label: Memory, usage: memory}]}
`)
	b := baseBindings()
	b.Host.Capabilities = []string{"prometheus"}
	r := Evaluate(context.Background(), tm, b)
	eq(t, `{"t":"chart","k":"0","kind":"line","unit":"auto","range":"15m","rangeKey":"range:15m","min":"zero","height":"m","series":[{"label":"Requests","unit":"count","state":"pending"}]}`, jsonOf(t, r.Model.Blocks[0]))
	keys := slices.SortedFunc(maps.Keys(r.Metrics), func(a, b string) int { return strings.Compare(r.Metrics[b].Query, r.Metrics[a].Query) })
	testza.AssertLen(t, keys, 2)
	testza.AssertEqual(t, MetricQuery{Context: b.Host.ClusterID, Query: `rate(requests{pod=~"(?:web-1).*"}[5m])`, Minutes: 15, Refresh: 30 * time.Second}, r.Metrics[keys[0]])

	now := b.Host.Now
	for _, c := range []struct {
		answer MetricAnswer
		want   string
	}{
		{MetricAnswer{Known: true, Series: []metrics.TimeSeries{series("a", 1)}}, `[{"label":"Requests","unit":"count","points":[{"t":"2025-12-20T14:00:00Z","v":1}]}]`},
		{MetricAnswer{Known: true, Series: []metrics.TimeSeries{series("a", 1), series("b")}}, `[{"label":"Requests a","unit":"count","points":[{"t":"2025-12-20T14:00:00Z","v":1}]},{"label":"Requests b","unit":"count","points":[]}]`},
		{MetricAnswer{Known: true}, `[{"label":"Requests","unit":"count"}]`},
		{MetricAnswer{Known: true, Series: []metrics.TimeSeries{series("a", 1)}, Since: now.Add(-time.Minute), Error: "timeout"}, `[{"label":"Requests","unit":"count","points":[{"t":"2025-12-20T14:00:00Z","v":1}],"state":"stale","error":"timeout"}]`},
		{MetricAnswer{Unavailable: "none"}, `[{"label":"Requests","unit":"count","state":"unavailable","error":"none"}]`},
		{MetricAnswer{Error: "wrong", Fault: true}, `[{"label":"Requests","unit":"count","state":"error","error":"ui/t.yaml:8:41: wrong"}]`},
		{MetricAnswer{Error: "timeout"}, `[{"label":"Requests","unit":"count","state":"error","error":"timeout"}]`},
	} {
		b.Metrics = map[string]*MetricAnswer{keys[0]: {Known: c.answer.Known, Series: c.answer.Series, Since: c.answer.Since, Error: c.answer.Error, Fault: c.answer.Fault, Unavailable: c.answer.Unavailable}}
		r := Evaluate(context.Background(), tm, b)
		eq(t, c.want, jsonOf(t, r.Model.Blocks[0].Series))
		testza.AssertEqual(t, c.answer.Fault, len(r.Diagnostics) == 1)
	}

	// Without an object there is no usage.
	page := tmpl(t, "page", "", "label: P\nblocks:\n  - chart: {series: [{label: CPU, usage: cpu}]}\n")
	r = Evaluate(context.Background(), page, &Bindings{Host: b.Host})
	testza.AssertTrue(t, strings.Contains(jsonOf(t, r.Model.Blocks[0].Series), "there is no object whose usage could be shown"))
}
