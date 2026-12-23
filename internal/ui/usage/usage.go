// Package usage is what an object uses of its cluster, without the drawing: what
// that is known from, when it is read again, and the charts of the Metrics tab.
package usage

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
)

// Range is one that the user can choose, as in the web app.
type Range struct {
	Label   string
	Minutes int
}

var Ranges = []Range{{"15m", 15}, {"1h", 60}, {"6h", 360}, {"24h", 1440}, {"7d", 10_080}}

// Minutes are those of the range of that label, 0 if there is none.
func Minutes(label string) int {
	for _, r := range Ranges {
		if r.Label == label {
			return r.Minutes
		}
	}
	return 0
}

const (
	often, seldom = 15 * time.Second, time.Minute
	// kept is how many values of metrics-server, which has only the present
	// ones, are remembered of each series: 15 minutes.
	kept = 60
)

// Reads is what is asked of the backend.
type Reads interface {
	WatchMetrics(ctx context.Context, id cluster.ContextID, fn func(metrics.MetricsCapability))
	ReadMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(*metrics.MetricsResponse, error))
	ReadPluginMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(map[string][]metrics.MetricResult, error))
}

type Options struct {
	// Minutes to begin with.
	Minutes int
	// Plugins: what plugins ask Prometheus about the object is read, too.
	Plugins bool
	// Changed runs whenever something here has changed, After a function on the UI
	// goroutine after a while.
	Changed func()
	After   func(d time.Duration, fn func())
}

// Feed is the metrics of one object, read again and again between Start and
// Stop. It belongs to the UI goroutine, and keeps what it has when it is stopped.
type Feed struct {
	reads   Reads
	ref     realtime.ObjectRef
	opt     Options
	minutes int

	sources metrics.MetricsCapability
	known   bool

	last    *metrics.MetricsResponse
	rolling []metrics.MetricResult // of metrics-server
	plugins map[string][]metrics.MetricResult
	err     error
	pending bool // what is asked for now has no answer yet

	ctx  context.Context
	stop context.CancelFunc
	// Of the reads of one range from one source.
	run    context.Context
	cancel context.CancelFunc
}

func New(reads Reads, ref realtime.ObjectRef, opt Options) *Feed {
	return &Feed{reads: reads, ref: ref, opt: opt, minutes: opt.Minutes}
}

// Reading says whether it is between Start and Stop.
func (f *Feed) Reading() bool { return f.ctx != nil && f.ctx.Err() == nil }

// Start reads until Stop, or until ctx ends.
func (f *Feed) Start(ctx context.Context) {
	if f.Reading() || ctx.Err() != nil {
		return
	}
	f.ctx, f.stop = context.WithCancel(ctx)
	f.reads.WatchMetrics(f.ctx, cluster.ContextID(f.ref.Context), func(s metrics.MetricsCapability) {
		f.sources, f.known = s, true
		f.begin()
		f.opt.Changed()
	})
}

func (f *Feed) Stop() {
	if f.stop != nil {
		f.stop()
	}
}

func (f *Feed) begin() {
	if f.cancel != nil {
		f.cancel()
	}
	if !f.Reading() || f.Body() == NoSource {
		return
	}
	f.run, f.cancel = context.WithCancel(f.ctx)
	f.pending = true
	run := f.run
	f.again(run, func(then func()) {
		f.reads.ReadMetrics(run, f.ref, f.minutes, func(r *metrics.MetricsResponse, err error) {
			f.pending = false
			if f.err = err; err == nil && r != nil {
				f.take(r)
			}
			f.opt.Changed()
			then()
		})
	})
	if f.opt.Plugins && f.sources.HasPrometheus {
		f.again(run, func(then func()) {
			f.reads.ReadPluginMetrics(run, f.ref, f.minutes, func(r map[string][]metrics.MetricResult, err error) {
				if err == nil { // else the last ones, as an extra
					f.plugins = r
					f.opt.Changed()
				}
				then()
			})
		})
	}
}

// again reads now, and a while after each answer.
func (f *Feed) again(run context.Context, read func(then func())) {
	wait := seldom
	if f.minutes <= 60 {
		wait = often
	}
	var next func()
	next = func() {
		if run.Err() == nil {
			read(func() { f.opt.After(wait, next) })
		}
	}
	next()
}

func (f *Feed) take(r *metrics.MetricsResponse) {
	f.last = r
	if r.Source == metrics.SourcePrometheus {
		f.rolling = nil
		return
	}
	for _, m := range r.Metrics {
		at := slices.IndexFunc(f.rolling, func(old metrics.MetricResult) bool { return old.Name == m.Name })
		if at < 0 {
			at = len(f.rolling)
			f.rolling = append(f.rolling, metrics.MetricResult{Name: m.Name, Unit: m.Unit})
		}
		series := &f.rolling[at].Series
		for _, s := range m.Series {
			if len(s.Points) == 0 {
				continue
			}
			i := slices.IndexFunc(*series, func(old metrics.TimeSeries) bool { return maps.Equal(old.Labels, s.Labels) })
			if i < 0 {
				i = len(*series)
				*series = append(*series, metrics.TimeSeries{Labels: s.Labels})
			}
			points := append((*series)[i].Points, s.Points[len(s.Points)-1])
			(*series)[i].Points = points[max(len(points)-kept, 0):]
		}
	}
}

// SetRange reads the last minutes from now on. What there is stays until they
// are there.
func (f *Feed) SetRange(minutes int) {
	if minutes != f.minutes {
		f.minutes = minutes
		f.begin()
	}
}

func (f *Feed) Minutes() int { return f.minutes }

// Ranged says whether there is a choice of ranges: only Prometheus remembers.
func (f *Feed) Ranged() bool { return f.sources.HasPrometheus }

// Pending says that what was chosen is not there yet.
func (f *Feed) Pending() bool { return f.pending }

// Err is why the last read failed. What was read before that is still there.
func (f *Feed) Err() error { return f.err }

// Body is what stands in place of the charts, if they cannot be shown.
type Body int

const (
	Loading Body = iota
	NoSource
	Empty
	Charts
)

// What is said without a source.
const (
	NoSourceTitle = "No metrics sources available"
	NoSourceText  = "Install metrics-server or configure a Prometheus endpoint to enable metrics."
)

func (f *Feed) Body() Body {
	switch {
	case !f.known:
		return Loading
	case !f.sources.HasPrometheus && !f.sources.HasMetricsServer:
		return NoSource
	case f.last == nil && f.err == nil:
		return Loading
	case !f.last.HasData():
		return Empty
	}
	return Charts
}

// Source says where the values are from.
func (f *Feed) Source() string {
	switch {
	case f.live():
		return "metrics-server (live only)"
	case f.last != nil || f.sources.HasPrometheus:
		return "prometheus"
	}
	return ""
}

func (f *Feed) live() bool {
	if f.last != nil {
		return f.last.Source == metrics.SourceMetricsServer
	}
	return f.known && !f.sources.HasPrometheus && f.sources.HasMetricsServer
}

func (f *Feed) results() []metrics.MetricResult {
	switch {
	case f.last == nil:
		return nil
	case f.live():
		return f.rolling
	}
	return f.last.Metrics
}
