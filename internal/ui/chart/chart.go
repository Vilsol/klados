// Package chart is a chart of values over time without its drawing: series with
// gaps, scales with ticks, what is left of long series, what the cursor reads,
// and the time that the charts of a page share (Span).
package chart

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/Vilsol/klados/internal/ui/list"
)

// Point is a value at a time, in seconds since 1970.
type Point struct{ T, V float64 }

// Series is one line of a chart.
type Series struct {
	Name   string
	Points []Point
}

// Limit is a value to compare the series with, which may change over time.
type Limit struct {
	Label  string
	Tone   list.Tone
	Points []Point
}

// Mark is something that happened at a time.
type Mark struct {
	T     float64
	Label string
	Tone  list.Tone
}

type Kind int

const (
	Line Kind = iota
	Area
	Stacked
	Bar
)

// Data is what a chart shows.
type Data struct {
	Title  string
	Unit   Unit
	Kind   Kind
	Series []Series
	Limits []Limit
	Marks  []Mark
	// FromZero: the axis of the values begins at zero, and has room for the
	// limits. Else it is as narrow as the values.
	FromZero bool
}

// Chart is Data ready to draw: in the order of time, without what is no number,
// and with the gaps found.
type Chart struct {
	Data
	step  float64 // between two samples, usually
	apart float64 // two samples further apart have a gap between them
}

func New(d Data) *Chart {
	c := &Chart{Data: d}
	c.Series, c.Limits, c.Marks = slices.Clone(d.Series), slices.Clone(d.Limits), slices.Clone(d.Marks)
	names := map[string]bool{}
	for i, s := range c.Series {
		name := s.Name
		for n := 2; names[name]; n++ { // no two have the same
			name = fmt.Sprintf("%s (%d)", s.Name, n)
		}
		names[name] = true
		c.Series[i] = Series{name, tidy(s.Points)}
	}
	for i := range c.Limits {
		c.Limits[i].Points = tidy(c.Limits[i].Points)
	}
	slices.SortStableFunc(c.Marks, func(a, b Mark) int { return cmp.Compare(a.T, b.T) })
	c.findStep()
	return c
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// tidy is points in order, of two at one time the later one.
func tidy(points []Point) []Point {
	out := make([]Point, 0, len(points))
	for _, p := range points {
		if finite(p.T) && finite(p.V) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b Point) int { return cmp.Compare(a.T, b.T) })
	n := 0
	for i, p := range out {
		if i+1 == len(out) || out[i+1].T != p.T {
			out[n] = p
			n++
		}
	}
	return out[:n]
}

// findStep: samples on a grid, as those of a range of Prometheus, have a gap
// where one is missing. Others come when they come, and have one where nothing
// came for a while.
func (c *Chart) findStep() {
	var steps []float64
	for _, s := range c.Series {
		for i := 1; i < len(s.Points); i++ {
			steps = append(steps, s.Points[i].T-s.Points[i-1].T)
		}
	}
	if len(steps) == 0 {
		c.step, c.apart = 1, 1.5
		return
	}
	slices.Sort(steps)
	least := steps[0]
	grid := !slices.ContainsFunc(steps, func(d float64) bool { return math.Abs(d/least-math.Round(d/least)) > 1e-6 })
	c.step, c.apart = least, 1.5*least
	if !grid {
		c.step = steps[len(steps)/2]
		c.apart = 4 * c.step
	}
}

// Extent is the time from the first sample to the last, false without any.
func (c *Chart) Extent() (Range, bool) {
	r, any := Range{math.Inf(1), math.Inf(-1)}, false
	for _, s := range c.Series {
		if n := len(s.Points); n > 0 {
			r, any = Range{min(r.From, s.Points[0].T), max(r.To, s.Points[n-1].T)}, true
		}
	}
	return r, any
}

// within is the part of points in r, with the ones right before and after it,
// where a line enters and leaves.
func within(points []Point, r Range) []Point {
	from := sort.Search(len(points), func(i int) bool { return points[i].T >= r.From })
	to := sort.Search(len(points), func(i int) bool { return points[i].T > r.To })
	return points[max(from-1, 0):min(to+1, len(points))]
}

// Shape is a series as it is drawn: each run is without a gap. Base is the lower
// edge of a stacked one, a value for each of its points.
type Shape struct {
	Series int
	Runs   [][]Point
	Base   [][]float64
}

// Shapes are the series in r on so many pixels, but for the hidden ones.
func (c *Chart) Shapes(r Range, px int, hidden func(series int) bool) []Shape {
	if c.Kind == Stacked {
		return c.stack(r, px, hidden)
	}
	var out []Shape
	for i, s := range c.Series {
		if hidden(i) {
			continue
		}
		shape := Shape{Series: i}
		for _, run := range c.runs(within(s.Points, r)) {
			if run = c.cut(run, r); len(run) > 0 {
				shape.Runs = append(shape.Runs, Thin(run, r, px))
			}
		}
		out = append(out, shape)
	}
	return out
}

// cut ends a run at the edges of r, on the line to what is beyond them.
func (c *Chart) cut(run []Point, r Range) []Point {
	out := make([]Point, 0, len(run))
	edge := func(t float64) {
		if v := c.between(run, t); c.Kind != Bar && finite(v) && (len(out) == 0 || out[len(out)-1].T < t) {
			out = append(out, Point{t, v})
		}
	}
	edge(r.From)
	for _, p := range run {
		if p.T >= r.From && p.T <= r.To && (len(out) == 0 || out[len(out)-1].T < p.T) {
			out = append(out, p)
		}
	}
	edge(r.To)
	return out
}

// stack puts the series on each other, at the times that any of them has a
// sample: one without has what lies between its own.
func (c *Chart) stack(r Range, px int, hidden func(series int) bool) []Shape {
	times := []float64{r.From, r.To}
	for i, s := range c.Series {
		if !hidden(i) {
			for _, p := range s.Points {
				if p.T > r.From && p.T < r.To {
					times = append(times, p.T)
				}
			}
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)
	total := make([]Point, len(times))
	for i, t := range times {
		total[i].T = t
	}
	for i, s := range c.Series {
		if !hidden(i) {
			for j, t := range times {
				if v := c.between(s.Points, t); finite(v) {
					total[j].V += v
				}
			}
		}
	}
	total = Thin(total, r, px) // all at the same times
	base := make([]float64, len(total))
	var out []Shape
	for i, s := range c.Series {
		if hidden(i) {
			continue
		}
		shape, open := Shape{Series: i}, false
		for j, p := range total {
			v := c.between(s.Points, p.T)
			if !finite(v) {
				open = false
				continue
			}
			if !open {
				shape.Runs, shape.Base, open = append(shape.Runs, nil), append(shape.Base, nil), true
			}
			at := len(shape.Runs) - 1
			shape.Base[at] = append(shape.Base[at], base[j])
			base[j] += v
			shape.Runs[at] = append(shape.Runs[at], Point{p.T, base[j]})
		}
		out = append(out, shape)
	}
	return out
}

// between is the value at t on the line through points, NaN in a gap.
func (c *Chart) between(points []Point, t float64) float64 {
	i := sort.Search(len(points), func(i int) bool { return points[i].T >= t })
	switch {
	case i < len(points) && points[i].T == t:
		return points[i].V
	case i == 0 || i == len(points) || points[i].T-points[i-1].T > c.apart:
		return math.NaN()
	}
	a, b := points[i-1], points[i]
	return a.V + (b.V-a.V)*(t-a.T)/(b.T-a.T)
}

func (c *Chart) runs(points []Point) (out [][]Point) {
	from := 0
	for i := 1; i <= len(points); i++ {
		if i == len(points) || points[i].T-points[i-1].T > c.apart {
			out = append(out, points[from:i])
			from = i
		}
	}
	return out
}

// Values is the axis of the values for what is in r.
func (c *Chart) Values(r Range, hidden func(series int) bool) Range {
	lo, hi := math.Inf(1), math.Inf(-1)
	see := func(p Point) { lo, hi = min(lo, p.V), max(hi, p.V) }
	for _, s := range c.Shapes(r, math.MaxInt, hidden) {
		for _, run := range s.Runs {
			for _, p := range run {
				see(p)
			}
		}
	}
	if !c.FromZero && c.Kind == Line {
		if lo > hi {
			return Range{0, 1}
		}
		room := (hi - lo) * 0.05
		if room == 0 {
			room = max(math.Abs(hi)*0.05, c.Unit.least())
		}
		return Range{lo - room, hi + room}
	}
	if lo > hi && len(c.Limits) == 0 {
		return Range{0, 1}
	}
	if c.FromZero {
		for _, l := range c.Limits {
			for _, p := range l.Points {
				see(Point{r.From, p.V})
			}
		}
	}
	lo, hi = min(lo, 0), max(hi, 0)
	if lo == hi {
		return Range{0, c.Unit.least()}
	}
	out := Range{lo, hi * 1.05}
	if lo < 0 {
		out.From = lo * 1.05
	}
	return out
}

// Reading is what a chart has at a time.
type Reading struct {
	T float64
	// Values by series, and Limits by limit; NaN where there is none.
	Values, Limits []float64
	Marks          []Mark
}

// At reads the samples nearest to t. Marks no further than reach are in it.
func (c *Chart) At(t, reach float64, hidden func(series int) bool) (Reading, bool) {
	out := Reading{Values: make([]float64, len(c.Series)), Limits: make([]float64, len(c.Limits))}
	best := math.Inf(1)
	for i, s := range c.Series {
		if hidden(i) {
			continue
		}
		if p, ok := nearest(s.Points, t); ok && math.Abs(p.T-t) < best {
			best, out.T = math.Abs(p.T-t), p.T
		}
	}
	if math.IsInf(best, 1) {
		return out, false
	}
	for i, s := range c.Series {
		out.Values[i] = math.NaN()
		if p, ok := nearest(s.Points, out.T); ok && math.Abs(p.T-out.T) <= c.apart/2 {
			out.Values[i] = p.V
		}
	}
	for i, l := range c.Limits {
		out.Limits[i] = l.at(out.T)
	}
	for _, m := range c.Marks {
		if math.Abs(m.T-t) <= reach {
			out.Marks = append(out.Marks, m)
		}
	}
	return out, true
}

// at is the last value before t, or the first one.
func (l Limit) at(t float64) float64 {
	if len(l.Points) == 0 {
		return math.NaN()
	}
	i := sort.Search(len(l.Points), func(i int) bool { return l.Points[i].T > t })
	return l.Points[max(i-1, 0)].V
}

// Steps are its values in r, each from its time on.
func (l Limit) Steps(r Range) []Point {
	first := l.at(r.From)
	if !finite(first) {
		return nil
	}
	out := []Point{{r.From, first}}
	for _, p := range l.Points {
		if p.T > r.From && p.T < r.To && p.V != out[len(out)-1].V {
			out = append(out, p)
		}
	}
	return out
}

func nearest(points []Point, t float64) (Point, bool) {
	if len(points) == 0 {
		return Point{}, false
	}
	i := sort.Search(len(points), func(i int) bool { return points[i].T >= t })
	if i == len(points) || i > 0 && t-points[i-1].T <= points[i].T-t {
		i--
	}
	return points[i], true
}

// Times are those of all samples in r, the newest first.
func (c *Chart) Times(r Range, hidden func(series int) bool) []float64 {
	var out []float64
	for i, s := range c.Series {
		if hidden(i) {
			continue
		}
		for _, p := range s.Points {
			if p.T >= r.From && p.T <= r.To {
				out = append(out, p.T)
			}
		}
	}
	slices.SortFunc(out, func(a, b float64) int { return cmp.Compare(b, a) })
	return slices.Compact(out)
}

// Step is the time between two samples, usually.
func (c *Chart) Step() float64 { return c.step }

// Move is the time of the sample that is so many after the one nearest to t.
func (c *Chart) Move(t float64, by int, hidden func(series int) bool) (float64, bool) {
	times := c.Times(Range{math.Inf(-1), math.Inf(1)}, hidden)
	if len(times) == 0 {
		return 0, false
	}
	slices.Reverse(times)
	i := sort.SearchFloat64s(times, t)
	if i == len(times) || i > 0 && t-times[i-1] <= times[i]-t {
		i--
	}
	return times[min(max(i+by, 0), len(times)-1)], true
}

// Thin leaves of points, which are in order, what a line on so many pixels
// across r shows: the first, the last, the least and the greatest of each pixel.
func Thin(points []Point, r Range, px int) []Point {
	if px <= 0 || len(points)/2 <= px || r.To <= r.From {
		return points
	}
	column := func(p Point) int {
		return int(math.Floor((p.T - r.From) / (r.To - r.From) * float64(px)))
	}
	out := make([]Point, 0, 4*px)
	for i := 0; i < len(points); {
		at, lo, hi, last := column(points[i]), i, i, i
		for j := i + 1; j < len(points) && column(points[j]) == at; j++ {
			last = j
			if points[j].V < points[lo].V {
				lo = j
			}
			if points[j].V > points[hi].V {
				hi = j
			}
		}
		keep := []int{i, min(lo, hi), max(lo, hi), last}
		for n, k := range keep {
			if n == 0 || k != keep[n-1] {
				out = append(out, points[k])
			}
		}
		i = last + 1
	}
	return out
}

// Sum is one series of several: at each time what those that have a sample there
// have together.
func Sum(name string, series []Series) Series {
	at := map[float64]float64{}
	for _, s := range series {
		for _, p := range s.Points {
			at[p.T] += p.V
		}
	}
	out := Series{Name: name}
	for t, v := range at {
		out.Points = append(out.Points, Point{t, v})
	}
	out.Points = tidy(out.Points)
	return out
}
