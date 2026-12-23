package chart

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const told = 8 // series, limits and events that a summary names

// Clock is a time as a chart names it, with the date if r has more than one.
func Clock(t float64, r Range, loc *time.Location) string {
	at, layout := At(t, loc), "15:04:05"
	if from, to := At(r.From, loc), At(r.To, loc); from.YearDay() != to.YearDay() || from.Year() != to.Year() {
		layout = "2 Jan, 15:04"
	}
	return at.Format(layout)
}

// Summary is the chart in words, for who cannot see it.
func (c *Chart) Summary(r Range, hidden func(series int) bool, loc *time.Location) string {
	var parts []string
	seen, left, empty := 0, 0, true
	for i, s := range c.Series {
		if hidden(i) {
			continue
		}
		seen++
		if seen > told {
			left++
			continue
		}
		lo, hi, last := math.Inf(1), math.Inf(-1), math.NaN()
		for _, p := range within(s.Points, r) {
			if p.T >= r.From && p.T <= r.To {
				lo, hi, last = min(lo, p.V), max(hi, p.V), p.V
			}
		}
		if math.IsNaN(last) {
			parts = append(parts, s.Name+": no values.")
			continue
		}
		empty = false
		parts = append(parts, fmt.Sprintf("%s: %s at the end, lowest %s, highest %s.", s.Name, c.Unit.Format(last), c.Unit.Format(lo), c.Unit.Format(hi)))
	}
	if left > 0 {
		parts = append(parts, fmt.Sprintf("%d more series.", left))
	}
	if empty {
		return "No values."
	}
	for _, l := range c.Limits[:min(len(c.Limits), told)] {
		parts = append(parts, l.Label+": "+c.Unit.Format(l.at(r.To))+".")
	}
	parts = append(parts, c.happened(r, loc)...)
	return fmt.Sprintf("From %s to %s. ", Clock(r.From, r, loc), Clock(r.To, r, loc)) + strings.Join(parts, " ")
}

// happened is what the marks in r say, those of one label together.
func (c *Chart) happened(r Range, loc *time.Location) (parts []string) {
	var labels []string
	times, last := map[string]int{}, map[string]float64{}
	for _, m := range c.Marks {
		if m.T < r.From || m.T > r.To {
			continue
		}
		if times[m.Label]++; times[m.Label] == 1 {
			labels = append(labels, m.Label)
		}
		last[m.Label] = m.T
	}
	for _, l := range labels[:min(len(labels), told)] {
		if n := times[l]; n > 1 {
			l = fmt.Sprintf("%s %d times, last", l, n) + " at " + Clock(last[l], r, loc)
		} else {
			l += " at " + Clock(last[l], r, loc)
		}
		parts = append(parts, l+".")
	}
	if left := len(labels) - told; left > 0 {
		parts = append(parts, fmt.Sprintf("%d other events.", left))
	}
	return parts
}

// Says is a reading in words.
func (c *Chart) Says(at Reading, r Range, hidden func(series int) bool, loc *time.Location) string {
	parts := []string{Clock(at.T, r, loc)}
	for i, s := range c.Series {
		if !hidden(i) {
			parts = append(parts, s.Name+" "+c.Unit.Format(at.Values[i]))
		}
	}
	for _, m := range at.Marks {
		parts = append(parts, m.Label)
	}
	return strings.Join(parts, ", ")
}
