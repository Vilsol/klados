// The list spike on FluidUI, the GPU toolkit in Wails v3.2.0: the pod list of the
// other spikes (../gogui, ../gio, ../qt) with the same core, measured the same way.
package main

import (
	"flag"
	"fmt"
	"image/color"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/spikes/nativeui/core"
)

const (
	gvr      = "core.v1.pods"
	rowH     = 26
	overscan = 1
	filterID = "filter"
	listID   = "pods"
	headerID = "header"
)

var (
	colFg      = color.NRGBA{0xd4, 0xd4, 0xd8, 0xff}
	colMuted   = color.NRGBA{0x8b, 0x8b, 0x95, 0xff}
	colBg      = color.NRGBA{0x18, 0x18, 0x1b, 0xff}
	colSurface = color.NRGBA{0x22, 0x22, 0x27, 0xff}
	colSel     = color.NRGBA{0x2b, 0x3a, 0x55, 0xff}
)

type App struct {
	tbl    *core.Table
	rows   core.Rows
	meter  *core.FrameMeter
	mode   core.Mode
	scroll core.ScrollTest

	view *window.View
	list *fluidui.VirtualList
	now  time.Time

	status  *fluidui.Property[string]
	readout *fluidui.Property[string]
	told    time.Time
	partial int
	changed atomic.Bool
}

func main() {
	spec := flag.String("fake-cluster", "pods=100000,churn=1000", "synthetic cluster spec, as klados --fake-cluster")
	size := flag.String("size", "1600x1000", "size of the window's content")
	flag.Parse()
	var width, height int
	if _, err := fmt.Sscanf(*size, "%dx%d", &width, &height); err != nil {
		log.Fatal(err)
	}

	eng, err := core.Start(logging.Setup(), *spec)
	if err != nil {
		log.Fatal(err)
	}
	core.Profile()
	a := &App{
		meter: core.NewFrameMeter(), mode: core.ModeFromEnv(),
		status: fluidui.NewProperty(""), readout: fluidui.NewProperty(""),
	}
	a.scroll.Step = a.mode.ScrollStep
	a.tbl = eng.OpenTable(gvr, func() {
		if v := a.view; v != nil && a.changed.CompareAndSwap(false, true) {
			v.Invalidate()
		}
	}, "Node")
	a.rows.T = a.tbl

	app := application.New(application.Options{
		Name:       "klados-spike",
		OnShutdown: func() { a.tbl.Close(); eng.Close() },
	})
	app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Title: "klados native spike: fluidui", Width: width, Height: height,
		Content: window.Content(a.content, window.WithView(a.opened)),
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *App) opened(v *window.View) {
	a.view = v
	v.Update = a.update
	v.NextUpdate = func() time.Duration {
		if a.mode.Stress || a.scroll.Step > 0 {
			return 0
		}
		return -1
	}
	v.ObserveFrames(a.drawn)
}

// update runs before each frame, and says whether there is anything new to draw.
func (a *App) update() bool {
	changed := a.changed.Swap(false) || a.mode.Stress || a.scroll.Step > 0
	a.now = time.Now()
	first, visible := a.visible()
	a.rows.Frame(first, visible)
	if a.list.Count() != a.rows.Total {
		a.list.SetCount(a.rows.Total)
	}
	// Only with other news: the readout is of the last frames, so it would call for the next.
	if changed && a.now.Sub(a.told) > time.Second/2 {
		a.told = a.now
		a.status.Set(a.tbl.StatusLine(a.rows.Total))
		a.readout.Set(strings.Join(a.meter.Stats().Lines(), "\n") + "\n" + core.GraphicsInfo())
	}
	return changed
}

func (a *App) visible() (first, count int) {
	root := a.list.Root()
	b, _ := a.view.UI.Bounds(root.ID)
	return max(int(root.ScrollY/rowH)-overscan, 0), int(b.H/rowH) + 2*overscan
}

func (a *App) drawn(painted, partial bool, cpu time.Duration) {
	if !painted {
		return
	}
	end := time.Now()
	a.meter.End(end.Add(-cpu), end, end)
	if partial && a.scroll.Active() {
		a.partial++
	}
	if a.scroll.Step == 0 {
		return
	}
	_, page := a.visible()
	if pos := a.scroll.Next(a.rows.Total, page-2*overscan, a.tbl.Live()); pos >= 0 {
		a.meter.Record(true)
		_ = a.view.UI.ScrollTo(a.list.Root().ID, 0, float64(pos*rowH))
	} else if a.scroll.Done {
		a.scroll.Step = 0
		a.meter.Record(false)
		fmt.Fprintln(os.Stderr, a.meter.History().Summary("wailsgpu", a.rows.WindowsPerSecond()), "partial="+fmt.Sprint(a.partial))
	}
	a.view.Invalidate()
}

func (a *App) content() fluidui.Element {
	filter := fluidui.NewProperty("")
	filter.Watch(func(s string) {
		a.tbl.SetSearch(s)
		if a.view != nil {
			_ = a.view.UI.ScrollTo(a.list.Root().ID, 0, 0)
		}
	})
	header := fluidui.NewCustom(a.paintHeader).ID(headerID).Height(fluidui.Px(rowH))
	header.Widget.OnPointer = a.headerPressed
	return fluidui.FlexColumn(
		fluidui.FlexRow(
			fluidui.Text("Pods").FontSize(15),
			fluidui.Input().ID(filterID).Placeholder("Filter by name").BindValue(filter).Width(fluidui.Px(360)),
			fluidui.Text("").BindText(a.readout).FontSize(11).Muted(),
		).Gap(12).Padding(8),
		header,
		fluidui.NewVirtualList(fluidui.VirtualListOptions{
			RowHeight: rowH, FixedRowHeight: true,
			Flex:       &fluidui.FlexStyle{Grow: 1},
			Background: func(r *fluidui.Renderer, b fluidui.Rect) { r.Fill(b, 0, colBg) },
			Paint:      a.paintRow,
			AccessibleLabel: func(i int) string {
				if rec := a.rows.At(i); rec != nil {
					return rec.Namespace + "/" + rec.Name
				}
				return ""
			},
		}).ID(listID).Into(&a.list),
		fluidui.Text("").BindText(a.status).FontSize(12).Muted().Padding(4),
	)
}

// cells calls f with the rectangle of each column in a row of the table.
func (a *App) cells(b fluidui.Rect, f func(c core.Column, b fluidui.Rect)) {
	fixed, open := 0, 0
	for _, c := range a.tbl.Columns {
		fixed += c.Width
		if c.Width == 0 {
			open++
		}
	}
	x := b.X
	for _, c := range a.tbl.Columns {
		w := float64(c.Width)
		if c.Width == 0 {
			w = max(120, (b.W-float64(fixed))/float64(open))
		}
		f(c, fluidui.Rect{X: x, Y: b.Y, W: w, H: b.H})
		x += w
	}
}

func cellText(r *fluidui.Renderer, b fluidui.Rect, s string, c color.Color) {
	in := fluidui.Rect{X: b.X + 8, Y: b.Y, W: b.W - 16, H: b.H}
	r.Clip(in, 0, func() { r.Text(in, s, 13, 400, c, false) })
}

func (a *App) paintRow(r *fluidui.Renderer, i int, b fluidui.Rect, s fluidui.VirtualRowState) {
	if s.Selected {
		r.Fill(b, 0, colSel)
	}
	rec := a.rows.At(i)
	if rec == nil {
		return
	}
	a.cells(b, func(c core.Column, b fluidui.Rect) { cellText(r, b, core.CellText(rec, c, a.now), colFg) })
}

func (a *App) paintHeader(r *fluidui.Renderer, b fluidui.Rect) {
	r.Fill(b, 0, colSurface)
	id, desc := a.tbl.Sort()
	a.cells(b, func(c core.Column, b fluidui.Rect) {
		title := c.Title
		if c.ID == id {
			title += map[bool]string{false: " ▲", true: " ▼"}[desc]
		}
		cellText(r, b, title, colMuted)
	})
}

func (a *App) headerPressed(e fluidui.PointerEvent) bool {
	if e.Phase != fluidui.PointerPress {
		return false
	}
	a.cells(e.Bounds, func(c core.Column, b fluidui.Rect) {
		if e.X >= b.X && e.X < b.X+b.W {
			a.tbl.ToggleSort(c.ID)
			_ = a.view.UI.ScrollTo(a.list.Root().ID, 0, 0)
		}
	})
	return true
}
