// Command gio is the Gio spike: klados' pod list from the in-process realtime
// engine over the fake cluster, drawn by Gio (immediate mode, its own GPU
// renderer for paths and text, native Wayland).
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/gpu/headless"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
)

const gvr = "core.v1.pods"

// The app's dark tokens (packages/ui/src/lib/theme.css).
var (
	colBg      = rgb(0x0f172a)
	colFg      = rgb(0xf8fafc)
	colMuted   = rgb(0x94a3b8)
	colBorder  = rgb(0x1e293b)
	colAccent  = rgb(0x3b82f6)
	colSurface = rgb(0x1e293b)
	colHover   = rgb(0x334155)
	colSel     = color.NRGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0x55}
)

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

type ui struct {
	eng   *core.Engine
	tbl   *core.Table
	pane  *core.ObjectPane
	th    *material.Theme
	inval func()

	list    widget.List
	filter  widget.Editor
	yaml    widget.Editor
	yamlSrc string
	headers []widget.Clickable
	clicks  []widget.Clickable
	listTag int // focus target of the table's keys
	focused bool

	rows core.Rows
	page int

	sel       core.Selection
	meter     *core.FrameMeter
	mode      core.Mode
	scroll    core.ScrollTest
	windowing string
	size      image.Point
	scale     float32
	now       time.Time
}

func main() {
	spec := flag.String("fake-cluster", "pods=100000,churn=1000", "synthetic cluster spec, as klados --fake-cluster")
	shot := flag.String("screenshot", "", "render offscreen (gpu/headless) into this PNG prefix and exit; no window")
	flag.Parse()

	ctx := logging.Setup()
	eng, err := core.Start(ctx, *spec)
	if err != nil {
		log.Fatal(err)
	}
	defer eng.Close()

	core.Profile()
	u := &ui{eng: eng, th: material.NewTheme(), meter: core.NewFrameMeter(), mode: core.ModeFromEnv(), windowing: "?"}
	u.scroll.Step = u.mode.ScrollStep
	u.th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	u.th.Palette = material.Palette{Bg: colBg, Fg: colFg, ContrastBg: colAccent, ContrastFg: colFg}
	u.list.Axis = layout.Vertical
	u.filter.SingleLine = true
	u.yaml.ReadOnly = true

	if *shot != "" {
		if err := u.screenshots(*shot); err != nil {
			log.Fatal(err)
		}
		return
	}

	go func() {
		w := new(app.Window)
		w.Option(app.Title("klados native spike: Gio"), app.Size(unit.Dp(1600), unit.Dp(1000)))
		u.inval = w.Invalidate
		u.tbl = eng.OpenTable(gvr, u.inval, "Node")
		u.rows.T = u.tbl
		if err := u.run(w); err != nil {
			log.Println(err)
		}
		u.close()
		eng.Close()
		os.Exit(0)
	}()
	app.Main()
}

func (u *ui) close() {
	if u.pane != nil {
		u.pane.Close()
	}
	u.tbl.Close()
}

func (u *ui) run(w *app.Window) error {
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.WaylandViewEvent:
			if e.Surface != nil {
				u.windowing = "Wayland"
			}
		case app.X11ViewEvent:
			if e.Window != 0 {
				u.windowing = "X11"
			}
		case app.FrameEvent:
			start := u.meter.Begin()
			gtx := app.NewContext(&ops, e)
			u.size, u.scale = e.Size, e.Metric.PxPerDp
			u.layout(gtx)
			built := time.Now()
			e.Frame(gtx.Ops)
			u.meter.End(start, built, time.Now())
		}
	}
}

func (u *ui) layout(gtx layout.Context) {
	u.now = time.Now()
	if u.mode.Stress || (u.scroll.Step > 0 && !u.scroll.Done) {
		gtx.Execute(op.InvalidateCmd{})
	}
	u.handleKeys(gtx)
	paint.Fill(gtx.Ops, colBg)
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.toolbar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if u.pane == nil {
				return u.table(gtx)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(0.6, u.table),
				layout.Rigid(vline),
				layout.Flexed(0.4, u.yamlPane),
			)
		}),
		layout.Rigid(u.statusBar),
	)
}

func (u *ui) handleKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "F", Required: key.ModShortcut},
			key.Filter{Name: key.NameEscape},
			key.FocusFilter{Target: &u.listTag},
			key.Filter{Focus: &u.listTag, Name: key.NameUpArrow},
			key.Filter{Focus: &u.listTag, Name: key.NameDownArrow},
			key.Filter{Focus: &u.listTag, Name: key.NamePageUp},
			key.Filter{Focus: &u.listTag, Name: key.NamePageDown},
			key.Filter{Focus: &u.listTag, Name: key.NameHome},
			key.Filter{Focus: &u.listTag, Name: key.NameEnd},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "F":
			gtx.Execute(key.FocusCmd{Tag: &u.filter})
		case key.NameEscape:
			if u.pane != nil {
				u.pane.Close()
				u.pane = nil
			}
			gtx.Execute(key.FocusCmd{Tag: &u.listTag})
		default:
			u.navigate(navOf(e.Name))
		}
	}
}

func navOf(n key.Name) core.Nav {
	switch n {
	case key.NameUpArrow:
		return core.NavUp
	case key.NameDownArrow:
		return core.NavDown
	case key.NamePageUp:
		return core.NavPageUp
	case key.NamePageDown:
		return core.NavPageDown
	case key.NameHome:
		return core.NavHome
	case key.NameEnd:
		return core.NavEnd
	}
	return core.NavNone
}

func (u *ui) navigate(nav core.Nav) {
	i := u.sel.Target(nav, u.page, u.rows.Total)
	if i < 0 {
		return
	}
	k, ok := u.tbl.KeyAt(i)
	if !ok {
		return
	}
	u.selectRow(k, i)
	first := core.ScrollTo(i, u.list.Position.First, max(u.page-1, 1))
	if first != u.list.Position.First {
		u.list.ScrollTo(first)
	}
}

func (u *ui) selectRow(k realtime.ObjectKey, i int) {
	if u.sel.Valid && u.sel.Key.UID == k.UID {
		u.sel.Index = i
		return
	}
	u.sel = core.Selection{Key: k, Index: i, Valid: true}
	if u.pane != nil {
		u.pane.Close()
	}
	p, err := u.eng.OpenObject(gvr, k, u.inval)
	if err != nil {
		log.Println(err)
		u.pane = nil
		return
	}
	u.pane = p
}

func (u *ui) toolbar(gtx layout.Context) layout.Dimensions {
	for {
		ev, ok := u.filter.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			u.tbl.SetSearch(u.filter.Text())
			u.list.ScrollTo(0)
		case widget.SubmitEvent:
			gtx.Execute(key.FocusCmd{Tag: &u.listTag})
		}
	}
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(u.th, unit.Sp(15), "Pods")
				l.Font.Weight = font.SemiBold
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Dp(360)
				gtx.Constraints.Max.X = gtx.Dp(360)
				return box(gtx, colSurface, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						ed := material.Editor(u.th, &u.filter, "Filter by name (Ctrl+F)")
						ed.TextSize = unit.Sp(13)
						ed.HintColor = colMuted
						return ed.Layout(gtx)
					})
				})
			}),
			layout.Flexed(1, u.readout),
		)
	})
}

// readout shows, right-aligned: build and submit times, the interval
// between frames, then what the frames are drawn on.
func (u *ui) readout(gtx layout.Context) layout.Dimensions {
	lines := u.meter.Stats().Lines()
	mode := "redraw on change"
	switch {
	case u.scroll.Step > 0 && !u.scroll.Done:
		mode = "SCROLL TEST"
	case u.mode.Stress:
		mode = "STRESS: redraw every frame"
	}
	lines = append(lines, fmt.Sprintf("%dx%d px  scale %.2g  %s  %s  build %s   View.Window %.0f/s   %s",
		u.size.X, u.size.Y, u.scale, u.windowing, core.GraphicsInfo(), gpuBuild, u.rows.WindowsPerSecond(), mode))
	children := make([]layout.FlexChild, len(lines))
	for i, line := range lines {
		children[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(u.th, unit.Sp(11), line)
			l.Color = colMuted
			l.Alignment = text.End
			l.Font.Typeface = "Go Mono"
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx, children...)
}

// widths resolves column widths in pixels: fixed widths from the
// descriptor, the rest share what is left.
func (u *ui) widths(gtx layout.Context) []int {
	cols := u.tbl.Columns
	out := make([]int, len(cols))
	fixed, flex := 0, 0
	for i, c := range cols {
		if c.Width > 0 {
			out[i] = gtx.Dp(unit.Dp(c.Width))
			fixed += out[i]
		} else {
			flex++
		}
	}
	rest := max(gtx.Constraints.Max.X-fixed, 0)
	for i, c := range cols {
		if c.Width == 0 {
			out[i] = max(rest/flex, gtx.Dp(120))
		}
	}
	return out
}

func (u *ui) table(gtx layout.Context) layout.Dimensions {
	widths := u.widths(gtx)
	rowH := gtx.Dp(26)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.header(gtx, widths, rowH) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			u.page = max(gtx.Constraints.Max.Y/rowH, 1)
			if pos := u.scroll.Next(u.rows.Total, u.page, u.tbl.Live()); pos >= 0 {
				u.meter.Record(true)
				u.list.Position.First, u.list.Position.Offset = pos, 0
			} else if u.scroll.Done && u.scroll.Step > 0 {
				u.scroll.Step = 0
				u.meter.Record(false)
				fmt.Fprintln(os.Stderr, u.meter.History().Summary("gio", u.rows.WindowsPerSecond()))
			}
			u.rows.Frame(u.list.Position.First, u.page)
			u.sel.Track(u.rows.Window())
			area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
			event.Op(gtx.Ops, &u.listTag)
			if !u.focused {
				gtx.Execute(key.FocusCmd{Tag: &u.listTag})
				u.focused = true
			}
			for {
				ev, ok := gtx.Event(pointer.Filter{Target: &u.listTag, Kinds: pointer.Press})
				if !ok {
					break
				}
				if _, ok := ev.(pointer.Event); ok {
					gtx.Execute(key.FocusCmd{Tag: &u.listTag})
				}
			}
			area.Pop()
			if len(u.clicks) < u.page+8 {
				u.clicks = make([]widget.Clickable, u.page+8)
			}
			l := material.List(u.th, &u.list)
			l.AnchorStrategy = material.Overlay
			return l.Layout(gtx, u.rows.Total, func(gtx layout.Context, i int) layout.Dimensions {
				return u.row(gtx, i, widths, rowH)
			})
		}),
	)
}

func (u *ui) header(gtx layout.Context, widths []int, rowH int) layout.Dimensions {
	if len(u.headers) != len(u.tbl.Columns) {
		u.headers = make([]widget.Clickable, len(u.tbl.Columns))
	}
	sortID, desc := u.tbl.Sort()
	for i := range u.headers {
		if u.headers[i].Clicked(gtx) {
			u.tbl.ToggleSort(u.tbl.Columns[i].ID)
			u.list.ScrollTo(0)
		}
	}
	paint.FillShape(gtx.Ops, colSurface, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, rowH)}.Op())
	x := 0
	for i, c := range u.tbl.Columns {
		title := c.Title
		if c.ID == sortID {
			title += map[bool]string{false: " ▲", true: " ▼"}[desc]
		}
		off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		cg := gtx
		cg.Constraints = layout.Exact(image.Pt(widths[i], rowH))
		u.headers[i].Layout(cg, func(gtx layout.Context) layout.Dimensions {
			return cell(gtx, u.th, title, colMuted, font.SemiBold)
		})
		off.Pop()
		x += widths[i]
	}
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, rowH)}
}

func (u *ui) row(gtx layout.Context, i int, widths []int, rowH int) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, rowH)
	rec := u.rows.At(i)
	if rec == nil {
		return layout.Dimensions{Size: size}
	}
	click := &u.clicks[i%len(u.clicks)]
	if click.Clicked(gtx) {
		u.selectRow(realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}, i)
		gtx.Execute(key.FocusCmd{Tag: &u.listTag})
	}
	gtx.Constraints = layout.Exact(size)
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		switch {
		case u.sel.Valid && rec.UID == u.sel.Key.UID:
			paint.FillShape(gtx.Ops, colSel, clip.Rect{Max: size}.Op())
		case click.Hovered():
			paint.FillShape(gtx.Ops, colHover, clip.Rect{Max: size}.Op())
		}
		paint.FillShape(gtx.Ops, colBorder, clip.Rect{Min: image.Pt(0, rowH-1), Max: size}.Op())
		x := 0
		for j, c := range u.tbl.Columns {
			off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
			cg := gtx
			cg.Constraints = layout.Exact(image.Pt(widths[j], rowH))
			cell(cg, u.th, core.CellText(rec, c, u.now), colFg, font.Normal)
			off.Pop()
			x += widths[j]
		}
		return layout.Dimensions{Size: size}
	})
}

func cell(gtx layout.Context, th *material.Theme, s string, c color.NRGBA, w font.Weight) layout.Dimensions {
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, unit.Sp(13), s)
			l.Color = c
			l.Font.Weight = w
			l.MaxLines = 1
			l.Truncator = "…"
			return l.Layout(gtx)
		})
	})
}

func (u *ui) yamlPane(gtx layout.Context) layout.Dimensions {
	if y := u.pane.YAML(); y != u.yamlSrc {
		u.yamlSrc = y
		u.yaml.SetText(y)
	}
	paint.FillShape(gtx.Ops, colSurface, clip.Rect{Max: gtx.Constraints.Max}.Op())
	return layout.UniformInset(unit.Dp(10)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(u.th, unit.Sp(13), u.pane.Key.Namespace+"/"+u.pane.Key.Name+"   (Esc closes)")
				l.Color = colMuted
				return layout.Inset{Bottom: 8}.Layout(gtx, l.Layout)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				ed := material.Editor(u.th, &u.yaml, "")
				ed.Font.Typeface = "Go Mono"
				ed.TextSize = unit.Sp(12)
				return ed.Layout(gtx)
			}),
		)
	})
}

func (u *ui) statusBar(gtx layout.Context) layout.Dimensions {
	line := u.tbl.StatusLine(u.rows.Total)
	if id, desc := u.tbl.Sort(); id != "" {
		line += fmt.Sprintf(" · sorted by %s %s", id, map[bool]string{false: "asc", true: "desc"}[desc])
	}
	if u.sel.Valid {
		line += fmt.Sprintf(" · row %d selected", u.sel.Index+1)
	}
	if strings.TrimSpace(u.filter.Text()) != "" {
		line += " · filter " + fmt.Sprintf("%q", u.filter.Text())
	}
	paint.FillShape(gtx.Ops, colSurface, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(24))}.Op())
	return layout.Inset{Left: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, unit.Sp(12), line)
		l.Color = colMuted
		return l.Layout(gtx)
	})
}

func box(gtx layout.Context, bg color.NRGBA, w layout.Widget) layout.Dimensions {
	m := op.Record(gtx.Ops)
	d := w(gtx)
	call := m.Stop()
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: d.Size}, gtx.Dp(4)).Op(gtx.Ops))
	call.Add(gtx.Ops)
	return d
}

func vline(gtx layout.Context) layout.Dimensions {
	w := gtx.Dp(1)
	paint.FillShape(gtx.Ops, colBorder, clip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Op())
	return layout.Dimensions{Size: image.Pt(w, gtx.Constraints.Max.Y)}
}

// screenshots renders the UI offscreen with gpu/headless (no window, no
// display): once live, at the top; scrolled to the middle with a row
// selected and its YAML open; and sorted by name descending.
func (u *ui) screenshots(prefix string) error {
	const wpx, hpx = 1600, 1000
	hw, err := headless.NewWindow(wpx, hpx)
	if err != nil {
		return err
	}
	defer hw.Release()
	u.tbl = u.eng.OpenTable(gvr, func() {}, "Node")
	u.rows.T = u.tbl
	u.windowing = "headless"
	u.inval = func() {}
	defer u.close()
	var ops op.Ops
	frame := func(name string) error {
		ops.Reset()
		start := u.meter.Begin()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(wpx, hpx))}
		u.size, u.scale = image.Pt(wpx, hpx), 1
		u.layout(gtx)
		built := time.Now()
		if err := hw.Frame(&ops); err != nil {
			return err
		}
		u.meter.End(start, built, time.Now())
		if name == "" {
			return nil
		}
		img := image.NewRGBA(image.Rect(0, 0, wpx, hpx))
		if err := hw.Screenshot(img); err != nil {
			return err
		}
		f, err := os.Create(prefix + name + ".png")
		if err != nil {
			return err
		}
		defer f.Close()
		return png.Encode(f, img)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		w := u.tbl.Window(0, 1)
		if strings.HasPrefix(u.tbl.StatusLine(w.Total), "live") && !w.Provisional && w.Total > 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("view not live: %s", u.tbl.StatusLine(w.Total))
		}
		time.Sleep(100 * time.Millisecond)
	}
	for range 3 {
		if err := frame(""); err != nil {
			return err
		}
	}
	if err := frame("-1-live"); err != nil {
		return err
	}
	u.list.ScrollTo(u.rows.Total / 2)
	_ = frame("")
	u.sel = core.Selection{Index: u.rows.Total/2 + 3, Valid: true}
	u.navigate(core.NavDown)
	for range 20 {
		_ = frame("")
		time.Sleep(50 * time.Millisecond)
	}
	if err := frame("-2-scrolled-selected"); err != nil {
		return err
	}
	u.tbl.ToggleSort("Name")
	u.tbl.ToggleSort("Name")
	time.Sleep(3 * time.Second)
	u.list.ScrollTo(0)
	for range 3 {
		_ = frame("")
	}
	return frame("-3-sorted-name-desc")
}
