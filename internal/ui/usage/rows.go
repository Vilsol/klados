package usage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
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

	known   bool
	sources metrics.MetricsCapability
	// reading is what the list is sorted by, if it is by one of these columns.
	// Then that is what the cells say, or the order would look wrong.
	reading *realtime.Reading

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
	column string
}

type line struct {
	points []metrics.TimeSeriesPoint
	cell   list.Cell
	past   string // of the tip
}

// NewRows is that of a list, until ctx ends, nil for a kind without. changed runs
// when the cells are others, and sourced when the columns are: what the cluster
// has metrics from became known or changed.
func NewRows(ctx context.Context, reads RowReads, id cluster.ContextID, gvr string, changed, sourced func()) *Rows {
	if !metrics.HasUsage(gvr) {
		return nil
	}
	r := &Rows{ctx: ctx, reads: reads, id: id, gvr: gvr, changed: changed, crowded: map[string]bool{}, told: map[realtime.ObjectKey]bool{}, lines: map[rowLine]*line{}}
	reads.WatchMetrics(ctx, id, func(s metrics.MetricsCapability) {
		r.sources, r.known, r.at = s, true, time.Time{}
		clear(r.crowded)
		sourced()
	})
	return r
}

// Columns are those of the kind d with these behind them. They show if there is
// something to show, but for a user who chose the columns before there were these.
func (r *Rows) Columns(d *resource.Descriptor, prefs *config.GVRColumnPrefs) *resource.Descriptor {
	more := *d
	more.Columns = slices.Clone(d.Columns)
	for _, c := range metrics.UsageColumns {
		more.Columns = append(more.Columns, resource.Column{ID: c.ID, Name: c.Name, RenderType: resource.RenderUsage, Align: resource.AlignRight, Width: 150, Hidden: !r.sourced() || chosen(d, prefs)})
	}
	return &more
}

// chosen says whether the settings have other columns than the kind d, or in
// another order. They are also written when only a width or the sort changed.
func chosen(d *resource.Descriptor, prefs *config.GVRColumnPrefs) bool {
	if prefs == nil || len(prefs.Order) == 0 {
		return false
	}
	var its []string
	for _, c := range d.Columns {
		if id := c.ColumnID(); !c.Hidden && (len(prefs.KnownColumns) == 0 || slices.Contains(prefs.KnownColumns, id)) {
			its = append(its, id)
		}
	}
	of := slices.DeleteFunc(slices.Clone(prefs.Order), func(id string) bool {
		return !slices.ContainsFunc(d.Columns, func(c resource.Column) bool { return c.ColumnID() == id })
	})
	return !slices.Equal(of, its)
}

// Keep completes settings that are to be written: where these columns could not
// show, the user has not seen them.
func (r *Rows) Keep(p *config.GVRColumnPrefs) {
	if p != nil && !r.sourced() {
		p.KnownColumns = slices.DeleteFunc(p.KnownColumns, func(id string) bool {
			return slices.ContainsFunc(metrics.UsageColumns, func(c metrics.UsageColumn) bool { return c.ID == id }) && !slices.Contains(p.Order, id)
		})
	}
}

// Dress has a column read its cells here, if it is one of them.
func (r *Rows) Dress(c *list.Column) {
	for _, own := range metrics.UsageColumns {
		if c.ID != own.ID {
			continue
		}
		c.From, c.Restless = rowReader{r, own}, true
		switch {
		case r.sourced():
		case r.known:
			c.Unsorted, c.Why = true, NoSourceTitle+". "+NoSourceText
		default:
			c.Unsorted, c.Why = true, "Looking for the metrics of the cluster"
		}
	}
}

// Sorted is told what the list is sorted by (list.Options.Reading).
func (r *Rows) Sorted(by *realtime.Reading) { r.reading = by }

// See is told what is on screen (list.Options.Seen).
func (r *Rows) See(now time.Time, rows []realtime.ObjectKey) (again time.Time) {
	if !slices.Equal(rows, r.seen) {
		r.seen, r.seenAt = rows, now
	}
	if !r.sourced() || r.busy || len(rows) == 0 || r.crowded[scope(rows)] {
		return time.Time{}
	}
	due, early := r.at.Add(often), r.seenAt.Add(settled)
	if r.at.IsZero() {
		due = early // the list may be filling
	} else if early.Before(due) && slices.ContainsFunc(rows, func(k realtime.ObjectKey) bool { return !slices.Contains(r.asked, k) }) {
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
		for _, c := range metrics.UsageColumns {
			key := rowLine{row, c.ID}
			i := slices.IndexFunc(found[row], func(m metrics.MetricResult) bool { return m.Name == c.Name })
			if i < 0 || len(found[row][i].Series) == 0 || len(found[row][i].Series[0].Points) == 0 {
				delete(r.lines, key)
				continue
			}
			now := &line{points: found[row][i].Series[0].Points}
			if was := r.lines[key]; was != nil && len(now.points) == 1 {
				// metrics-server only knows the present, and may have been asked before.
				now.points = slices.DeleteFunc(append(was.points, now.points...), func(p metrics.TimeSeriesPoint) bool { return p.Timestamp < at.Add(-past).Unix() })
				now.points = slices.CompactFunc(now.points, func(a, b metrics.TimeSeriesPoint) bool { return a.Timestamp == b.Timestamp })
			}
			now.draw(c, at)
			r.lines[key] = now
		}
	}
}

func shows(c metrics.UsageColumn, v float64) string {
	return chart.Unit(c.Unit).Format(metrics.Rounded(c.ID, v))
}

func (l *line) draw(c metrics.UsageColumn, at time.Time) {
	first, least, most := l.points[0], l.points[0].Value, l.points[0].Value
	for _, p := range l.points {
		least, most = min(least, p.Value), max(most, p.Value)
	}
	l.cell = list.Cell{Kind: list.Spark}
	if len(l.points) > 1 {
		l.past = ", " + shows(c, least) + " to " + shows(c, most) + " since " + time.Unix(first.Timestamp, 0).Format("15:04:05")
		l.cell.Line = make([]float32, 0, 2*len(l.points))
		start := at.Add(-past).Unix()
		for _, p := range l.points {
			x, y := float64(p.Timestamp-start)/past.Seconds(), 0.0
			if most > 0 {
				y = p.Value / most
			}
			l.cell.Line = append(l.cell.Line, float32(min(max(x, 0), 1)), float32(max(y, 0)))
		}
	}
	l.cell = l.says(shows(c, l.points[len(l.points)-1].Value))
}

// says is the cell with this as the present value.
func (l *line) says(now string) list.Cell {
	if l == nil {
		return list.Cell{Kind: list.Spark, Text: now, Tip: now + " now"}
	}
	c := l.cell
	c.Text, c.Tip = now, now+" now"+l.past
	return c
}

// rowReader makes the cells of a column.
type rowReader struct {
	r  *Rows
	of metrics.UsageColumn
}

func (c rowReader) Cell(rec *realtime.Record) list.Cell {
	r, row := c.r, realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	none := func(tip string) list.Cell { return list.Cell{Kind: list.Unavailable, Text: "—", Tip: tip} }
	l := r.lines[rowLine{row, c.of.ID}]
	if v, ok := r.reading.Value(c.of.ID, row.Namespace, row.Name); ok {
		return l.says(shows(c.of, v))
	} else if r.reading != nil && r.reading.Columns[c.of.ID] != nil {
		return none("Nothing is known of it")
	}
	if l != nil {
		return l.cell
	}
	switch {
	case r.known && !r.sourced():
		return none(NoSourceTitle + ". " + NoSourceText)
	case r.crowded[row.Namespace] || r.crowded[""]:
		return list.Cell{Kind: list.Unavailable, Text: "Too many", Tip: "There are too many to ask about"}
	case r.told[row]:
		return none("Nothing is known of it")
	}
	return list.Cell{}
}
