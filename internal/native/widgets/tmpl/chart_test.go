package tmpl

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

func (r *rig) images() (out []string) {
	for _, n := range r.desk.nodes {
		if n.Role == gui.AccessRoleImage && n.Label != "" {
			out = append(out, n.Label+": "+n.Description)
		}
	}
	return out
}

// samples are the points of a series, a minute apart.
func samples(values ...float64) string {
	var out []string
	for i, v := range values {
		out = append(out, fmt.Sprintf(`{"t":%q,"v":%g}`, time.Unix(1_766_239_200+int64(i)*60, 0).UTC().Format(time.RFC3339), v))
	}
	return `"points":[` + strings.Join(out, ",") + "]"
}

func charts(t *testing.T, blocks string) *rig {
	r := newRig(t, 700, 900, page(blocks))
	r.frames(6)
	return r
}

// The charts to which the template gave one range share what the user does with it.
func TestChartsOfARange(t *testing.T) {
	of := func(k, rng, label, points string) string {
		return `{"t":"chart","k":"` + k + `","range":"` + rng + `","rangeKey":"range:1h","unit":"auto","series":[{"label":"` + label + `",` + points + `}],"markers":[{"value":0.5,"label":"request"}]}`
	}
	r := charts(t, of("0", "1h", "CPU", `"unit":"cpu",`+samples(0.1, 0.3))+","+of("1", "1h", "Memory", `"unit":"bytes",`+samples(1024, 2048)))
	images := r.images()
	testza.AssertLen(t, images, 2)
	testza.AssertTrue(t, strings.Contains(images[0], "CPU: 300m at the end, lowest 100m, highest 300m. request: 500m."), images[0])
	testza.AssertTrue(t, strings.Contains(images[1], "Memory: 2 KiB at the end"), images[1])
	a, b := r.p.charts["0"].view, r.p.charts["1"].view
	testza.AssertTrue(t, a.Span == b.Span)

	var asked []string
	r.p.opt.Handlers.SelectTab = func(k, id string) { asked = append(asked, k+"="+id) }
	choose := func(label string) error { return r.w.TestClick(strings.TrimSuffix(a.ID, ":chart") + ":range-" + label) }
	testza.AssertNoError(t, choose("6h"))
	r.frames(4)
	testza.AssertEqual(t, []string{"range:1h=6h"}, asked, "the host is told once")
	testza.AssertNotNil(t, r.w.TestClick(strings.TrimSuffix(b.ID, ":chart")+":range-6h"), "one choice for all")

	r.set(page(of("0", "6h", "CPU", samples(1, 2)) + "," + of("1", "6h", "Memory", samples(1, 2))))
	testza.AssertNoError(t, choose("1h"))
	r.frames(4)
	testza.AssertEqual(t, []string{"range:1h=6h", "range:1h=1h"}, asked)
}

// While another range is read the samples from before stay, and it is said.
func TestChartOfTheRangeBefore(t *testing.T) {
	of := func(state, points string) string {
		return page(`{"t":"chart","k":"0","range":"6h","rangeKey":"range:1h","series":[{"label":"CPU",` + state + points + `}]}`)
	}
	r := newRig(t, 700, 900, of(`"state":"pending",`, samples(1, 2)))
	r.frames(6)
	height := r.hears(gui.AccessRoleGroup, "CPU").H
	testza.AssertTrue(t, strings.Contains(r.images()[0], "CPU: 2 at the end"), r.images()[0])
	testza.AssertNotNil(t, r.hears(gui.AccessRoleGroup, "As before; reading the last 6h…"))
	r.set(of("", samples(3, 4)))
	r.frames(4)
	testza.AssertTrue(t, strings.Contains(r.images()[0], "CPU: 4 at the end"), r.images()[0])
	testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "As before; reading the last 6h…"))
	testza.AssertEqual(t, height, r.hears(gui.AccessRoleGroup, "CPU").H)
}

func TestChartStates(t *testing.T) {
	r := charts(t, `{"t":"chart","k":"0","kind":"stackedArea","unit":"count","series":[{"label":"Ready",`+samples(1, 3, 2)+`},{"label":"Queries","state":"unavailable","error":"klados found no Prometheus on this cluster"},{"label":"Old","state":"stale","error":"timeout",`+samples(1, 1)+`}]},
		{"t":"chart","k":"1","series":[{"label":"Broken","state":"error","error":"no such key"}]},{"t":"chart","k":"2","series":[{"label":"Waits","state":"pending"}]},{"t":"chart","k":"3","series":[{"label":"Nothing"}]}`)
	images := r.images()
	testza.AssertLen(t, images, 3)
	testza.AssertEqual(t, "Loading: ", images[1])
	testza.AssertTrue(t, strings.Contains(images[0], "Ready: 2 at the end, lowest 1, highest 3. Old: 1 at the end"), images[0])
	testza.AssertEqual(t, "Nothing: No values.", images[2])
	testza.AssertTrue(t, r.reads("Queries: not available: klados found no Prometheus on this cluster"))
	testza.AssertTrue(t, r.reads("Old: not up to date: timeout"))
	testza.AssertTrue(t, r.reads("Broken: not available: no such key"))
}

func TestGalleryOfCharts(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
		r := charts(t, `{"t":"section","k":"s","title":"Usage","blocks":[{"t":"chart","k":"0","range":"1h","rangeKey":"range:1h","kind":"area","series":[{"label":"CPU","unit":"cpu",`+samples(0.1, 0.2, 0.15, 0.4)+`}],"markers":[{"value":0.5,"label":"request"}]},
			{"t":"chart","k":"1","range":"1h","rangeKey":"range:1h","height":"s","kind":"bar","series":[{"label":"Requests",`+samples(4, 2, 7, 3)+`}]}]}`)
		r.w.SetTheme(theme)
		r.frames(4)
		testza.AssertLen(t, r.images(), 2)
		r.shoot("chart-block-" + theme.Name)
	}
}
