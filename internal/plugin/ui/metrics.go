package ui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/metrics"
)

// Metrics (docs/PLUGIN_UI.md 3.4.2, 4.7.3). The evaluator writes the queries of a
// template with their values and reads what is known of the answers; the panel
// manager asks them.

const (
	// MaxQueries bounds what the charts of one panel ask for.
	MaxQueries = 32
	// MaxInstant and MaxRanged bound the series of an answer, for now and over time.
	MaxInstant = 500
	MaxRanged  = 50
	// maxDrawn bounds the lines of one query in a chart.
	maxDrawn = 20
)

// Ranges are the times a template can ask for and a user can choose, in minutes.
var Ranges = map[string]int{"15m": 15, "1h": 60, "6h": 360, "24h": 1440, "7d": 10080}

// MetricQuery is what a metric data source or a series of a chart asks of the
// metrics of the panel's cluster.
type MetricQuery struct {
	Context string
	// Query is PromQL; without it, Usage (cpu or memory) is that of Target.
	Query, Usage string
	// By is container for the Usage of each, else it is their sum.
	By     string
	Target ObjectRef
	// Minutes is how far back it goes, 0 for now only.
	Minutes int
	// Refresh is how often it is asked, which the answer does not depend on.
	Refresh time.Duration
}

// Identity is the same for queries with the same answer.
func (q MetricQuery) Identity() string {
	return strings.Join([]string{"metric", q.Context, strconv.Itoa(q.Minutes), q.Usage + q.By, q.Target.GVR, q.Target.Namespace, q.Target.Name, q.Query}, "|")
}

// MostSeries is how many series of the answer klados takes.
func (q MetricQuery) MostSeries() int {
	if q.Minutes > 0 {
		return MaxRanged
	}
	return MaxInstant
}

// MetricAnswer is what is known of a query's answer. It does not change.
type MetricAnswer struct {
	// Known: Series are the last ones there were. Incomplete is why there may be
	// more, or "".
	Known      bool
	Series     []metrics.TimeSeries
	Incomplete string
	// Since is when Series became out of date, zero while they are not.
	Since time.Time
	// Error is why the last question had no answer; Fault, that the query is wrong.
	Error string
	Fault bool
	// Unavailable is why nobody can be asked.
	Unavailable string

	once  sync.Once
	value []any
}

// data is what data.<name> reads: a map for each series, with its labels, and its
// points or, for now only, its t and v.
func (a *MetricAnswer) data(ranged bool) []any {
	a.once.Do(func() {
		a.value = make([]any, 0, len(a.Series))
		sample := func(p metrics.TimeSeriesPoint) map[string]any {
			return map[string]any{"t": sampleTime(p), "v": p.Value}
		}
		for _, s := range a.Series {
			labels := make(map[string]any, len(s.Labels))
			for k, v := range s.Labels {
				labels[k] = v
			}
			var one map[string]any
			if ranged {
				points := make([]any, len(s.Points))
				for i, p := range s.Points {
					points[i] = sample(p)
				}
				one = map[string]any{"points": points}
			} else if len(s.Points) == 0 {
				continue
			} else {
				one = sample(s.Points[len(s.Points)-1])
			}
			one["labels"] = labels
			a.value = append(a.value, one)
		}
	})
	return a.value
}

func sampleTime(p metrics.TimeSeriesPoint) string {
	return time.Unix(p.Timestamp, 0).UTC().Format(time.RFC3339)
}

// Result is what a metric data source that asked q gives; a may be nil.
func (a *MetricAnswer) Result(q MetricQuery) DataResult {
	switch {
	case a == nil:
		return DataResult{State: DataPending}
	case a.Known:
		return DataResult{State: DataReady, Value: a.data(q.Minutes > 0), Since: a.Since, Incomplete: a.Incomplete}
	case a.Unavailable != "":
		return DataResult{State: DataUnavailable, Error: a.Unavailable}
	case a.Error != "":
		return DataResult{State: DataError, Error: a.Error, Fault: a.Fault}
	}
	return DataResult{State: DataPending}
}

// metricSource is the query of a metric data source.
func (ev *ev) metricSource(src *pnode, s *bind) (q MetricQuery, r res) {
	m := src.child("metric")
	if m.litString("type") == "range" {
		q.Minutes = Ranges[orText(m.litString("range"), "1h")]
	}
	q.Refresh = 30 * time.Second
	if d, err := time.ParseDuration(src.litString("refresh")); err == nil {
		q.Refresh = d
	}
	return ev.metricQuery(q, m, s)
}

// metricQuery adds to q what m, a source or a series, asks for.
func (ev *ev) metricQuery(q MetricQuery, m *pnode, s *bind) (MetricQuery, res) {
	q.Context = ev.in.Host.ClusterID
	if q.Usage = m.litString("usage"); q.Usage != "" {
		of := ev.selfRef(s)
		if of == nil || of.GVR == "" {
			return q, res{st: stUnavailable, msg: "there is no object whose usage could be shown"}
		}
		q.By = m.litString("by")
		q.Target = ObjectRef{Context: q.Context, GVR: of.GVR, Namespace: of.Namespace, Name: of.Name}
		return q, res{}
	}
	r := ev.promQL(m.get("query"), s)
	q.Query = r.str()
	return q, r
}

// ask is what is known of the answer to q, which the panel manager asks from now on
// (Result.Metrics).
func (ev *ev) ask(q MetricQuery) *MetricAnswer {
	key := q.Identity()
	if _, ok := ev.queries[key]; !ok {
		if len(ev.queries) >= MaxQueries {
			return &MetricAnswer{Error: fmt.Sprintf("the charts of a panel ask for at most %d metrics", MaxQueries)}
		}
		if ev.queries == nil {
			ev.queries = map[string]MetricQuery{}
		}
		ev.queries[key] = q
	}
	return ev.in.Metrics[key]
}

// wrongQuery is the failure of a query that Prometheus refused.
func (ev *ev) wrongQuery(q *PromQL, msg string) res {
	return ev.fail(&Expr{Source: q.source, File: q.file, Line: q.line, Col: q.col}, stError, msg, "query")
}

// answer is what is known of the answer to q for what m asks: it has Series, or
// the reason why not. msg of a stale one is why it is.
func (ev *ev) answer(q MetricQuery, m *pnode, s *bind) (*MetricAnswer, res) {
	q, r := ev.metricQuery(q, m, s)
	if !r.ok() {
		return nil, r
	}
	return ev.answered(q, r, m)
}

func (ev *ev) answered(q MetricQuery, r res, m *pnode) (*MetricAnswer, res) {
	switch a := ev.ask(q); {
	case a == nil:
		return nil, res{st: stPending}
	case a.Known:
		if r.stale = r.stale || !a.Since.IsZero() && ev.in.Host.Now.Sub(a.Since) >= StaleAfter; r.stale {
			r.msg = a.Error
		}
		return a, r
	case a.Unavailable != "":
		return nil, res{st: stUnavailable, msg: a.Unavailable}
	case a.Fault:
		return nil, ev.wrongQuery(m.get("query").query, a.Error)
	case a.Error != "":
		return nil, res{st: stError, msg: a.Error}
	}
	return nil, res{st: stPending}
}

// measure is what is known of what a series of a chart asks for. of tells it from the
// others of the panel whatever the range is, and id is the query whose answer a is.
type measure struct {
	of, id string
	a      *MetricAnswer
	r      res
}

// measures are those of the series that have a query, or the usage of the object, over
// the last minutes; nil for others. chart is its key. When the user has chosen another
// range all of a chart keep the samples from before, as pending ones, until each has an
// answer or failed: a chart shows one range at a time, and its place does not go
// meanwhile.
func (ev *ev) measures(series []*pnode, chart string, minutes int, s *bind) []*measure {
	refresh := 30 * time.Second
	if minutes > 60 {
		refresh = time.Minute
	}
	out := make([]*measure, len(series))
	waits, before := false, false
	for i, sn := range series {
		if !sn.has("query") && !sn.has("usage") {
			continue
		}
		q, r := ev.metricQuery(MetricQuery{Minutes: minutes, Refresh: refresh}, sn, s)
		m := &measure{r: r}
		if out[i] = m; r.ok() {
			m.id = q.Identity()
			m.a, m.r = ev.answered(q, r, sn)
			q.Minutes = 0
			m.of = chart + "|" + q.Identity()
		}
		was := ev.in.Drew[m.of]
		waits = waits || m.r.st == stPending
		before = before || was != m.id && ev.in.Metrics[was].known()
	}
	for _, m := range out {
		if m == nil || m.of == "" {
			continue
		}
		if waits && before && (m.a != nil || m.r.st == stPending) {
			m.a, m.id, m.r = nil, ev.in.Drew[m.of], res{st: stPending}
			if was := ev.in.Metrics[m.id]; was.known() {
				m.a = was
			}
		}
		if m.a != nil {
			ev.drew[m.of] = m.id
		}
	}
	return out
}

func (a *MetricAnswer) known() bool { return a != nil && a.Known }

// measured are the lines of a chart's series for what is known.
func (ev *ev) measured(sn *pnode, one Series, m *measure) []*Series {
	a, r := m.a, m.r
	one.Unit = orText(one.Unit, map[string]string{"cpu": "cpu", "memory": "bytes"}[sn.litString("usage")])
	if one.State, one.Error = r.st.state(), r.msg; r.stale {
		one.State = stateStale
	}
	if a == nil || len(a.Series) == 0 {
		return []*Series{&one}
	}
	if a.Incomplete != "" {
		ev.notice(a.Incomplete)
	}
	drawn := a.Series[:min(len(a.Series), maxDrawn)]
	if len(drawn) < len(a.Series) {
		ev.notice(fmt.Sprintf("Only %d of the %d lines of %q are here.", len(drawn), len(a.Series), one.Label))
	}
	differs := differing(drawn)
	out := make([]*Series, len(drawn))
	for i, line := range drawn {
		ser := one
		if len(drawn) > 1 {
			ser.Label = ev.out(strings.TrimSpace(one.Label + " " + nameOf(line.Labels, differs)))
		}
		points := line.Points[len(line.Points)-ev.points(len(line.Points), chartPointBytes):]
		ser.Points = make([]Point, len(points))
		for j, p := range points {
			ser.Points[j] = Point{T: sampleTime(p), V: p.Value}
		}
		out[i] = &ser
	}
	return out
}

// differing are the labels that tell series apart.
func differing(series []metrics.TimeSeries) []string {
	names := map[string]bool{}
	for _, s := range series {
		for k := range s.Labels {
			names[k] = true
		}
	}
	for k := range names {
		if !slices.ContainsFunc(series, func(s metrics.TimeSeries) bool { return s.Labels[k] != series[0].Labels[k] }) {
			delete(names, k)
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func nameOf(labels map[string]string, names []string) string {
	var parts []string
	for _, k := range names {
		if labels[k] != "" {
			parts = append(parts, labels[k])
		}
	}
	return strings.Join(parts, ", ")
}
