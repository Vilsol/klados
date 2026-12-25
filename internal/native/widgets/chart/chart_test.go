package chart

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/chart"
)

// The cursor is at the same time on every chart of the page, and the legend has
// the values there.
func TestPointer(t *testing.T) {
	r := open(t, 900, 700, cpu(), memory())
	a, b := r.charts[0], r.charts[1]
	web := func(v *View) string {
		var values []string
		for _, n := range r.desk.nodes {
			if n.Role == gui.AccessRoleCheckbox && n.Label == "web" {
				values = append(values, n.Description)
			}
		}
		return values[slices.Index(r.charts, v)]
	}
	last := web(a)
	drawn := a.Draws + b.Draws
	r.mouse(gui.EventMouseMove, a, 0.333)
	for _, v := range r.charts {
		testza.AssertTrue(t, v.on)
		testza.AssertEqual(t, float64(start+300), v.at.T)
	}
	testza.AssertEqual(t, core.Cores.Format(a.at.Values[0]), web(a))
	testza.AssertEqual(t, core.Bytes.Format(b.at.Values[0]), web(b))
	testza.AssertTrue(t, r.has(gui.AccessRoleStaticText, "14:05:00 · OOMKilled"))
	testza.AssertEqual(t, drawn, a.Draws+b.Draws, "the lines are not drawn again")

	r.mouse(gui.EventMouseMove, a, -0.2)
	testza.AssertFalse(t, a.on || b.on, "on the labels")
	testza.AssertEqual(t, last, web(a))
}

func TestDragToZoom(t *testing.T) {
	r := open(t, 900, 700, cpu(), memory())
	a, b := r.charts[0], r.charts[1]
	r.mouse(gui.EventMouseDown, b, 0.5)
	r.mouse(gui.EventMouseMove, b, 0.25)
	testza.AssertTrue(t, b.drag)
	testza.AssertFalse(t, r.span.Zoomed())
	r.mouse(gui.EventMouseUp, b, 0.25)
	testza.AssertInRange(t, a.shown.From, start+220, start+230)
	testza.AssertInRange(t, a.shown.To, start+445, start+455)
	testza.AssertEqual(t, a.shown, b.shown)
	r.click(a.ID + ":reset")
	testza.AssertFalse(t, r.span.Zoomed())

	// A click is no zoom, two show all again.
	r.span.Zoom(start, start+100)
	r.settle()
	for range 2 {
		testza.AssertTrue(t, r.span.Zoomed())
		r.mouse(gui.EventMouseDown, a, 0.5)
		r.mouse(gui.EventMouseUp, a, 0.5)
	}
	testza.AssertFalse(t, r.span.Zoomed())
}

func TestKeys(t *testing.T) {
	r := open(t, 900, 700, cpu(), memory())
	a := r.charts[0]
	r.w.SetFocus(a.ID)
	r.settle()
	summary := r.node(gui.AccessRoleImage, "CPU Usage").Description
	testza.AssertTrue(t, strings.HasPrefix(summary, "From 14:00:00 to 14:15:00. web: "), summary)
	testza.AssertTrue(t, strings.HasSuffix(summary, "Limit web: 400m. Request web: 100m. OOMKilled at 14:05:00."), summary)
	r.key(gui.KeyLeft)
	testza.AssertEqual(t, float64(start+900), a.at.T, "it begins at the end")
	r.key(gui.KeyLeft)
	testza.AssertEqual(t, float64(start+885), r.charts[1].at.T)
	r.key(gui.KeyLeft, gui.ModCtrl)
	testza.AssertEqual(t, float64(start+735), a.at.T)
	testza.AssertTrue(t, strings.HasPrefix(r.node(gui.AccessRoleImage, "CPU Usage").Description, "14:12:15, web "))
	r.key(gui.KeyHome)
	testza.AssertEqual(t, float64(start), a.at.T)
	r.char('+')
	testza.AssertEqual(t, core.Range{From: start, To: start + 450}, a.shown)
	r.key(gui.KeyRight, gui.ModShift)
	testza.AssertEqual(t, core.Range{From: start + 112.5, To: start + 562.5}, a.shown)
	r.key(gui.KeyEnd)
	testza.AssertEqual(t, float64(start+900), a.at.T)
	testza.AssertTrue(t, a.shown.To == start+900, "the cursor stays in sight")
	r.char('-')
	testza.AssertFalse(t, r.span.Zoomed())
	r.char('+')
	r.char('0')
	testza.AssertFalse(t, r.span.Zoomed())
	testza.AssertTrue(t, a.Escape(r.w), "the cursor")
	testza.AssertFalse(t, a.Escape(r.w))
}

func TestLegend(t *testing.T) {
	r := open(t, 900, 700, cpu())
	a := r.charts[0]
	testza.AssertTrue(t, r.node(gui.AccessRoleCheckbox, "sidecar").State.Has(gui.AccessStateChecked))
	blue, _ := a.style(0, &look.Dark)
	r.click(a.ID + ":series-web")
	testza.AssertFalse(t, r.node(gui.AccessRoleCheckbox, "web").State.Has(gui.AccessStateChecked))
	testza.AssertEqual(t, 1, strings.Count(a.summary, "at the end"))
	r.click(a.ID + ":series-web")

	// Whoever leaves takes nobody's colour along.
	green, dash := a.style(1, &look.Dark)
	d := cpu()
	d.Series = append(d.Series[1:], series("new", 61, 15, 0.1, 1))
	a.Set(d)
	r.settle()
	now, still := a.style(0, &look.Dark)
	testza.AssertEqual(t, fmt.Sprint(green, dash), fmt.Sprint(now, still))
	now, _ = a.style(1, &look.Dark)
	testza.AssertEqual(t, blue, now)

	other := New("page:z", r.span)
	other.Like = a
	other.Set(core.Data{Series: []core.Series{{Name: "own"}, d.Series[0], {Name: "too"}}})
	like, dash := other.style(1, &look.Dark)
	testza.AssertEqual(t, fmt.Sprint(green, still), fmt.Sprint(like, dash), "on another chart, too")
	testza.AssertEqual(t, map[string]int{"sidecar": 1, "own": 0, "too": 2}, other.slots)

	d.Series = nil
	for i := range 30 {
		d.Series = append(d.Series, series(fmt.Sprint("pod-", i), 5, 15, 0.1, 1))
	}
	a.Set(d)
	r.settle()
	seen := map[string]bool{}
	for i := range 30 {
		color, dash := a.style(i, &look.Dark)
		seen[fmt.Sprint(color, dash)] = true
	}
	testza.AssertLen(t, seen, 30, "no two look the same")
	testza.AssertFalse(t, r.has(gui.AccessRoleCheckbox, "pod-20"))
	r.click(a.ID + ":more")
	testza.AssertTrue(t, r.has(gui.AccessRoleCheckbox, "pod-20"))
}

// Neither no room nor no values is a reason to fail.
func TestLittle(t *testing.T) {
	r := open(t, 80, 300, cpu())
	r.mouse(gui.EventMouseMove, r.charts[0], 0.5)
	r = open(t, 400, 300, core.Data{Title: "Nothing", Series: []core.Series{{Name: "web"}}, Limits: cpu().Limits, Marks: cpu().Marks})
	r.w.SetFocus(r.charts[0].ID)
	r.mouse(gui.EventMouseMove, r.charts[0], 0.5)
	r.key(gui.KeyLeft)
	testza.AssertEqual(t, "No values.", r.node(gui.AccessRoleImage, "Nothing").Description)
	r.click(r.charts[0].ID + ":table")
}

func TestTable(t *testing.T) {
	r := open(t, 900, 700, cpu())
	a := r.charts[0]
	r.click(a.ID + ":table")
	testza.AssertEqual(t, "61 rows, the newest first", r.node(gui.AccessRoleGrid, "CPU Usage").Description)
	row := fmt.Sprintf("20 Dec, 14:15:00, web %s, sidecar %s", core.Cores.Format(a.c.Series[0].Points[60].V), core.Cores.Format(a.c.Series[1].Points[60].V))
	testza.AssertTrue(t, r.has(gui.AccessRoleGroup, row))
	r.click(a.ID + ":series-web")
	testza.AssertFalse(t, r.has(gui.AccessRoleGridCell, "web"))
	r.click(a.ID + ":table")
	testza.AssertFalse(t, r.has(gui.AccessRoleGrid, "CPU Usage"))
}

// New samples, another size and another theme draw it again, a frame alone
// does not.
func TestDraws(t *testing.T) {
	r := open(t, 900, 700, cpu())
	a := r.charts[0]
	n := a.Draws
	r.settle()
	testza.AssertEqual(t, n, a.Draws)
	a.Set(memory())
	r.settle()
	testza.AssertEqual(t, n+1, a.Draws)
	r.w.SetTheme(look.ThemeLight)
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	r.settle()
	testza.AssertEqual(t, n+2, a.Draws)
	testza.AssertLen(t, r.w.TestDuplicateIDs(), 0)
}

func TestScreens(t *testing.T) {
	for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
		r := open(t, 900, 1130, cpu(), kind(memory(), core.Area), kind(cpu(), core.Stacked), kind(memory(), core.Bar))
		r.w.SetTheme(theme)
		r.w.SetFocus(r.charts[0].ID)
		r.mouse(gui.EventMouseMove, r.charts[0], 0.6)
		r.shot("charts-"+theme.Name, 1)
		testza.AssertTrue(t, r.charts[3].Draws > 0)
	}
	gui.SetTheme(look.ThemeDark)
	r := open(t, 420, 330, cpu())
	r.click(r.charts[0].ID + ":table")
	r.shot("charts-table", 2)
}

func kind(d core.Data, k core.Kind) core.Data {
	d.Kind = k
	return d
}

// The chart of another cluster takes the place of the one before, under the same ID,
// and is drawn.
func TestAnotherChartInItsPlace(t *testing.T) {
	r := open(t, 700, 400, cpu())
	for i := range 4 {
		v := New(r.charts[0].ID, r.span)
		v.Set(memory())
		r.charts[0] = v
		r.w.InvalidateLayout()
		r.w.FrameFn()
		testza.AssertTrue(t, v.Draws > 0, "the %d. chart is not on screen", i+2)
	}
}
