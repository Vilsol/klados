package usage

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/list"
)

type rowDesk struct {
	desk

	asked  [][]realtime.ObjectKey
	answer func(map[realtime.ObjectKey][]metrics.MetricResult, error)
}

func (d *rowDesk) ReadRowMetrics(_ context.Context, _ cluster.ContextID, _ string, rows []realtime.ObjectKey, fn func(map[realtime.ObjectKey][]metrics.MetricResult, error)) {
	d.asked, d.answer = append(d.asked, rows), fn
}

func podRows(namespace string, from, to int) (out []realtime.ObjectKey) {
	for i := from; i < to; i++ {
		out = append(out, realtime.ObjectKey{UID: fmt.Sprint(i), Namespace: namespace, Name: fmt.Sprintf("web-%d", i)})
	}
	return out
}

func cpuOf(at time.Time, values ...float64) []metrics.MetricResult {
	var points []metrics.TimeSeriesPoint
	for i, v := range values {
		points = append(points, metrics.TimeSeriesPoint{Timestamp: at.Unix() - int64(15*(len(values)-1-i)), Value: v})
	}
	return []metrics.MetricResult{{Name: "CPU", Unit: "cores", Series: []metrics.TimeSeries{{Points: points}}}}
}

func (r *Rows) cpu(row realtime.ObjectKey) list.Cell {
	return rowReader{r, metrics.UsageColumns[0]}.Cell(&realtime.Record{UID: row.UID, Namespace: row.Namespace, Name: row.Name})
}

func TestRows(t *testing.T) {
	d := &rowDesk{}
	changed := 0
	r := NewRows(t.Context(), d, "ctx", "core.v1.pods", func() { changed++ }, func() { changed++ })
	now := time.Unix(1_700_000_000, 0)
	rows := podRows("shop", 0, 3)

	testza.AssertTrue(t, r.See(now, rows).IsZero())
	testza.AssertLen(t, d.asked, 0, "nothing is known of the sources")
	d.sources(metrics.MetricsCapability{})
	testza.AssertTrue(t, r.See(now, rows).IsZero())
	testza.AssertLen(t, d.asked, 0, "there is no source")
	testza.AssertContains(t, r.cpu(rows[0]).Tip, "No metrics sources")

	d.sources(metrics.MetricsCapability{HasPrometheus: true})
	testza.AssertEqual(t, list.Cell{}, r.cpu(rows[0]))
	testza.AssertEqual(t, now.Add(settled), r.See(now, rows))
	now = now.Add(settled)
	r.See(now, rows)
	testza.AssertEqual(t, [][]realtime.ObjectKey{rows}, d.asked)
	testza.AssertTrue(t, r.See(now.Add(time.Minute), rows).IsZero(), "one question at a time")
	d.answer(map[realtime.ObjectKey][]metrics.MetricResult{rows[0]: cpuOf(now, 0.1, 0.4, 0.2), rows[1]: cpuOf(now, 0.3)}, nil)
	testza.AssertEqual(t, 3, changed)

	c := r.cpu(rows[0])
	testza.AssertEqual(t, "200m", c.Text)
	testza.AssertEqual(t, []float32{0.9, 0.25, 0.95, 1, 1, 0.5}, c.Line)
	testza.AssertTrue(t, strings.HasPrefix(c.Tip, "200m now, 100m to 400m since "))
	testza.AssertEqual(t, "300m", r.cpu(rows[1]).Text)
	testza.AssertEqual(t, list.Unavailable, r.cpu(rows[2]).Kind)

	// The same rows are asked about again after a while, others once they stay.
	testza.AssertEqual(t, now.Add(often), r.See(now, rows))
	now = now.Add(time.Second)
	for i := range 5 {
		now = now.Add(100 * time.Millisecond)
		testza.AssertEqual(t, now.Add(settled), r.See(now, podRows("shop", i+1, i+4)))
	}
	testza.AssertLen(t, d.asked, 1)
	r.See(now.Add(settled), podRows("shop", 5, 8))
	testza.AssertLen(t, d.asked, 2)
	testza.AssertEqual(t, "200m", r.cpu(rows[0]).Text, "what is known stays")
	d.answer(nil, fmt.Errorf("no answer"))
	testza.AssertEqual(t, "—", r.cpu(podRows("shop", 5, 6)[0]).Text)
}

func TestRows_MetricsServer(t *testing.T) {
	d := &rowDesk{}
	r := NewRows(t.Context(), d, "ctx", "core.v1.pods", func() {}, func() {})
	now, rows := time.Unix(1_700_000_000, 0), podRows("shop", 0, 1)
	r.See(now.Add(-settled), rows)
	d.sources(metrics.MetricsCapability{HasMetricsServer: true})
	for i := range 30 {
		r.See(now, rows)
		d.answer(map[realtime.ObjectKey][]metrics.MetricResult{rows[0]: cpuOf(now, float64(i+1)/10)}, nil)
		now = now.Add(often)
	}
	testza.AssertEqual(t, "3", r.cpu(rows[0]).Text)
	testza.AssertLen(t, r.cpu(rows[0]).Line, 2*21, "five minutes of what was heard")

	// Too many: not asked again, but for a namespace.
	all := append(podRows("blog", 1, 2), rows...)
	asked := len(d.asked)
	r.See(now, all)
	d.answer(nil, fmt.Errorf("listing: %w", metrics.ErrTooManyResources))
	testza.AssertTrue(t, r.See(now.Add(time.Hour), all).IsZero())
	testza.AssertLen(t, d.asked, asked+1)
	testza.AssertEqual(t, "Too many", r.cpu(all[0]).Text)
	r.See(now.Add(time.Hour), rows)
	testza.AssertLen(t, d.asked, asked+2)
}

func TestRows_Columns(t *testing.T) {
	testza.AssertNil(t, NewRows(t.Context(), nil, "ctx", "apps.v1.deployments", nil, nil))
	d := &rowDesk{}
	r := NewRows(t.Context(), d, "ctx", "core.v1.nodes", nil, func() {})
	kind := &resource.Descriptor{Columns: []resource.Column{{Name: "Name"}, {Name: "Status"}, {Name: "Roles", Hidden: true}, {Name: "Age"}}}
	shown := func(prefs *config.GVRColumnPrefs) (out []string) {
		l := list.Columns(r.Columns(kind, prefs), prefs)
		for _, c := range l.Shown {
			out = append(out, c.ID)
		}
		return out
	}
	plain, all := []string{"Name", "Status", "Age"}, []string{"Name", "Status", "Age", metrics.CPUColumn, metrics.MemoryColumn}
	testza.AssertEqual(t, plain, shown(nil), "nothing is known of the sources")
	cpu := list.Column{ID: metrics.CPUColumn}
	r.Dress(&cpu)
	testza.AssertTrue(t, cpu.Unsorted)

	// What is kept while they cannot show does not say that the user hid them.
	l := list.Columns(r.Columns(kind, nil), nil)
	kept := l.Prefs()
	r.Keep(kept)
	testza.AssertEqual(t, []string{"Name", "Status", "Roles", "Age"}, kept.KnownColumns)
	d.sources(metrics.MetricsCapability{})
	r.Dress(&cpu)
	testza.AssertTrue(t, cpu.Unsorted && strings.HasPrefix(cpu.Why, NoSourceTitle))

	d.sources(metrics.MetricsCapability{HasMetricsServer: true})
	cpu = list.Column{ID: metrics.CPUColumn}
	r.Dress(&cpu)
	testza.AssertTrue(t, !cpu.Unsorted && cpu.Restless && cpu.Why == "")
	testza.AssertEqual(t, all, shown(nil))
	testza.AssertEqual(t, all, shown(kept), "only the sort or a width was changed")
	known := []string{"Name", "Status", "Roles", "Age", "usage:cpu"}
	testza.AssertEqual(t, []string{"Name", "Age"}, shown(&config.GVRColumnPrefs{Order: []string{"Name", "Age"}, KnownColumns: known}), "the user's own columns")
	testza.AssertEqual(t, all, shown(&config.GVRColumnPrefs{Order: plain, KnownColumns: known}))
	l = list.Columns(r.Columns(kind, nil), nil)
	l.Show(metrics.CPUColumn, false)
	kept = l.Prefs()
	r.Keep(kept)
	testza.AssertEqual(t, []string{"Name", "Status", "Age", metrics.MemoryColumn}, shown(kept), "hidden by the user")
	testza.AssertLen(t, kind.Columns, 4)
}

// Sorted by what they use the cells say what they are sorted by.
func TestRows_Sorted(t *testing.T) {
	d := &rowDesk{}
	r := NewRows(t.Context(), d, "ctx", "core.v1.pods", func() {}, func() {})
	now, rows := time.Unix(1_700_000_000, 0), podRows("shop", 0, 3)
	d.sources(metrics.MetricsCapability{HasPrometheus: true})
	r.See(now.Add(-settled), rows)
	r.See(now, rows)
	d.answer(map[realtime.ObjectKey][]metrics.MetricResult{rows[0]: cpuOf(now, 0.1, 0.4, 0.2), rows[1]: cpuOf(now, 0.3)}, nil)
	r.Sorted(&realtime.Reading{Columns: map[string]map[realtime.ObjectName]float64{metrics.CPUColumn: {{Namespace: "shop", Name: "web-0"}: 1.5, {Namespace: "shop", Name: "web-2"}: 0.007}}})
	c := r.cpu(rows[0])
	testza.AssertEqual(t, "1.5", c.Text)
	testza.AssertLen(t, c.Line, 6)
	testza.AssertTrue(t, strings.HasPrefix(c.Tip, "1.5 now, 100m to 400m since "))
	testza.AssertEqual(t, "—", r.cpu(rows[1]).Text, "it is among the last, whatever it used")
	testza.AssertEqual(t, "7m", r.cpu(rows[2]).Text)
	r.Sorted(nil)
	testza.AssertEqual(t, "200m", r.cpu(rows[0]).Text)
}
