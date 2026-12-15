// Command demo is the native YAML editor on go-gui wired to klados in
// process: pick an object of the fake cluster (Pods, Deployments,
// ConfigMaps, Secrets), read it from the API server, edit it with schema
// completion and diagnostics, save it, and go through the conflict flow
// the product has (Refresh keeps your text and shows the diff; Apply saves
// against the new version). With --big it opens a generated 20 MB YAML file
// instead, for the scroll and typing tests.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/demo/objedit"
	"github.com/Vilsol/klados/spikes/nativeui/editor/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
	etext "github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

const (
	listID   = "objects"
	filterID = "filter"
	editorID = "yaml"
	diffID   = "diff"
	rowH     = 26
	listW    = 420
)

var (
	colBg      = gui.Hex(0x0f172a)
	colFg      = gui.Hex(0xf8fafc)
	colMuted   = gui.Hex(0x94a3b8)
	colSurface = gui.Hex(0x1e293b)
	colSel     = gui.Hex(0x1d4ed8)
	colErr     = gui.Hex(0xf87171)
	colOK      = gui.Hex(0x4ade80)
)

type kindInfo struct{ Title, GVR, Kind string }

var kinds = []kindInfo{
	{"Pods", "core.v1.pods", "Pod"},
	{"Deployments", "apps.v1.deployments", "Deployment"},
	{"ConfigMaps", "core.v1.configmaps", "ConfigMap"},
	{"Secrets", "core.v1.secrets", "Secret"},
}

// App is the window's state.
type App struct {
	eng *core.Engine
	be  objedit.Klados

	kind   int
	tbl    *core.Table
	rows   core.Rows
	filter string
	first  int
	seen   int
	sel    realtime.ObjectKey
	selOK  bool

	obj      *objedit.Object
	watch    realtime.ObjectWatch
	unwatch  func()
	handedRV string
	sess     *editor.Session
	ed       *gogui.Editor
	diff     *gogui.DiffView
	diffMode string // "review" or "conflict"
	msg      string
	msgErr   bool
	schema   string // schema status for the status bar

	big     bool
	openDur time.Duration
	heapMB  float64

	meter *core.FrameMeter
	test  *editorTest
	now   time.Time
	w, h  int
}

func main() {
	spec := flag.String("fake-cluster", "pods=2000,deployments=200,configmaps=200,secrets=100,churn=5", "synthetic cluster spec, as klados --fake-cluster")
	bigMB := flag.Int("big", 0, "open a generated YAML file of this many MB instead of the cluster (scroll and typing tests)")
	file := flag.String("file", "", "open this YAML file instead of the cluster")
	shot := flag.String("screenshot", "", "render one frame with go-gui's CPU renderer into this PNG and exit; no window")
	flag.Parse()

	ctx := logging.Setup()
	app := &App{meter: core.NewFrameMeter()}
	gui.SetTheme(gui.ThemeDark)
	gui.OnPresented = app.presented
	core.Profile()

	w := gui.NewWindow(gui.WindowCfg{
		State:   app,
		Title:   "klados native spike: YAML editor on go-gui",
		Width:   1600,
		Height:  1000,
		OnInit:  func(w *gui.Window) { w.SetView(mainView) },
		OnEvent: onEvent,
		Timings: true,
	})

	switch {
	case *bigMB > 0 || *file != "":
		app.big = true
		var src string
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				log.Fatal(err)
			}
			src = string(b)
		} else {
			src = sample.Pods(*bigMB << 20)
		}
		app.openText(src)
		app.test = newEditorTest()
	default:
		eng, err := core.Start(ctx, *spec)
		if err != nil {
			log.Fatal(err)
		}
		defer eng.Close()
		app.eng = eng
		d := eng.Deps()
		app.be = objedit.Klados{Resources: d.Resource, Schemas: d.Schema, Context: eng.Context}
		app.openKind(w, 0)
		app.openText("# Pick an object on the left.\n")
		app.ed.SetReadOnly(true)
	}
	if *shot != "" {
		if app.tbl != nil {
			waitLive(app.tbl)
			if k, ok := app.tbl.KeyAt(0); ok {
				app.selectObject(w, k)
			}
		}
		if err := soft.RenderToPNG(w, 1, *shot); err != nil {
			log.Fatal(err)
		}
		return
	}
	backend.Run(w)
	app.closeObject()
	os.Exit(0)
}

func waitLive(t *core.Table) {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		r := t.Window(0, 1)
		if t.Live() && r.Total > 0 && !r.Provisional {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// openText puts text in a fresh editor session.
func (a *App) openText(src string) {
	var ms0, ms1 runtime.MemStats
	if a.big {
		runtime.GC()
		runtime.ReadMemStats(&ms0)
	}
	start := time.Now()
	a.sess = editor.NewSession(src)
	a.sess.HL.Ensure(80, 0) // the first screen, as the first frame does
	a.openDur = time.Since(start)
	if a.big {
		runtime.GC()
		runtime.ReadMemStats(&ms1)
		a.heapMB = float64(int64(ms1.HeapInuse)-int64(ms0.HeapInuse)) / (1 << 20)
	}
	a.ed = gogui.New(a.sess, gogui.Options{ID: editorID, OnSave: a.save, OnChange: a.textChanged})
	if a.big {
		fmt.Fprintf(os.Stderr, "EDITOR open %d bytes, %d lines: %.1f ms, %.1f MB heap (text, rope and line states; the source string is shared)\n",
			a.sess.Doc.Text().Len(), a.sess.Doc.Text().Lines(), float64(a.openDur.Microseconds())/1000, a.heapMB)
	}
}

// presented is called by go-gui (patches/0002) after a frame is drawn and
// presented: frame accounting and the scripted test's steps.
func (a *App) presented(w *gui.Window, submit time.Duration) {
	t := w.Timings()
	end := time.Now()
	built := end.Add(-submit)
	a.meter.End(built.Add(-(t.ViewGen + t.LayoutArrange + t.RenderBuild)), built, end)
	if a.test != nil {
		a.test.step(a, w)
	}
}

func onEvent(e *gui.Event, w *gui.Window) {
	if e.Type != gui.EventKeyDown {
		return
	}
	a := gui.State[App](w)
	switch {
	case e.KeyCode == gui.KeyF && e.Modifiers.Has(gui.ModCtrl) && e.Modifiers.Has(gui.ModShift) && a.tbl != nil:
		w.SetFocus(filterID)
		e.IsHandled = true
	case e.KeyCode == gui.KeyEscape && a.diff != nil:
		a.closeDiff(w)
		e.IsHandled = true
	// Demo shortcuts (not in the current editor), so the scripted checks
	// and the owner can drive the flow from the keyboard.
	case a.obj != nil && e.Modifiers.Has(gui.ModCtrl) && e.KeyCode == gui.KeyE && !a.obj.Editing:
		a.startEdit(w)
		e.IsHandled = true
	case a.obj != nil && e.Modifiers.Has(gui.ModCtrl) && e.Modifiers.Has(gui.ModShift) && e.KeyCode == gui.KeyB:
		a.bump(w)
		e.IsHandled = true
	case a.obj != nil && e.Modifiers.Has(gui.ModCtrl) && e.KeyCode == gui.KeyR && a.obj.Conflict != "":
		a.refresh(w)
		e.IsHandled = true
	case a.diff != nil && e.Modifiers.Has(gui.ModCtrl) && (e.KeyCode == gui.KeyEnter || e.KeyCode == gui.KeyS):
		a.save()
		e.IsHandled = true
	case a.obj != nil && a.obj.Editing && e.Modifiers.Has(gui.ModCtrl) && e.Modifiers.Has(gui.ModShift) && e.KeyCode == gui.KeyD:
		a.openDiff("review")
		e.IsHandled = true
	}
}

func mainView(w *gui.Window) gui.View {
	a := gui.State[App](w)
	a.now = time.Now()
	a.w, a.h = w.WindowSize()
	if a.test != nil && a.test.running() {
		w.QueueCommand(func(w *gui.Window) { w.UpdateWindow() })
	}
	a.pollObject(w)
	body := []gui.View{}
	if !a.big {
		body = append(body, a.listView(w))
	}
	body = append(body, a.editorPane(w))
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   colBg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			a.toolbar(),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: body}),
			a.statusBar(),
		},
	})
}

func text(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func mono(s string, c gui.Color) gui.View {
	st := gui.CurrentTheme().TextStyleCodeSmall
	st.Color = c
	st.Size = 11
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func (a *App) toolbar() gui.View {
	lines := a.meter.Stats().Lines()
	r := a.sess.Doc.Text()
	hl := a.sess.HL
	lines = append(lines,
		fmt.Sprintf("%dx%d logical px  %s  %s", a.w, a.h, windowing(), core.GraphicsInfo()),
		fmt.Sprintf("editor: %d lines  %.1f MB  tokenise %.2f ms (%d lines, last edit)  frontier %d  draw %.2f ms  open %.1f ms",
			r.Lines(), float64(r.Len())/(1<<20), float64(hl.LastWork.Microseconds())/1000, hl.LastLines, hl.Frontier(),
			float64(a.ed.LastDraw.Microseconds())/1000, float64(a.openDur.Microseconds())/1000))
	readout := make([]gui.View, len(lines))
	for i, l := range lines {
		readout[i] = mono(l, colMuted)
	}
	left := []gui.View{text("YAML editor", colFg, 15)}
	if !a.big {
		for i, k := range kinds {
			i := i
			v := gui.ButtonGhost
			if i == a.kind {
				v = gui.ButtonPrimary
			}
			left = append(left, gui.Button(gui.ButtonCfg{ID: "kind-" + k.Title, Label: k.Title, Variant: v, OnClick: func(ctx gui.EventCtx) {
				gui.State[App](ctx.Window).openKind(ctx.Window, i)
				ctx.Consume()
			}}))
		}
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PadAll(8),
		Spacing: gui.SpacingMedium,
		VAlign:  gui.VAlignMiddle,
		Content: append(left, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Content: []gui.View{
			gui.Column(gui.ContainerCfg{Sizing: gui.FitFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: readout}),
		}})),
	})
}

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

func (a *App) statusBar() gui.View {
	d := a.sess.Doc
	p := d.Primary()
	line, col := d.Text().Pos(p.Head)
	ln := d.Text().Line(line)
	parts := []string{fmt.Sprintf("Ln %d, Col %d", line+1, etext.DisplayCol(ln, col, d.Tab)+1)}
	if len(d.Selections()) > 1 {
		parts = append(parts, fmt.Sprintf("%d cursors", len(d.Selections())))
	} else if !p.Empty() {
		parts = append(parts, fmt.Sprintf("%d selected", p.To()-p.From()))
	}
	if path := a.sess.HL.KeyPath(p.Head).String(); path != "" && a.sess.HL.Frontier() > line {
		parts = append(parts, path)
	}
	errs, warns := 0, 0
	for _, dg := range a.sess.Diags {
		if dg.Severity == editor.SevError {
			errs++
		} else {
			warns++
		}
	}
	parts = append(parts, fmt.Sprintf("%d errors, %d warnings", errs, warns))
	if a.schema != "" {
		parts = append(parts, a.schema)
	}
	if d.Dirty() {
		parts = append(parts, "modified")
	}
	if a.tbl != nil {
		parts = append(parts, a.tbl.StatusLine(a.rows.Total))
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  24,
		Color:   colSurface,
		Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{text(strings.Join(parts, "  ·  "), colMuted, 12)},
	})
}
