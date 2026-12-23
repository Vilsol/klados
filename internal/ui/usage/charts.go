package usage

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Group is charts below one title. Those of a container share a row.
type Group struct {
	Title string
	// Heads says what the title of a first group of its sort stands under.
	Heads  string
	Small  bool
	Charts []Chart
}

type Chart struct {
	Key string // the same for the same chart, always
	chart.Data
}

type metric struct {
	key, title, word string
	unit             chart.Unit
}

var cpu, memory = metric{"cpu", "CPU Usage", "cpu", chart.Cores}, metric{"memory", "Memory Usage", "mem", chart.Bytes}

// find is the metric as the web app finds it: by unit, or by name.
func (m metric) find(results []metrics.MetricResult) (metrics.MetricResult, bool) {
	i := slices.IndexFunc(results, func(r metrics.MetricResult) bool {
		return r.Unit == string(m.unit) || strings.Contains(strings.ToLower(r.Name), m.word)
	})
	if i < 0 {
		return metrics.MetricResult{Name: m.title}, false
	}
	return results[i], true
}

// Groups are the charts of the Metrics tab: CPU and memory, the same for each
// container (or pod, of a workload), and those of plugins.
func (f *Feed) Groups(fromZero bool) []Group {
	results := f.results()
	data := func(m metric, title string, series []chart.Series, of string) Chart {
		return Chart{m.key, chart.Data{Title: title, Unit: m.unit, FromZero: fromZero, Series: series, Limits: f.limits(m, of), Marks: f.marks()}}
	}
	first := Group{}
	var names []string
	heads := "Per container"
	both := []metric{cpu, memory}
	for _, m := range both {
		r, _ := m.find(results)
		first.Charts = append(first.Charts, data(m, r.Name, named(r.Name, r.Series), ""))
	}
	for _, r := range results {
		for _, s := range r.Series {
			name := cmp.Or(s.Labels["container"], s.Labels["pod"])
			if name != "" && !slices.Contains(names, name) {
				names = append(names, name)
			}
			if s.Labels["container"] == "" && s.Labels["pod"] != "" {
				heads = "Per pod"
			}
		}
	}
	out := []Group{first}
	for _, name := range names {
		g := Group{Title: name, Heads: heads, Small: true}
		for i, m := range both {
			r, _ := m.find(results)
			mine := slices.DeleteFunc(slices.Clone(r.Series), func(s metrics.TimeSeries) bool { return cmp.Or(s.Labels["container"], s.Labels["pod"]) != name })
			g.Charts = append(g.Charts, data(m, []string{"CPU", "Memory"}[i], named(name, mine), name))
		}
		out, heads = append(out, g), ""
	}
	for _, plugin := range slices.Sorted(maps.Keys(f.plugins)) {
		g := Group{Title: plugin}
		for i, r := range f.plugins[plugin] {
			g.Charts = append(g.Charts, Chart{strconv.Itoa(i), chart.Data{Title: title(r), Unit: chart.Unit(r.Unit), FromZero: fromZero, Series: named(r.Name, r.Series)}})
		}
		out = append(out, g)
	}
	return out
}

// title has the unit of a metric of a plugin, if the values do not.
func title(r metrics.MetricResult) string {
	switch chart.Unit(r.Unit) {
	case chart.Cores, chart.Bytes, chart.Ratio, chart.Count, "":
		return r.Name
	}
	return r.Name + " (" + r.Unit + ")"
}

// Total is what the object uses of the CPU, or of the memory, in all.
func (f *Feed) Total(name string, ofCPU bool) chart.Series {
	m := memory
	if ofCPU {
		m = cpu
	}
	r, _ := m.find(f.results())
	return chart.Sum(name, named(name, r.Series))
}

func points(in []metrics.TimeSeriesPoint) []chart.Point {
	out := make([]chart.Point, len(in))
	for i, p := range in {
		out[i] = chart.Point{T: float64(p.Timestamp), V: p.Value}
	}
	return out
}

// named are the series by the names that tell them apart. One whose labels are
// all empty is a leftover of a query, unless it has none.
func named(title string, series []metrics.TimeSeries) []chart.Series {
	var out []chart.Series
	for i, s := range series {
		name := cmp.Or(s.Labels["container"], s.Labels["pod"], s.Labels["node"])
		for _, k := range slices.Sorted(maps.Keys(s.Labels)) {
			name = cmp.Or(name, s.Labels[k])
		}
		if name == "" && len(s.Labels) > 0 {
			continue
		}
		if name == "" && len(series) == 1 {
			name = title
		}
		out = append(out, chart.Series{Name: cmp.Or(name, "series "+strconv.Itoa(i+1)), Points: points(s.Points)})
	}
	return out
}

// limits are the requests and limits for a metric, of one container or of all.
func (f *Feed) limits(m metric, of string) []chart.Limit {
	if f.last == nil {
		return nil
	}
	var out []chart.Limit
	for _, l := range f.last.Thresholds {
		label, container, _ := strings.Cut(l.Label, ":")
		if !strings.Contains(strings.ToLower(label), m.word) || of != "" && container != of {
			continue
		}
		tone := list.Info
		if strings.Contains(strings.ToLower(label), "limit") {
			tone = list.Bad
		}
		if _, short, ok := strings.Cut(label, " "); ok {
			label = short
		}
		if of == "" && container != "" {
			label += " " + container
		}
		out = append(out, chart.Limit{Label: label, Tone: tone, Points: points(l.Series)})
	}
	return out
}

func (f *Feed) marks() []chart.Mark {
	if f.last == nil {
		return nil
	}
	var out []chart.Mark
	for _, a := range f.last.Annotations {
		tone := list.Info
		switch a.Severity {
		case "error":
			tone = list.Bad
		case "warning":
			tone = list.Warn
		}
		out = append(out, chart.Mark{T: float64(a.Timestamp), Label: a.Label, Tone: tone})
	}
	return out
}

// Shows makes span that of the groups.
func Shows(span *chart.Span, groups []Group) {
	var all chart.Range
	any := false
	for _, g := range groups {
		for _, c := range g.Charts {
			if r, ok := chart.New(c.Data).Extent(); ok && any {
				all = chart.Range{From: min(all.From, r.From), To: max(all.To, r.To)}
			} else if ok {
				all, any = r, true
			}
		}
	}
	if any {
		span.SetAll(all)
	}
}
