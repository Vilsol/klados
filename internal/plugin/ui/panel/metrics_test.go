package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// prometheus answers by script; without one, with how often it was asked.
type prometheus struct {
	mu      sync.Mutex
	n       int
	asked   []string
	running int
	most    int
	answer  func(ctx context.Context, n int, q ui.MetricQuery) ([]metrics.TimeSeries, error)
}

func (p *prometheus) AskMetrics(ctx context.Context, q ui.MetricQuery, _ metrics.Bounds) ([]metrics.TimeSeries, error) {
	p.mu.Lock()
	p.n++
	p.running++
	p.most = max(p.most, p.running)
	n, answer := p.n, p.answer
	p.asked = append(p.asked, fmt.Sprintf("%s %dm %s%s", q.Context, q.Minutes, q.Query, q.Usage))
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.running--; p.mu.Unlock() }()
	if answer != nil {
		return answer(ctx, n, q)
	}
	return line(float64(n)), nil
}

func line(values ...float64) []metrics.TimeSeries {
	s := metrics.TimeSeries{Labels: map[string]string{"pod": "a"}}
	for i, v := range values {
		s.Points = append(s.Points, metrics.TimeSeriesPoint{Timestamp: int64(60 * i), Value: v})
	}
	return []metrics.TimeSeries{s}
}

func (p *prometheus) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.asked
	slices.Sort(out)
	p.asked = nil
	return out
}

func (p *prometheus) script(fn func(ctx context.Context, n int, q ui.MetricQuery) ([]metrics.TimeSeries, error)) {
	p.mu.Lock()
	p.answer = fn
	p.mu.Unlock()
}

func (w *world) withMetrics() *prometheus {
	p := &prometheus{}
	w.m.cfg.Metrics = p
	w.locked(func() {
		x := w.plugins["test-plugin"]
		x.Metrics = true
		w.plugins["test-plugin"] = x
		w.facts.Capabilities = []string{"prometheus"}
	})
	return p
}

// lines are the series of the first chart that win shows.
func (win *window) lines() string {
	synctest.Wait()
	var m struct {
		Blocks []struct {
			T, Range, RangeKey string
			Series             []ui.Series
		}
	}
	testza.AssertNoError(win.t, json.Unmarshal(win.Current().Model, &m))
	for _, b := range m.Blocks {
		if b.T != "chart" {
			continue
		}
		out := []string{strings.TrimSpace(b.Range + " " + b.RangeKey)}
		for _, s := range b.Series {
			text := s.Label + ":"
			for _, p := range s.Points {
				text += fmt.Sprintf(" %g", p.V)
			}
			if s.State != "" {
				text += fmt.Sprintf(" (%s) %s", s.State, s.Error)
			}
			out = append(out, strings.TrimSpace(text))
		}
		return strings.Join(out, " | ")
	}
	return "no chart"
}

const alertsTab = `label: A
data:
  up: {metric: {query: "up{pod=\"${metadata.name}\"}"}, refresh: 10s}
blocks:
  - text: "${string(data.up[0].v)} ${data.up[0].labels.pod}"
`

func TestMetricSourceOnAPanel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"a": alertsTab})
		prom := w.withMetrics()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		w.put(pod("b"), "u2", phase("Running"))
		a, also := w.open(tab("a", "a")), w.open(tab("a", "a"))
		time.Sleep(Interval)
		a.expect("live: 1 a")
		also.expect("live: 1 a")
		b := w.open(tab("a", "b"))
		time.Sleep(time.Second)
		b.expect("live: 2 a")
		testza.AssertEqual(t, []string{`k1 0m up{pod="a"}`, `k1 0m up{pod="b"}`}, prom.take(), "windows that ask the same ask once")

		time.Sleep(10 * time.Second)
		testza.AssertEqual(t, 2, len(prom.take()), "asked again every so often")

		// A change of the object is no new question, unless the query reads it.
		w.put(pod("a"), "u1", phase("Failed"))
		time.Sleep(time.Second)
		testza.AssertEqual(t, 0, len(prom.take()))

		a.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		also.Update(realtime.PanelHost{Locale: "en", Hidden: true})
		b.Close()
		synctest.Wait()
		prom.take()
		time.Sleep(10 * time.Minute)
		testza.AssertEqual(t, 0, len(prom.take()), "nobody looks")
		a.Update(realtime.PanelHost{Locale: "en"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, []string{`k1 0m up{pod="a"}`}, prom.take())

		a.Panel.(*handle).ev.Refresh([]string{"other"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, 0, len(prom.take()))
		a.Panel.(*handle).ev.Refresh([]string{"up"})
		time.Sleep(time.Second)
		testza.AssertEqual(t, 1, len(prom.take()))

		a.Close()
		also.Close()
		testza.AssertEqual(t, "1 fact watches", w.held(), "the answers are kept a while")
		time.Sleep(answerKept)
		testza.AssertEqual(t, "", w.held())
	})
}

func TestMetricsInTrouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"a": alertsTab})
		prom := w.withMetrics()
		defer w.m.Close()
		w.locked(func() { w.facts.Capabilities, w.facts.Measuring = nil, true })
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("a", "a"))
		time.Sleep(time.Minute)
		win.expect("live: (pending)")

		w.setFacts(func(f *Facts) { f.Measuring = false })
		time.Sleep(time.Second)
		win.expect("live: (unavailable)")
		testza.AssertContains(t, string(win.Current().Model), "klados found no Prometheus on this cluster. Its address can be given in the cluster's settings")
		testza.AssertEqual(t, 0, len(prom.take()))

		w.setFacts(func(f *Facts) { f.Capabilities = []string{"prometheus"} })
		time.Sleep(time.Second)
		win.expect("live: 1 a")

		// It goes on with what it knows, and asks less and less often.
		prom.script(func(context.Context, int, ui.MetricQuery) ([]metrics.TimeSeries, error) {
			return nil, &metrics.QueryError{Status: 503, Message: "no endpoints\navailable"}
		})
		time.Sleep(15 * time.Second)
		win.expect("stale: 1 a (stale) [The metrics are not up to date: prometheus HTTP 503: no endpoints available]")
		prom.take()
		time.Sleep(time.Hour)
		testza.AssertTrue(t, len(prom.take()) < 20)

		// While the cluster is away nothing is asked; then at once.
		w.setFacts(func(f *Facts) { f.Trouble = "the cluster is away" })
		time.Sleep(time.Second)
		prom.take()
		prom.script(nil)
		time.Sleep(time.Hour)
		testza.AssertEqual(t, 0, len(prom.take()))
		win.expect("stale: 1 a (stale) [the cluster is away]")
		w.setFacts(func(f *Facts) { f.Trouble = "" })
		time.Sleep(time.Second)
		testza.AssertEqual(t, 1, len(prom.take()))
		testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
		win.Close()
	})
}

func TestWrongQueryIsTheTemplatesFault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"a": alertsTab, "c": "label: C\nblocks:\n  - chart: {series: [{label: Up, query: \"up{\"}]}\n"})
		prom := w.withMetrics()
		defer w.m.Close()
		prom.script(func(context.Context, int, ui.MetricQuery) ([]metrics.TimeSeries, error) {
			return nil, &metrics.QueryError{Status: 400, Type: "bad_data", Message: "1:3: parse error"}
		})
		w.put(pod("a"), "u1", phase("Running"))
		win, chart := w.open(tab("a", "a")), w.open(tab("c", "a"))
		time.Sleep(time.Second)
		win.expect("live: (error)")
		testza.AssertContains(t, string(win.Current().Model), "ui/a.yaml:7:24: Prometheus refuses the query: 1:3: parse error")
		testza.AssertEqual(t, "1h range:1h | Up: (error) ui/c.yaml:7:42: Prometheus refuses the query: 1:3: parse error", chart.lines())
		var kinds []string
		for _, f := range w.m.Failures("test-plugin", 1) {
			kinds = append(kinds, fmt.Sprintf("%s:%d %s %s", f.File, f.Line, f.Kind, f.Expr))
		}
		testza.AssertContains(t, strings.Join(kinds, "\n"), `ui/a.yaml:7 query up{pod="${metadata.name}"}`)

		// Without the permission nothing is asked.
		w.locked(func() {
			p := w.plugins["test-plugin"]
			p.Metrics = false
			w.plugins["test-plugin"] = p
		})
		prom.take()
		w.put(pod("b"), "u2", phase("Running"))
		b := w.open(tab("a", "b"))
		time.Sleep(time.Second)
		b.expect("live: (error)")
		testza.AssertContains(t, string(b.Current().Model), "Not permitted: the plugin does not declare permissions.metrics")
		testza.AssertEqual(t, 0, len(prom.take()))
		win.Close()
		chart.Close()
		b.Close()
	})
}

const chartTab = `label: C
let: {ns: "'shop'"}
blocks:
  - chart:
      range: 1h
      series:
        - {label: Requests, query: "rate(requests{ns=\"${let.ns}\"}[5m])"}
        - {label: CPU, usage: cpu}
        - {label: Own, data: "[{'t': timestamp('2026-01-01T00:00:00Z'), 'v': 7.0}]"}
`

func TestChartQueries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"c": chartTab})
		prom := w.withMetrics()
		defer w.m.Close()
		prom.script(func(_ context.Context, _ int, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
			if q.Usage != "" {
				return line(3, 4), nil
			}
			return append(line(1, 2), metrics.TimeSeries{Labels: map[string]string{"pod": "b"}, Points: []metrics.TimeSeriesPoint{{Timestamp: 60, Value: 9}}}), nil
		})
		w.put(pod("a"), "u1", phase("Running"))
		win, other := w.open(tab("c", "a")), w.open(tab("c", "a"))
		testza.AssertEqual(t, "1h range:1h | Requests: (pending) | CPU: (pending) | Own: 7", win.lines())
		time.Sleep(time.Second)
		all := "1h range:1h | Requests a: 1 2 | Requests b: 9 | CPU: 3 4 | Own: 7"
		testza.AssertEqual(t, all, win.lines())
		testza.AssertEqual(t, []string{"k1 60m cpu", `k1 60m rate(requests{ns="shop"}[5m])`}, prom.take())

		// The range is that window's.
		win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"range:1h": "6h"}})
		time.Sleep(time.Second)
		testza.AssertEqual(t, "6h"+strings.TrimPrefix(all, "1h"), win.lines())
		testza.AssertEqual(t, all, other.lines())
		testza.AssertEqual(t, []string{"k1 360m cpu", `k1 360m rate(requests{ns="shop"}[5m])`}, prom.take())
		other.Close()
		time.Sleep(2 * time.Minute)
		for _, q := range prom.take() {
			testza.AssertContains(t, q, "360m", "the other range is asked by nobody")
		}
		win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"range:1h": "1y"}})
		time.Sleep(time.Second)
		testza.AssertEqual(t, all, win.lines())
		win.Close()
	})
}

// Until all samples of the range that the user chose are there, or failed, the chart
// keeps those of the last one that it showed, and says that they are not the ones.
func TestChartOfAnotherRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"c": chartTab})
		prom := w.withMetrics()
		defer w.m.Close()
		held := map[string]chan error{}
		for _, q := range []string{"360", "360cpu", "1440", "1440cpu", "10080", "10080cpu"} {
			held[q] = make(chan error, 1)
		}
		prom.script(func(_ context.Context, _ int, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
			if answer := held[fmt.Sprint(q.Minutes, q.Usage)]; answer != nil {
				if err := <-answer; err != nil {
					return nil, err
				}
			}
			return line(float64(q.Minutes)), nil
		})
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("c", "a"))
		choose := func(r string) {
			win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"range:1h": r}})
			time.Sleep(time.Second)
		}
		choose("1h")
		testza.AssertEqual(t, "1h range:1h | Requests: 60 | CPU: 60 | Own: 7", win.lines())
		const before = " range:1h | Requests: 60 (pending) | CPU: 60 (pending) | Own: 7"
		choose("6h")
		testza.AssertEqual(t, "6h"+before, win.lines())
		held["360"] <- nil
		time.Sleep(time.Second)
		testza.AssertEqual(t, "6h"+before, win.lines(), "one range at a time")
		choose("24h")
		testza.AssertEqual(t, "24h"+before, win.lines())
		prom.take()
		time.Sleep(5 * time.Second)
		for _, q := range prom.take() {
			testza.AssertFalse(t, strings.Contains(q, " 60m "), "nobody asks for what is only kept")
		}
		held["360cpu"] <- nil
		held["1440"] <- nil
		held["1440cpu"] <- nil
		time.Sleep(time.Second)
		testza.AssertEqual(t, "24h range:1h | Requests: 1440 | CPU: 1440 | Own: 7", win.lines())

		choose("7d")
		testza.AssertEqual(t, "7d range:1h | Requests: 1440 (pending) | CPU: 1440 (pending) | Own: 7", win.lines())
		held["10080"] <- errors.New("no route")
		time.Sleep(time.Second)
		testza.AssertEqual(t, "7d range:1h | Requests: (error) no route | CPU: 1440 (pending) | Own: 7", win.lines())
		close(held["10080cpu"])
		time.Sleep(time.Second)
		testza.AssertEqual(t, "7d range:1h | Requests: (error) no route | CPU: 10080 | Own: 7", win.lines())
		close(held["10080"])
		win.Close()
	})
}

// heldBack has the queries over these minutes, and of this usage, wait for a value.
func (p *prometheus) heldBack(queries ...string) map[string]chan struct{} {
	held := map[string]chan struct{}{}
	for _, q := range queries {
		held[q] = make(chan struct{})
	}
	p.script(func(_ context.Context, _ int, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
		if answer := held[fmt.Sprint(q.Minutes, q.Usage)]; answer != nil {
			<-answer
		}
		return line(float64(q.Minutes)), nil
	})
	return held
}

func (win *window) chooseRange(r string) {
	win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"range:1h": r}})
	time.Sleep(time.Second)
}

// Who goes back to the range that was only kept has it read again.
func TestChartOfTheRangeBeforeAfterAll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"c": chartTab})
		prom := w.withMetrics()
		defer w.m.Close()
		held := prom.heldBack("360", "360cpu")
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("c", "a"))
		win.chooseRange("1h")
		win.chooseRange("6h")
		win.chooseRange("1h")
		testza.AssertEqual(t, "1h range:1h | Requests: 60 | CPU: 60 | Own: 7", win.lines())
		close(held["360"])
		close(held["360cpu"])
		time.Sleep(time.Second)
		prom.take()
		time.Sleep(5 * time.Minute)
		testza.AssertTrue(t, len(prom.take()) > 10, "it is read again and again")
		win.Close()
	})
}

const twoCharts = `label: C
blocks:
  - chart: {range: 1h, series: [{label: Requests, query: requests}, {label: CPU, usage: cpu}]}
  - chart: {range: 1h, series: [{label: Requests, query: requests}]}
  - text: "${status.phase}"
`

// A chart shows one range at a time, also when another one with the same query goes on.
func TestChartsOfOneQueryAndAnotherRange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"c": twoCharts})
		prom := w.withMetrics()
		defer w.m.Close()
		held := prom.heldBack("360", "360cpu")
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("c", "a"))
		win.chooseRange("1h")
		win.chooseRange("6h")
		close(held["360"])
		for _, p := range []string{"Failed", "Running"} {
			time.Sleep(time.Second)
			testza.AssertEqual(t, "6h range:1h | Requests: 60 (pending) | CPU: 60 (pending)", win.lines())
			w.put(pod("a"), "u1", phase(p))
		}
		close(held["360cpu"])
		time.Sleep(time.Second)
		testza.AssertEqual(t, "6h range:1h | Requests: 360 | CPU: 360", win.lines())
		win.Close()
	})
}

// meanwhile has something happen once while a panel is evaluated.
type meanwhile struct {
	*world
	do func()
}

func (m *meanwhile) Kinds(id string) ui.Kinds {
	if do := m.do; do != nil {
		m.do = nil
		do()
	}
	return m.world.Kinds(id)
}

// Another range is chosen while the panel of another window is evaluated.
func TestChartOfAnotherRangeMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		during := &meanwhile{world: w}
		w.m.cfg.Clusters = during
		w.install("test-plugin", map[string]string{"c": twoCharts})
		prom := w.withMetrics()
		defer w.m.Close()
		held := prom.heldBack("360", "360cpu")
		w.put(pod("a"), "u1", phase("Running"))
		win, other := w.open(tab("c", "a")), w.open(tab("c", "a"))
		other.chooseRange("24h")
		testza.AssertEqual(t, "1h range:1h | Requests: 60 | CPU: 60", win.lines())
		during.do = func() { win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"range:1h": "6h"}}) }
		w.put(pod("a"), "u1", phase("Failed"))
		time.Sleep(time.Second)
		testza.AssertEqual(t, "6h range:1h | Requests: 60 (pending) | CPU: 60 (pending)", win.lines())
		close(held["360"])
		close(held["360cpu"])
		win.Close()
		other.Close()
	})
}

func TestUsageIsCollectedWithoutPrometheus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"c": "label: C\nblocks:\n  - chart: {series: [{label: CPU, usage: cpu}, {label: Q, query: up}]}\n"})
		prom := w.withMetrics()
		defer w.m.Close()
		w.locked(func() { w.facts.Capabilities = []string{"metricsServer"} })
		prom.script(func(_ context.Context, n int, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
			return []metrics.TimeSeries{{Points: []metrics.TimeSeriesPoint{{Timestamp: time.Now().Unix(), Value: float64(n)}}}}, nil
		})
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("c", "a"))
		time.Sleep(61 * time.Second)
		testza.AssertEqual(t, "1h | CPU: 1 2 3 | Q: (unavailable) klados found no Prometheus on this cluster. Its address can be given in the cluster's settings", win.lines())
		win.Close()
	})
}

func TestMetricsAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		// Of 60 charts, whose queries are all others.
		w.install("test-plugin", map[string]string{"c": "label: C\nblocks:\n  - repeat: \"lists.range(60)\"\n    as: i\n    max: 60\n    blocks:\n      - chart: {series: [{label: Q, query: \"up > ${i}\"}]}\n"})
		prom := w.withMetrics()
		defer w.m.Close()
		prom.script(func(ctx context.Context, n int, q ui.MetricQuery) ([]metrics.TimeSeries, error) {
			time.Sleep(time.Second)
			return line(1), nil
		})
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("c", "a"))
		time.Sleep(time.Second)
		testza.AssertTrue(t, len(prom.take()) <= 5)
		time.Sleep(5 * time.Minute)
		prom.mu.Lock()
		testza.AssertEqual(t, queriesAtOnce, prom.most)
		distinct := map[string]bool{}
		for _, q := range prom.asked {
			distinct[q] = true
		}
		prom.mu.Unlock()
		testza.AssertTrue(t, len(distinct) <= ui.MaxQueries)
		testza.AssertContains(t, string(win.Current().Model), "the charts of a panel ask for at most 32 metrics")

		prom.script(func(context.Context, int, ui.MetricQuery) ([]metrics.TimeSeries, error) {
			out := make([]metrics.TimeSeries, ui.MaxRanged+1)
			for i := range out {
				out[i] = metrics.TimeSeries{Labels: map[string]string{"pod": fmt.Sprintf("p%02d", i)}, Points: line(1)[0].Points}
			}
			return out, nil
		})
		time.Sleep(2 * time.Minute)
		testza.AssertContains(t, string(win.Current().Model), "Only 50 of the results of a query are here.")
		testza.AssertContains(t, string(win.Current().Model), "Only 20 of the 50 lines of \\\"Q\\\" are here.")
		win.Close()
	})
}

func TestAnswersAreBounded(t *testing.T) {
	w := newWorld(t)
	defer w.m.Close()
	w.withMetrics()
	big := make([]metrics.TimeSeriesPoint, maxAnswerBytes/16/2)
	m := &meter{asked: map[string]*metric{}}
	read := &metric{holds: map[*metricHold]struct{}{{}: {}}}
	m.asked["read"], m.asked["unread"] = read, &metric{}
	testza.AssertNoError(t, m.store(m.asked["unread"], []metrics.TimeSeries{{Points: big}}))
	testza.AssertNoError(t, m.store(read, []metrics.TimeSeries{{Points: big}}), "what nobody reads makes room")
	testza.AssertEqual(t, 1, len(m.asked))
	next := &metric{holds: map[*metricHold]struct{}{{}: {}}}
	m.asked["next"] = next
	testza.AssertNotNil(t, m.store(next, []metrics.TimeSeries{{Points: big}}))
	testza.AssertEqual(t, read.bytes, m.bytes)
}

// What klados panics at when no panel waits for it, with an answer or a change of the
// cluster, is told on the panels, and tried again.
func TestMetrics_APanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		count := caught.Expect(t)
		w := newWorld(t)
		w.install("test-plugin", map[string]string{"a": alertsTab})
		prom := w.withMetrics()
		defer w.m.Close()
		w.put(pod("a"), "u1", phase("Running"))
		win := w.open(tab("a", "a"))
		time.Sleep(time.Second)
		win.expect("live: 1 a")

		// Whoever hears of an answer first fails, once each time that this is set.
		var falls atomic.Bool
		q := ui.MetricQuery{Context: "k1", Query: "other", Refresh: 10 * time.Second}
		h := w.m.meters.hold("test-plugin", q, func() {
			if falls.Swap(false) {
				panic("on purpose")
			}
		})
		time.Sleep(time.Second)
		h.look()
		testza.AssertEqual(t, "", h.got.Error)

		for what, cause := range map[string]func(){
			"an answer":           func() {},
			"a change of cluster": func() { w.setFacts(func(f *Facts) { f.Trouble = "away" }) },
		} {
			before := count()
			falls.Store(true)
			cause()
			// No longer than to the first: the next answer is a good one again.
			for range 110 {
				time.Sleep(100 * time.Millisecond)
				synctest.Wait()
				if count() > before {
					break
				}
			}
			testza.AssertEqual(t, before+1, count(), what)
			testza.AssertTrue(t, h.look(), what)
			testza.AssertTrue(t, h.got.Known, what)
			testza.AssertEqual(t, caught.Err.Error(), h.got.Error, what)
			w.setFacts(func(f *Facts) { f.Trouble = "" })
			prom.take()
			time.Sleep(65 * time.Second) // to between two answers, which come every 10 s
			testza.AssertTrue(t, len(prom.take()) > 5, what)
			h.look()
			testza.AssertEqual(t, "", h.got.Error, what)
		}
		h.close()
		win.Close()
	})
}
