package panel

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// Bounds of what the templates of one plugin ask of one cluster's metrics.
const (
	queriesAtOnce = 2
	// queryPause is the least time between the starts of two.
	queryPause = 200 * time.Millisecond
	queryTime  = 10 * time.Second
	queryBytes = 4 << 20
	// queryRest: one that took long is asked again after so many times as long at
	// the earliest.
	queryRest = 10
	// One that failed is asked again after queryRetry, then after twice as long
	// each time.
	queryRetry    = 10 * time.Second
	maxQueryRetry = 5 * time.Minute
	// answerKept is how long an answer is kept that no panel reads.
	answerKept     = time.Minute
	maxAnswers     = 256
	maxAnswerBytes = 16 << 20
	// maxCollected are the samples kept of a usage of which only the present is
	// known (metrics-server).
	maxCollected = 240
)

// Metrics is services.MetricsService.
type Metrics interface {
	AskMetrics(ctx context.Context, q ui.MetricQuery, b metrics.Bounds) ([]metrics.TimeSeries, error)
}

// meters have the answers to the queries of all templates. Equal queries of a
// plugin share one, which is asked again and again while a window shows a panel
// that reads it.
type meters struct {
	m *Manager

	mu    sync.Mutex // of everything below
	ended bool
	held  map[meterKey]*meter
}

type meterKey struct{ plugin, context string }

// meter is one plugin's on one cluster.
type meter struct {
	key     meterKey
	unwatch func()
	facts   Facts
	asked   map[string]*metric // by ui.MetricQuery.Identity
	bytes   int
	running int
	next    time.Time // when another may be asked
	timer   *time.Timer
}

type metric struct {
	q       ui.MetricQuery
	holds   map[*metricHold]struct{}
	left    time.Time // the last hold did
	due     time.Time
	running bool
	fails   int
	bytes   int
	answer  *ui.MetricAnswer
	changed bool // the holds are to be told
}

// metricHold is one panel's hold on an answer.
type metricHold struct {
	ms      *meters
	of      *meter  // nil when refused
	metric  *metric // in it
	refresh time.Duration
	wants   bool
	changed func()
	got     *ui.MetricAnswer // what the panel last saw
}

// locked runs fn, plans what comes next on the meter that it gives, and tells the
// panels whose answers changed.
func (ms *meters) locked(fn func() *meter) {
	var tell []func()
	func() {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		t := fn()
		ms.plan(t, time.Now())
		for _, x := range t.asked {
			if x.changed {
				x.changed = false
				for h := range x.holds {
					tell = append(tell, h.changed)
				}
			}
		}
	}()
	for _, fn := range tell {
		fn()
	}
}

// later runs fn, for which no panel waits. If klados fails at it, the panels of t say
// that of what they show, and it goes on after a while.
func (ms *meters) later(t *meter, fn func()) {
	defer caught.Panic(ms.m.ctx, "taking in the metrics of a cluster", func(err error) {
		var tell []func()
		func() {
			ms.mu.Lock()
			defer ms.mu.Unlock()
			if ms.ended || ms.held[t.key] != t {
				return
			}
			for _, x := range t.asked {
				if x.answer != nil && x.answer.Unavailable != "" {
					continue
				}
				x.answer, x.changed = x.outdated(err.Error(), false), false
				for h := range x.holds {
					tell = append(tell, h.changed)
				}
			}
			if t.timer != nil {
				t.timer.Stop()
			}
			t.timer = time.AfterFunc(queryRetry, func() { ms.goOn(t) })
		}()
		for _, fn := range tell {
			fn()
		}
	})
	fn()
}

func (ms *meters) goOn(t *meter) {
	ms.later(t, func() { ms.locked(func() *meter { return t }) })
}

func (ms *meters) close() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.ended = true
	for _, t := range ms.held {
		ms.forget(t)
	}
}

func (ms *meters) forget(t *meter) {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	t.unwatch()
	delete(ms.held, t.key)
}

// hold follows the answer to q for a panel of plugin; changed runs after there is
// another one. It must not block.
func (ms *meters) hold(plugin string, q ui.MetricQuery, changed func()) *metricHold {
	h := &metricHold{ms: ms, refresh: q.Refresh, wants: true, changed: changed}
	key, facts := meterKey{plugin, q.Context}, ms.m.cfg.Clusters.Facts(q.Context)
	ms.locked(func() *meter {
		t := ms.held[key]
		if t == nil {
			t = ms.open(key, facts)
		}
		id := q.Identity()
		x := t.asked[id]
		if x == nil {
			if len(t.asked) >= maxAnswers && !t.evict() {
				h.got = &ui.MetricAnswer{Error: fmt.Sprintf("a plugin asks for at most %d metrics of a cluster at a time", maxAnswers)}
				return t
			}
			x = &metric{q: q, holds: map[*metricHold]struct{}{}, due: time.Now()}
			t.asked[id] = x
			t.settle(x)
		}
		h.of, h.metric, h.got = t, x, x.answer
		x.holds[h] = struct{}{}
		return t
	})
	return h
}

func (ms *meters) open(key meterKey, facts Facts) *meter {
	t := &meter{key: key, facts: facts, asked: map[string]*metric{}}
	t.unwatch = ms.m.cfg.Clusters.Watch(key.context, func() {
		// Whoever calls this may hold locks that Facts needs.
		time.AfterFunc(0, func() {
			ms.later(t, func() {
				now := ms.m.cfg.Clusters.Facts(key.context)
				ms.locked(func() *meter { t.know(now); return t })
			})
		})
	})
	ms.held[key] = t
	return t
}

func (h *metricHold) with(fn func()) {
	if h.of != nil {
		h.ms.locked(func() *meter { fn(); return h.of })
	}
}

// look reads the answer again, and tells whether it is another.
func (h *metricHold) look() bool {
	if h.of == nil {
		return false
	}
	was := h.got
	h.ms.mu.Lock()
	h.got = h.metric.answer
	h.ms.mu.Unlock()
	return h.got != was
}

func (h *metricHold) want(wants bool) { h.with(func() { h.wants = wants }) }

func (h *metricHold) again() { h.with(func() { h.metric.due = time.Now() }) }

func (h *metricHold) close() {
	h.with(func() {
		delete(h.metric.holds, h)
		h.metric.left = time.Now()
	})
}

func (h *metricHold) outdatedSince() time.Time {
	if h.got == nil || !h.got.Known {
		return time.Time{}
	}
	return h.got.Since
}

func (x *metric) put(a *ui.MetricAnswer) { x.answer, x.changed = a, true }

// outdated marks what is known as out of date, because of why.
func (x *metric) outdated(why string, fault bool) *ui.MetricAnswer {
	a := &ui.MetricAnswer{Error: why, Fault: fault}
	if was := x.answer; was != nil && was.Known {
		a.Known, a.Series, a.Incomplete, a.Since = true, was.Series, was.Incomplete, was.Since
		if a.Since.IsZero() {
			a.Since = time.Now()
		}
	}
	return a
}

// know takes in what klados found out about the cluster.
func (t *meter) know(now Facts) {
	was := t.facts
	t.facts = now
	if was.Trouble == now.Trouble && was.Measuring == now.Measuring && slices.Equal(was.Capabilities, now.Capabilities) {
		return
	}
	for _, x := range t.asked {
		if t.settle(x); t.why(x.q) == "" {
			x.due, x.fails = time.Now(), 0
		}
	}
}

// settle gives x what there is to say without asking.
func (t *meter) settle(x *metric) {
	switch why := t.why(x.q); {
	case t.facts.Trouble != "":
		if x.answer != nil && x.answer.Known && x.answer.Since.IsZero() {
			x.put(x.outdated(t.facts.Trouble, false))
		}
	case why != "":
		x.put(&ui.MetricAnswer{Unavailable: why})
	case x.answer != nil && x.answer.Unavailable != "":
		x.put(nil)
	}
}

// why is why nobody can be asked for q on the cluster, or "".
func (t *meter) why(q ui.MetricQuery) string {
	has := func(c string) bool { return slices.Contains(t.facts.Capabilities, c) }
	switch {
	case t.facts.Measuring || has("prometheus") || q.Usage != "" && has("metricsServer"):
		return ""
	case q.Usage != "":
		return "klados found neither Prometheus nor metrics-server on this cluster"
	}
	return "klados found no Prometheus on this cluster. Its address can be given in the cluster's settings"
}

func (x *metric) wanted() bool {
	for h := range x.holds {
		if h.wants {
			return true
		}
	}
	return false
}

// refresh is how often the panels that show x want it.
func (x *metric) refresh() time.Duration {
	least := maxQueryRetry
	for h := range x.holds {
		least = min(least, h.refresh)
	}
	return least
}

// plan asks what is due the longest, if something may be asked now, and comes back
// when there is something to do. ms.mu held.
func (ms *meters) plan(t *meter, now time.Time) {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if ms.ended || ms.held[t.key] != t {
		return
	}
	var next time.Time
	at := func(when time.Time) {
		if next.IsZero() || when.Before(next) {
			next = when
		}
	}
	var first *metric
	for id, x := range t.asked {
		switch {
		case x.running:
		case len(x.holds) == 0:
			if until := x.left.Add(answerKept); now.Before(until) {
				at(until)
			} else {
				t.drop(id)
			}
		case !t.facts.Measuring && t.facts.Trouble == "" && t.why(x.q) == "" && x.wanted() && (first == nil || x.due.Before(first.due)):
			first = x
		}
	}
	if len(t.asked) == 0 {
		ms.forget(t)
		return
	}
	if first != nil && t.running < queriesAtOnce {
		due := first.due
		if t.next.After(due) {
			due = t.next
		}
		if !now.Before(due) {
			ms.ask(t, first)
			t.next = now.Add(queryPause)
			due = t.next
		}
		at(due)
	}
	if !next.IsZero() {
		t.timer = time.AfterFunc(next.Sub(now), func() { ms.goOn(t) })
	}
}

func (t *meter) drop(id string) {
	t.bytes -= t.asked[id].bytes
	delete(t.asked, id)
}

// evict drops the answer that nobody has read for the longest.
func (t *meter) evict() bool {
	oldest := ""
	for id, x := range t.asked {
		if len(x.holds) == 0 && !x.running && (oldest == "" || x.left.Before(t.asked[oldest].left)) {
			oldest = id
		}
	}
	if oldest != "" {
		t.drop(oldest)
	}
	return oldest != ""
}

func (ms *meters) ask(t *meter, x *metric) {
	x.running = true
	t.running++
	start, facts := time.Now(), t.facts
	ms.m.wg.Go(func() {
		series, err := caught.Do(ms.m.ctx, "asking for metrics", func() ([]metrics.TimeSeries, error) {
			return ms.m.cfg.Metrics.AskMetrics(ms.m.ctx, x.q, metrics.Bounds{Time: queryTime, Series: x.q.MostSeries(), Bytes: queryBytes})
		})
		took := time.Since(start)
		slox.Debug(ms.m.ctx, "plugin asked for metrics", "plugin", t.key.plugin, "context", t.key.context, "minutes", x.q.Minutes, "took", took, "series", len(series), "failed", err != nil)
		ms.later(t, func() {
			ms.locked(func() *meter {
				x.running = false
				t.running--
				// Else know has said why, and asks again.
				if !ms.ended && (err == nil || t.facts.Trouble == facts.Trouble && t.why(x.q) == "") {
					t.answered(ms, x, series, err, took)
				}
				return t
			})
		})
	})
}

func (t *meter) answered(ms *meters, x *metric, series []metrics.TimeSeries, err error, took time.Duration) {
	a := &ui.MetricAnswer{Known: true, Series: series}
	if err == nil {
		if most := x.q.MostSeries(); len(series) > most {
			a.Series, a.Incomplete = series[:most], fmt.Sprintf("Only %d of the results of a query are here.", most)
		}
		if x.q.Usage != "" && x.q.Minutes > 0 && x.answer != nil {
			a.Series = collect(x.answer.Series, a.Series, x.q.Minutes)
		}
		err = t.store(x, a.Series)
	}
	if err != nil {
		why, fault := explain(err)
		if x.fails == 0 {
			kind := "query refused"
			if !fault {
				kind = why
			}
			slox.Warn(ms.m.ctx, "plugin got no metrics", "plugin", t.key.plugin, "context", t.key.context, "error", kind)
		}
		x.due = time.Now().Add(min(queryRetry<<min(x.fails, 10), maxQueryRetry))
		x.fails++
		x.put(x.outdated(why, fault))
		return
	}
	x.fails = 0
	x.due = time.Now().Add(max(x.refresh(), queryRest*took))
	if was := x.answer; was == nil || !was.Known || !was.Since.IsZero() || a.Incomplete != was.Incomplete || !reflect.DeepEqual(a.Series, was.Series) {
		x.put(a)
	}
}

// store makes room for the series.
func (t *meter) store(x *metric, series []metrics.TimeSeries) error {
	n := 0
	for _, s := range series {
		n += 100 + 16*len(s.Points)
		for k, v := range s.Labels {
			n += 64 + len(k) + len(v)
		}
	}
	for t.bytes-x.bytes+n > maxAnswerBytes {
		if !t.evict() {
			return fmt.Errorf("there is no room for the answer: the metrics that a plugin reads of a cluster take at most %d MiB", maxAnswerBytes>>20)
		}
	}
	t.bytes += n - x.bytes
	x.bytes = n
	return nil
}

// collect adds the present usage to what there was, when only the present is known.
func collect(was, now []metrics.TimeSeries, minutes int) []metrics.TimeSeries {
	if len(was) != 1 || len(now) != 1 || len(now[0].Points) != 1 {
		return now
	}
	p := now[0].Points[0]
	points := slices.DeleteFunc(slices.Clone(was[0].Points), func(o metrics.TimeSeriesPoint) bool {
		return o.Timestamp >= p.Timestamp || o.Timestamp < p.Timestamp-int64(minutes)*60
	})
	points = append(points[max(0, len(points)+1-maxCollected):], p)
	return []metrics.TimeSeries{{Labels: now[0].Labels, Points: points}}
}

// explain is what to tell of err, and whether the query is at fault.
func explain(err error) (why string, fault bool) {
	var refused *metrics.QueryError
	var down *cluster.UnavailableError
	switch {
	case errors.As(err, &down):
		return down.Error(), false
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("Prometheus did not answer within %s", queryTime), false
	case errors.Is(err, metrics.ErrTooLarge):
		return fmt.Sprintf("the answer is larger than %d MiB: have the query add series up, or take the topk", queryBytes>>20), true
	case !errors.As(err, &refused):
	case refused.Type == "bad_data" || refused.Type == "execution":
		return "Prometheus refuses the query: " + oneLine(refused.Message), true
	case refused.Status == 401 || refused.Status == 403:
		return fmt.Sprintf("Not permitted: Prometheus refuses the login (HTTP %d)", refused.Status), false
	}
	return oneLine(err.Error()), false
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 400 {
		s = strings.ToValidUTF8(s[:400], "") + "…"
	}
	return s
}

// measure follows the answer to q, and gives its key.
func (in *inputs) measure(q ui.MetricQuery) string {
	key := q.Identity()
	if in.metrics[key] == nil {
		if in.metrics == nil {
			in.metrics = map[string]*metricHold{}
		}
		switch {
		case in.m.cfg.Metrics == nil:
			in.metrics[key] = &metricHold{got: &ui.MetricAnswer{Unavailable: "this klados reads no metrics"}}
		case q.Query != "" && !in.plugin.Metrics:
			in.metrics[key] = &metricHold{got: &ui.MetricAnswer{Error: "Not permitted: the plugin does not declare permissions.metrics"}}
		default:
			in.metrics[key] = in.m.meters.hold(in.req.Plugin, q, in.pokes(changedData))
		}
	}
	return key
}

// answers are what is known of the queries that the panel follows.
func (in *inputs) answers() map[string]*ui.MetricAnswer {
	out := make(map[string]*ui.MetricAnswer, len(in.metrics))
	for key, h := range in.metrics {
		out[key] = h.got
	}
	return out
}

// sourceQueries are the queries of its data sources.
func (in *inputs) sourceQueries() map[string]bool {
	out := make(map[string]bool, len(in.metricFor))
	for _, key := range in.metricFor {
		out[key] = true
	}
	return out
}

// wantMetrics has only what these evaluations read asked.
func (in *inputs) wantMetrics(shown []*evaluation) {
	if len(in.metrics) == 0 {
		return
	}
	now := map[string]bool{}
	if len(shown) > 0 {
		now = in.sourceQueries()
	}
	for _, e := range shown {
		for key := range e.queries {
			now[key] = true
		}
	}
	for key, h := range in.metrics {
		if h.wants != now[key] {
			h.want(now[key])
		}
	}
}

func (in *inputs) keepMetrics(now map[string]bool) {
	for key, h := range in.metrics {
		if !now[key] {
			h.close()
			delete(in.metrics, key)
		}
	}
}
