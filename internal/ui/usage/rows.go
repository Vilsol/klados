package usage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

const (
	// settled is how long the rows on screen are the same before new ones are
	// asked about: a list that is scrolled asks nothing.
	settled = 250 * time.Millisecond
	// past is what a line shows.
	past = 5 * time.Minute
	// remembered is how many rows have a line, also those scrolled away.
	remembered = 2000
)

// The columns of the lists of pods and nodes, which are hidden until the user
// wants them.
var rowColumns = []struct{ id, metric string }{{"usage:cpu", "CPU"}, {"usage:memory", "Memory"}}

// RowReads is what Rows ask the backend.
type RowReads interface {
	WatchMetrics(ctx context.Context, id cluster.ContextID, fn func(metrics.MetricsCapability))
	ReadRowMetrics(ctx context.Context, id cluster.ContextID, gvr string, rows []realtime.ObjectKey, fn func(map[realtime.ObjectKey][]metrics.MetricResult, error))
}

// Rows is what the rows of a list used in the last minutes. It asks about all on
// screen at once, and only when it is told that they are drawn. It belongs to
// the UI goroutine.
type Rows struct {
	ctx     context.Context
	reads   RowReads
	id      cluster.ContextID
	gvr     string
	changed func()

	watching, known bool
	sources         metrics.MetricsCapability

	seen   []realtime.ObjectKey // on screen
	seenAt time.Time            // since when it is these
	asked  []realtime.ObjectKey // about these, last
	at     time.Time            // when that was
	busy   bool                 // with no answer yet
	// crowded are the namespaces with more pods than metrics-server is asked
	// about, "" for all of them and for the nodes.
	crowded map[string]bool
	told    map[realtime.ObjectKey]bool // there was an answer about it
	lines   map[rowLine]*line
}

type rowLine struct {
	row    realtime.ObjectKey
	metric string
}

type line struct {
	unit   string
	points []metrics.TimeSeriesPoint
	cell   list.Cell
}

// NewRows is that of a list, until ctx ends, nil for a kind without. changed runs
// when the cells are others.
func NewRows(ctx context.Context, reads RowReads, id cluster.ContextID, gvr string, changed func()) *Rows {
	if gvr != "core.v1.pods" && gvr != "core.v1.nodes" {
		return nil
	}
	return &Rows{ctx: ctx, reads: reads, id: id, gvr: gvr, changed: changed, crowded: map[string]bool{}, told: map[realtime.ObjectKey]bool{}, lines: map[rowLine]*line{}}
}

// Columns are those of the kind d with these behind them.
func (r *Rows) Columns(d *resource.Descriptor) *resource.Descriptor {
	more := *d
	more.Columns = slices.Clone(d.Columns)
	for _, c := range rowColumns {
		more.Columns = append(more.Columns, resource.Column{ID: c.id, Name: c.metric, RenderType: resource.RenderUsage, Align: resource.AlignRight, Width: 180, Hidden: true})
	}
	return &more
}

// Dress has a column read its cells here, if it is one of them.
func (r *Rows) Dress(c *list.Column) {
	for _, own := range rowColumns {
		if c.ID == own.id {
			c.From, c.Unsorted = rowReader{r, own.metric}, true
		}
	}
}

// Shown says whether one of them is.
func Shown(l *list.Layout) bool {
	return slices.ContainsFunc(l.Shown, func(c list.Column) bool { return c.Type == resource.RenderUsage })
}

// See is told what is on screen (list.Options.Seen).
func (r *Rows) See(now time.Time, rows []realtime.ObjectKey) (again time.Time) {
	if !r.watching {
		r.watching = true
		r.reads.WatchMetrics(r.ctx, r.id, func(s metrics.MetricsCapability) {
			r.sources, r.known, r.at = s, true, time.Time{}
			clear(r.crowded)
			r.changed()
		})
	}
	if !slices.Equal(rows, r.seen) {
		r.seen, r.seenAt = rows, now
	}
	if !r.sourced() || r.busy || len(rows) == 0 || r.crowded[scope(rows)] {
		return time.Time{}
	}
	due := r.at.Add(often)
	if early := r.seenAt.Add(settled); early.Before(due) && slices.ContainsFunc(rows, func(k realtime.ObjectKey) bool { return !slices.Contains(r.asked, k) }) {
		due = early
	}
	if now.Before(due) {
		return due
	}
	r.busy, r.at, r.asked = true, now, rows
	r.reads.ReadRowMetrics(r.ctx, r.id, r.gvr, rows, func(found map[realtime.ObjectKey][]metrics.MetricResult, err error) {
		r.busy = false
		r.take(rows, now, found, err)
		r.changed()
	})
	return time.Time{}
}

func (r *Rows) sourced() bool { return r.sources.HasPrometheus || r.sources.HasMetricsServer }

// scope is the namespace that all rows are of, "" for several.
func scope(rows []realtime.ObjectKey) string {
	namespace := rows[0].Namespace
	if slices.ContainsFunc(rows, func(k realtime.ObjectKey) bool { return k.Namespace != namespace }) {
		return ""
	}
	return namespace
}

func (r *Rows) take(rows []realtime.ObjectKey, at time.Time, found map[realtime.ObjectKey][]metrics.MetricResult, err error) {
	if errors.Is(err, metrics.ErrTooManyResources) {
		r.crowded[scope(rows)] = true
	}
	if len(r.told) > remembered {
		clear(r.told)
		clear(r.lines)
	}
	for _, row := range rows {
		r.told[row] = true
		if err != nil {
			continue // what was known of it gets older
		}
		for _, c := range rowColumns {
			key := rowLine{row, c.metric}
			i := slices.IndexFunc(found[row], func(m metrics.MetricResult) bool { return m.Name == c.metric })
			if i < 0 || len(found[row][i].Series) == 0 || len(found[row][i].Series[0].Points) == 0 {
				delete(r.lines, key)
				continue
			}
			now := &line{unit: found[row][i].Unit, points: found[row][i].Series[0].Points}
			if was := r.lines[key]; was != nil && len(now.points) == 1 {
				// metrics-server only knows the present.
				now.points = slices.DeleteFunc(append(was.points, now.points...), func(p metrics.TimeSeriesPoint) bool { return p.Timestamp < at.Add(-past).Unix() })
			}
			now.cell = now.draw(at)
			r.lines[key] = now
		}
	}
}

func (l *line) draw(at time.Time) list.Cell {
	unit := chart.Unit(l.unit)
	first, least, most := l.points[0], l.points[0].Value, l.points[0].Value
	for _, p := range l.points {
		least, most = min(least, p.Value), max(most, p.Value)
	}
	last := l.points[len(l.points)-1]
	c := list.Cell{Kind: list.Spark, Text: unit.Format(last.Value), Tip: unit.Format(last.Value) + " now"}
	if len(l.points) == 1 {
		return c
	}
	c.Tip += ", " + unit.Format(least) + " to " + unit.Format(most) + " since " + time.Unix(first.Timestamp, 0).Format("15:04:05")
	c.Line = make([]float32, 0, 2*len(l.points))
	start := at.Add(-past).Unix()
	for _, p := range l.points {
		x, y := float64(p.Timestamp-start)/past.Seconds(), 0.0
		if most > 0 {
			y = p.Value / most
		}
		c.Line = append(c.Line, float32(min(max(x, 0), 1)), float32(max(y, 0)))
	}
	return c
}

// rowReader makes the cells of a column.
type rowReader struct {
	r      *Rows
	metric string
}

func (c rowReader) Cell(rec *realtime.Record) list.Cell {
	r, row := c.r, realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	none := func(tip string) list.Cell { return list.Cell{Kind: list.Unavailable, Text: "—", Tip: tip} }
	if l := r.lines[rowLine{row, c.metric}]; l != nil {
		return l.cell
	}
	switch {
	case r.known && !r.sourced():
		return none(NoSourceTitle + ". " + NoSourceText)
	case r.crowded[row.Namespace] || r.crowded[""]:
		return list.Cell{Kind: list.Unavailable, Text: "Too many", Tip: "There are more than 200, and metrics-server cannot be asked about some of them"}
	case r.told[row]:
		return none("Nothing is known of it")
	}
	return list.Cell{}
}
