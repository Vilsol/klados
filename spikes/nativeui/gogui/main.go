// Command gogui is the go-gui spike: klados' pod list from the in-process
// realtime engine over the fake cluster, drawn by go-gui (a view function
// rebuilt every frame over a widget library; purego, no cgo; EGL/OpenGL with
// a CPU fallback; native Wayland).
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
)

const (
	gvr      = "core.v1.pods"
	listID   = "pods"
	filterID = "filter"
	rowH     = 26
	paneW    = 640
)

// The app's dark tokens (packages/ui/src/lib/theme.css).
var (
	colBg      = gui.Hex(0x0f172a)
	colFg      = gui.Hex(0xf8fafc)
	colMuted   = gui.Hex(0x94a3b8)
	colSurface = gui.Hex(0x1e293b)
	colSel     = gui.Hex(0x1d4ed8)
)

type App struct {
	eng  *core.Engine
	tbl  *core.Table
	pane *core.ObjectPane

	filter    string
	sel       core.Selection
	lastFocus int
	focused   bool
	meter     *core.FrameMeter
	mode      core.Mode
	scroll    core.ScrollTest
	now       time.Time
	width     int
	height    int

	rows core.Rows
	// The first row the list built last frame: VirtualList decides what is
	// visible while it lays out, after the view function has run.
	first, seenMin int
	page           int
}

func main() {
	spec := flag.String("fake-cluster", "pods=100000,churn=1000", "synthetic cluster spec, as klados --fake-cluster")
	shot := flag.String("screenshot", "", "render one frame with go-gui's CPU renderer into this PNG once the list is live, and exit; no window")
	flag.Parse()

	ctx := logging.Setup()
	eng, err := core.Start(ctx, *spec)
	if err != nil {
		log.Fatal(err)
	}
	defer eng.Close()

	gui.SetTheme(gui.ThemeDark)
	// Frames are counted where the backend presents them (patches/0002):
	// build is the frame's view, layout and render-list build
	// (WindowCfg.Timings), submit the GL draw and buffer swap after it. The
	// view function itself can run twice for one presented frame.
	gui.OnPresented = func(w *gui.Window, submit time.Duration) {
		a := gui.State[App](w)
		t := w.Timings()
		end := time.Now()
		built := end.Add(-submit)
		a.meter.End(built.Add(-(t.ViewGen + t.LayoutArrange + t.RenderBuild)), built, end)
		// The scroll test steps once per presented frame, as in the other
		// spikes (a step per view call would move twice as far per frame).
		if a.scroll.Step > 0 {
			if pos := a.scroll.Next(a.rows.Total, a.page, a.tbl.Live()); pos >= 0 {
				a.meter.Record(true)
				w.ScrollToIndex(listID, pos)
				a.first = pos
			} else if a.scroll.Done {
				a.scroll.Step = 0
				a.meter.Record(false)
				fmt.Fprintln(os.Stderr, a.meter.History().Summary("gogui", a.rows.WindowsPerSecond()))
			}
		}
	}
	core.Profile()
	app := &App{eng: eng, meter: core.NewFrameMeter(), mode: core.ModeFromEnv()}
	app.scroll.Step = app.mode.ScrollStep
	var pending atomic.Bool
	w := gui.NewWindow(gui.WindowCfg{
		State:   app,
		Title:   "klados native spike: go-gui",
		Width:   1600,
		Height:  1000,
		OnInit:  func(w *gui.Window) { w.SetView(mainView) },
		OnEvent: onEvent,
		Timings: true,
	})
	// View notifications arrive on engine goroutines; one queued redraw at a
	// time is enough (QueueCommand wakes the main loop).
	app.tbl = eng.OpenTable(gvr, func() {
		if pending.CompareAndSwap(false, true) {
			w.QueueCommand(func(w *gui.Window) {
				pending.Store(false)
				w.UpdateWindow()
			})
		}
	}, "Node")
	app.rows.T = app.tbl
	defer app.tbl.Close()

	if *shot != "" {
		if err := waitLive(app.tbl); err != nil {
			log.Fatal(err)
		}
		if err := soft.RenderToPNG(w, 1, *shot); err != nil {
			log.Fatal(err)
		}
		return
	}
	backend.Run(w)
	if app.pane != nil {
		app.pane.Close()
	}
	os.Exit(0)
}

func waitLive(t *core.Table) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		w := t.Window(0, 1)
		if strings.HasPrefix(t.StatusLine(w.Total), "live") && !w.Provisional && w.Total > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("view not live: %s", t.StatusLine(w.Total))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// onEvent sees the events no widget consumed: Ctrl+F and Escape. The list
// handles arrows, PageUp/PageDown, Home and End itself (it moves its focused
// index), and the view follows that index with the selection.
func onEvent(e *gui.Event, w *gui.Window) {
	if e.Type != gui.EventKeyDown {
		return
	}
	app := gui.State[App](w)
	switch {
	case e.KeyCode == gui.KeyF && e.Modifiers&gui.ModCtrl != 0:
		w.SetFocus(filterID)
		e.IsHandled = true
	case e.KeyCode == gui.KeyEscape:
		if app.pane != nil {
			app.pane.Close()
			app.pane = nil
		}
		w.SetFocus(listID)
		e.IsHandled = true
	}
}

func mainView(w *gui.Window) gui.View {
	app := gui.State[App](w)
	app.now = time.Now()
	if app.mode.Stress || app.scroll.Step > 0 {
		w.QueueCommand(func(w *gui.Window) { w.UpdateWindow() })
	}
	if !app.focused {
		app.focused = true
		w.QueueCommand(func(w *gui.Window) { w.SetFocus(listID) })
	}

	ww, wh := w.WindowSize()
	app.width, app.height = ww, wh
	page := max((wh-100)/rowH, 1)
	if app.seenMin < 1<<62 && !app.scroll.Active() {
		app.first = app.seenMin
	}
	app.seenMin = 1 << 62
	app.page = page
	app.rows.Frame(app.first, page)
	if fi := w.VirtualListFocusedIndex(listID); fi != app.lastFocus {
		app.lastFocus = fi
		if k, ok := app.tbl.KeyAt(fi); ok {
			app.selectRow(k, fi)
		}
	}

	body := []gui.View{tableView(w, app)}
	if app.pane != nil {
		body = append(body, paneView(app))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   colBg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			toolbar(app),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: body}),
			statusBar(app),
		},
	})
}

func (app *App) selectRow(k realtime.ObjectKey, i int) {
	if app.sel.Valid && app.sel.Key.UID == k.UID {
		app.sel.Index = i
		return
	}
	app.sel = core.Selection{Key: k, Index: i, Valid: true}
	if app.pane != nil {
		app.pane.Close()
		app.pane = nil
	}
	p, err := app.eng.OpenObject(gvr, k, func() {})
	if err != nil {
		log.Println(err)
		return
	}
	app.pane = p
}

func text(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func toolbar(app *App) gui.View {
	lines := app.meter.Stats().Lines()
	mode := "redraw on change"
	switch {
	case app.scroll.Step > 0 && !app.scroll.Done:
		mode = "SCROLL TEST"
	case app.mode.Stress:
		mode = "STRESS: redraw every frame"
	}
	lines = append(lines, fmt.Sprintf("%dx%d logical px  %s  %s  View.Window %.0f/s   %s",
		app.width, app.height, windowing(), core.GraphicsInfo(), app.rows.WindowsPerSecond(), mode))
	readout := make([]gui.View, len(lines))
	for i, l := range lines {
		readout[i] = mono(l, colMuted, 11)
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PadAll(8),
		Spacing: gui.SpacingMedium,
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			text("Pods", colFg, 15),
			gui.Input(gui.InputCfg{
				ID:          filterID,
				Text:        app.filter,
				Placeholder: "Filter by name (Ctrl+F)",
				Width:       360,
				OnTextChanged: func(s string, ctx gui.EventCtx) {
					a := gui.State[App](ctx.Window)
					a.filter = s
					a.tbl.SetSearch(s)
					ctx.Window.ScrollToIndex(listID, 0)
				},
				OnEnter: func(ctx gui.EventCtx) { ctx.Window.SetFocus(listID) },
			}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Content: []gui.View{
				gui.Column(gui.ContainerCfg{Sizing: gui.FitFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: readout}),
			}}),
		},
	})
}

func mono(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleCodeSmall
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

// windowing repeats go-gui's choice (gui/backend/gl/runapp_x11.go).
func windowing() string {
	switch os.Getenv("GOGUI_WAYLAND") {
	case "0":
		return "X11"
	case "1":
		return "Wayland"
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return "Wayland"
	}
	return "X11"
}

func cell(col core.Column, content gui.View, onClick func(gui.EventCtx)) gui.View {
	cfg := gui.ContainerCfg{
		Sizing:  gui.FixedFill,
		Width:   float32(col.Width),
		Clip:    true,
		Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign:  gui.VAlignMiddle,
		OnClick: onClick,
		Content: []gui.View{content},
	}
	if col.Width == 0 {
		cfg.Sizing, cfg.MinWidth = gui.FillFill, 120
	}
	return gui.Row(cfg)
}

func tableView(w *gui.Window, app *App) gui.View {
	sortID, desc := app.tbl.Sort()
	header := make([]gui.View, len(app.tbl.Columns))
	for i, c := range app.tbl.Columns {
		title := c.Title
		if c.ID == sortID {
			title += map[bool]string{false: " ▲", true: " ▼"}[desc]
		}
		id := c.ID
		header[i] = cell(c, text(title, colMuted, 13), func(ctx gui.EventCtx) {
			a := gui.State[App](ctx.Window)
			a.tbl.ToggleSort(id)
			ctx.Window.ScrollToIndex(listID, 0)
			ctx.Consume()
		})
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: rowH, Color: colSurface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: header}),
			gui.VirtualList(gui.VirtualListCfg{
				ID:         listID,
				ItemCount:  app.rows.Total,
				Sizing:     gui.FillFill,
				Color:      colBg,
				SizeBorder: gui.NoBorder,
				// One row past each edge, as Gio's layout.List builds: the
				// default (half a viewport each side) builds twice the rows.
				OverscanPx: rowH,
				Padding:    gui.PaddingNone,
				ItemHeight: func(int, float32) float32 { return rowH },
				ItemView:   func(i int, _ float32) gui.View { return rowView(app, i) },
			}),
		},
	})
}

func rowView(app *App, i int) gui.View {
	app.seenMin = min(app.seenMin, i)
	rec := app.rows.At(i)
	if rec == nil {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: rowH})
	}
	cells := make([]gui.View, len(app.tbl.Columns))
	for j, c := range app.tbl.Columns {
		cells[j] = cell(c, text(core.CellText(rec, c, app.now), colFg, 13), nil)
	}
	bg := gui.Color{}
	if app.sel.Valid && rec.UID == app.sel.Key.UID {
		bg = colSel
	}
	key := realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  rowH,
		Color:   bg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		OnClick: func(ctx gui.EventCtx) {
			a := gui.State[App](ctx.Window)
			a.selectRow(key, i)
			a.lastFocus = i
			ctx.Window.SetVirtualListFocusedIndex(listID, i)
			ctx.Window.SetFocus(listID)
			ctx.Consume()
		},
		Content: cells,
	})
}

func paneView(app *App) gui.View {
	code := gui.CurrentTheme().TextStyleCodeSmall
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FixedFill,
		Width:   paneW,
		Color:   colSurface,
		Padding: gui.PadAll(10),
		Spacing: gui.SpacingSmall,
		Content: []gui.View{
			text(app.pane.Key.Namespace+"/"+app.pane.Key.Name+"   (Esc closes)", colMuted, 13),
			gui.Input(gui.InputCfg{
				ID:        "yaml",
				Mode:      gui.InputMultiline,
				ReadOnly:  true,
				Text:      app.pane.YAML(),
				Sizing:    gui.FillFill,
				TextStyle: code,
			}),
		},
	})
}

func statusBar(app *App) gui.View {
	line := app.tbl.StatusLine(app.rows.Total)
	if id, desc := app.tbl.Sort(); id != "" {
		line += fmt.Sprintf(" · sorted by %s %s", id, map[bool]string{false: "asc", true: "desc"}[desc])
	}
	if app.sel.Valid {
		line += fmt.Sprintf(" · row %d selected", app.sel.Index+1)
	}
	if strings.TrimSpace(app.filter) != "" {
		line += fmt.Sprintf(" · filter %q", app.filter)
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  24,
		Color:   colSurface,
		Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{text(line, colMuted, 12)},
	})
}
