package tmpl

import (
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail/detailtest"
)

const podRef = `{"gvr":"core.v1.pods","kind":"Pod","namespace":"shop","name":"web"}`

// measured is a panel of the pod web, of which a Prometheus knows two containers.
func measured(t *testing.T, sources metrics.MetricsCapability, blocks string) (r *rig, asked *[]int) {
	r = newRig(t, 700, 900, page(blocks))
	asked = &[]int{}
	c := &detailtest.Cluster{Post: func(fn func()) { r.w.QueueCommand(func(*gui.Window) { fn() }) }, Sources: sources}
	c.Place.Context, c.Place.Object.GVR, c.Place.Object.Namespace, c.Place.Object.Name = "prod", "core.v1.pods", "shop", "web"
	c.Usage = func(_ realtime.ObjectRef, minutes int) *metrics.MetricsResponse {
		*asked = append(*asked, minutes)
		points := func(v float64) (out []metrics.TimeSeriesPoint) {
			for i := range 60 {
				out = append(out, metrics.TimeSeriesPoint{Timestamp: 1_766_239_200 + int64(i*minutes), Value: v})
			}
			return out
		}
		series := func(v float64) []metrics.TimeSeries {
			return []metrics.TimeSeries{{Labels: map[string]string{"container": "app"}, Points: points(v)}, {Labels: map[string]string{"container": "sidecar"}, Points: points(v / 2)}}
		}
		return &metrics.MetricsResponse{Source: metrics.SourcePrometheus, Metrics: []metrics.MetricResult{{Name: "CPU Usage", Unit: "cores", Series: series(0.2)}, {Name: "Memory Usage", Unit: "bytes", Series: series(64 << 20)}}}
	}
	r.p.opt.Site = c.Site("example")
	r.w.InvalidateLayout()
	r.frames(6)
	return r, asked
}

func (r *rig) images() (out []string) {
	for _, n := range r.desk.nodes {
		if n.Role == gui.AccessRoleImage && n.Label != "" {
			out = append(out, n.Label+": "+n.Description)
		}
	}
	return out
}

var prometheus = metrics.MetricsCapability{HasPrometheus: true}

// What the object uses is the sum of its containers, read once for the charts
// of one range, which share a zoom.
func TestChartOfUsage(t *testing.T) {
	r, asked := measured(t, prometheus, `{"t":"chart","k":"0","range":"1h","unit":"auto","series":[{"label":"CPU","usage":"cpu","ref":`+podRef+`}],"markers":[{"value":0.5,"label":"request"},{"value":1,"label":"limit","tone":"error"}]},
		{"t":"chart","k":"1","range":"1h","min":"auto","height":"s","series":[{"label":"Memory","usage":"memory","ref":`+podRef+`}]}`)
	testza.AssertEqual(t, []int{60}, *asked)
	images := r.images()
	testza.AssertLen(t, images, 2)
	testza.AssertTrue(t, strings.Contains(images[0], "CPU: 300m at the end, lowest 300m, highest 300m. request: 500m. limit: 1."), images[0])
	testza.AssertTrue(t, strings.Contains(images[1], "Memory: 96 MiB at the end"), images[1])

	a, b := r.p.charts["0"].view, r.p.charts["1"].view
	testza.AssertEqual(t, a.Span, b.Span)
	testza.AssertNoError(t, r.w.TestClick(a.ID[:len(a.ID)-len(":chart")]+":range-6h"))
	r.frames(4)
	testza.AssertEqual(t, []int{60, 360}, *asked)

	r.p.Rest()
	testza.AssertFalse(t, r.p.usages[60].feed.Reading())
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertTrue(t, r.p.usages[60].feed.Reading(), "it goes on when somebody looks")
}

func TestChartOfData(t *testing.T) {
	at := func(i int) string {
		return time.Unix(1_766_239_200+int64(i)*60, 0).UTC().Format(time.RFC3339)
	}
	points := `[{"t":"` + at(0) + `","v":1},{"t":"` + at(1) + `","v":3},{"t":"` + at(2) + `","v":2}]`
	r, asked := measured(t, prometheus, `{"t":"chart","k":"0","kind":"stackedArea","unit":"count","series":[{"label":"Ready","points":`+points+`},{"label":"Queries","state":"unavailable","error":"Prometheus queries are not available yet"}]},
		{"t":"chart","k":"1","series":[{"label":"Broken","state":"error","error":"no such key"}]},{"t":"chart","k":"2","series":[{"label":"Other","usage":"cpu","ref":{"gvr":"core.v1.pods","kind":"Pod","namespace":"shop","name":"other"}}]}`)
	images := r.images()
	testza.AssertLen(t, images, 1)
	testza.AssertTrue(t, strings.Contains(images[0], "Ready: 2 at the end, lowest 1, highest 3."), images[0])
	testza.AssertTrue(t, r.reads("Queries: not available: Prometheus queries are not available yet"))
	testza.AssertTrue(t, r.reads("Broken: not available: no such key"))
	testza.AssertTrue(t, r.reads("Other: not available: a chart block shows only the panel's own object"))
	testza.AssertLen(t, *asked, 0)
}

func TestChartWithoutSources(t *testing.T) {
	r, _ := measured(t, metrics.MetricsCapability{}, `{"t":"chart","k":"0","series":[{"label":"CPU","usage":"cpu","ref":`+podRef+`}]}`)
	testza.AssertTrue(t, r.reads("No metrics sources available: Install metrics-server or configure a Prometheus endpoint to enable metrics."))
	testza.AssertLen(t, r.images(), 0)
}

func TestGalleryOfCharts(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
		r, _ := measured(t, prometheus, `{"t":"section","k":"s","title":"Usage","blocks":[{"t":"chart","k":"0","kind":"area","series":[{"label":"CPU","usage":"cpu","ref":`+podRef+`}],"markers":[{"value":0.5,"label":"request"}]},
			{"t":"chart","k":"1","height":"s","series":[{"label":"Memory","usage":"memory","ref":`+podRef+`}]}]}`)
		r.w.SetTheme(theme)
		r.frames(4)
		testza.AssertLen(t, r.images(), 2)
		r.shoot("chart-block-" + theme.Name)
	}
}
