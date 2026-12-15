// Command demo is the native terminal and log view on go-gui wired to
// klados in process: a shell in a fake pod through klados' exec path
// (internal/exec's Manager, client-go's SPDY executor, the fake cluster's
// exec endpoint, which runs a local shell in a PTY with a throwaway HOME),
// and the pod's logs through klados' log path (internal/logs' Streamer).
// SPIKE_TERM_TEST=1 runs the scripted measurements and prints TERMTEST
// lines.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/core/podstreams"
	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/demo/kconn"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/logview"
)

const (
	termID = "term"
	logsID = "logs"
)

var (
	colBg      = gui.Hex(0x0f172a)
	colFg      = gui.Hex(0xf8fafc)
	colMuted   = gui.Hex(0x94a3b8)
	colSurface = gui.Hex(0x1e293b)
)

// App is the window's state.
type App struct {
	eng  *core.Engine
	deps kconn.Deps
	ns   string
	pod  string

	tab   int // 0 terminal, 1 logs
	term  *terminal.Terminal
	tw    *gogui.Terminal
	exec  *kconn.Exec
	ended atomic.Bool
	shell string

	store *logview.Store
	lv    *gogui.LogView
	logs  *kconn.Logs

	logsStart  time.Time
	logsTarget int          // lines that make the history complete
	logsLoaded atomic.Int64 // nanoseconds until it was

	meter *core.FrameMeter
	test  *termTest
	w, h  int
	msg   string
}

func main() {
	spec := flag.String("fake-cluster", "pods=20,deployments=2,churn=0", "synthetic cluster spec, as klados --fake-cluster")
	shell := flag.String("shell", "", "shell to exec into the fake pod (bash, zsh or sh; default: bash if found)")
	builtin := flag.Bool("no-local-shell", false, "do not run a local shell for exec; the pod offers only the built-in klados-echo and klados-stream")
	logLines := flag.Int("log-lines", 200_000, "lines of log history per container in the fake cluster")
	logRate := flag.Int("log-rate", 20, "lines per second a followed log adds")
	tab := flag.String("tab", "terminal", "tab to open: terminal or logs")
	shot := flag.String("screenshot", "", "render one frame with go-gui's CPU renderer into this PNG and exit; no window")
	flag.Parse()

	ctx := logging.Setup()
	app := &App{meter: core.NewFrameMeter(), test: newTermTest()}
	if app.test.on {
		if v := os.Getenv("SPIKE_TERM_LOG_LINES"); v != "" {
			fmt.Sscan(v, logLines)
		} else {
			*logLines = 500_000 // two containers: a million lines
		}
	}
	if *tab == "logs" {
		app.tab = 1
	}
	app.shell = *shell
	if app.shell == "" {
		app.shell = "sh"
		if _, err := exec.LookPath("bash"); err == nil {
			app.shell = "bash"
		}
	}
	if *builtin {
		app.shell = "klados-echo"
	}
	gui.SetTheme(gui.ThemeDark)
	gui.OnPresented = app.presented
	core.Profile()

	eng, err := core.StartWith(ctx, *spec, core.Options{Wrap: podstreams.Wrap(podstreams.Options{
		LocalShell: !*builtin, LogLines: *logLines, LogRate: *logRate,
	})})
	if err != nil {
		log.Fatal(err)
	}
	app.eng = eng
	d := eng.Deps()
	app.deps = kconn.Deps{App: d.App, Exec: d.Exec, Log: d.Log}
	app.ns = eng.Cluster.Namespace(synthetic.GVRPods, 0)
	app.pod = eng.Cluster.Name(synthetic.GVRPods, 0)

	w := gui.NewWindow(gui.WindowCfg{
		State:   app,
		Title:   "klados native spike: terminal on go-gui",
		Width:   1600,
		Height:  1000,
		OnInit:  func(w *gui.Window) { w.SetView(mainView); w.SetFocus(app.focusID()) },
		OnEvent: onEvent,
		Timings: true,
	})
	// Every 97th app line is a three-line stack trace (podstreams).
	app.logsTarget = 2**logLines + 2*((*logLines+96)/97)
	app.openTerminal(w)
	app.openLogs()
	if *shot != "" {
		time.Sleep(2 * time.Second)
		if err := soft.RenderToPNG(w, 1, *shot); err != nil {
			log.Fatal(err)
		}
		return
	}
	backend.Run(w)
	app.close()
	os.Exit(0)
}

func (a *App) focusID() string {
	if a.tab == 1 {
		return logsID
	}
	return termID
}

func (a *App) openTerminal(w *gui.Window) {
	a.term = terminal.New(terminal.Options{Cols: 120, Rows: 40, Reply: func(b []byte) {
		if a.exec != nil {
			a.exec.Write(b)
		}
	}})
	a.tw = gogui.New(a.term, gogui.Options{
		ID:          termID,
		CursorBlink: true,
		Input:       func(b []byte) { a.exec.Write(b) },
		OnResize: func(cols, rows int) {
			if a.exec != nil {
				a.exec.Resize(cols, rows)
			}
		},
		OnOpenLink: func(uri string) { a.msg = "link: " + uri },
	})
	ex, err := kconn.OpenExec(a.deps, a.eng.Context, a.ns, a.pod, "app", a.shell, func(b []byte) {
		a.term.Write(b)
		a.tw.Wake()
	}, func() {
		a.ended.Store(true)
		a.term.WriteString("\r\n\x1b[2m[session ended]\x1b[0m\r\n")
		a.tw.Wake()
	})
	if err != nil {
		a.term.WriteString("exec failed: " + err.Error() + "\r\n")
		return
	}
	a.exec = ex
	cols, rows := a.term.Size()
	ex.Resize(cols, rows)
}

func (a *App) openLogs() {
	a.store = logview.NewStore(2_000_000, true)
	a.lv = gogui.NewLogView(logview.NewView(a.store), logsID, 13)
	a.logsStart = time.Now()
	l, err := kconn.OpenLogs(a.deps, a.eng.Context, a.ns, a.pod, logs.LogOptions{Follow: true, Timestamps: true}, func(b []byte) {
		a.store.Append(b)
		if a.logsLoaded.Load() == 0 && a.logsTarget > 0 && a.store.Len() >= a.logsTarget {
			a.logsLoaded.Store(int64(time.Since(a.logsStart)))
		}
		a.lv.Wake()
	}, func() { a.store.Flush(); a.lv.Wake() })
	if err != nil {
		a.msg = "logs: " + err.Error()
		return
	}
	a.logs = l
}

func (a *App) close() {
	if a.exec != nil {
		a.exec.Close()
	}
	if a.logs != nil {
		a.logs.Close()
	}
	a.eng.Close()
}

// presented is called by go-gui (patches/0002) after a frame is presented.
func (a *App) presented(w *gui.Window, submit time.Duration) {
	t := w.Timings()
	end := time.Now()
	built := end.Add(-submit)
	a.meter.End(built.Add(-(t.ViewGen + t.LayoutArrange + t.RenderBuild)), built, end)
	if a.test.on {
		a.test.step(a, w)
	}
}

func onEvent(e *gui.Event, w *gui.Window) {
	if e.Type != gui.EventKeyDown {
		return
	}
	a := gui.State[App](w)
	// Ctrl+PageUp/PageDown switch tabs (the terminal sends other keys to
	// the program).
	if e.Modifiers.Has(gui.ModCtrl) && (e.KeyCode == gui.KeyPageUp || e.KeyCode == gui.KeyPageDown) {
		a.setTab(w, 1-a.tab)
		e.IsHandled = true
	}
}

func (a *App) setTab(w *gui.Window, tab int) {
	a.tab = tab
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(a.focusID()) })
	w.UpdateWindow()
}

func mainView(w *gui.Window) gui.View {
	a := gui.State[App](w)
	a.w, a.h = w.WindowSize()
	if a.test.running() {
		w.QueueCommand(func(w *gui.Window) { w.UpdateWindow() })
	}
	var body gui.View
	if a.tab == 0 {
		body = a.tw.View(w)
	} else {
		body = a.lv.View(w)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   colBg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{a.toolbar(), body, a.statusBar()},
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
	cols, rows := a.term.Size()
	a.term.Lock()
	sbLines, sbBytes, in := a.term.ScrollbackLines(), a.term.ScrollbackBytes(), a.term.Bytes
	a.term.Unlock()
	lines = append(lines,
		fmt.Sprintf("%dx%d logical px  %s  %s", a.w, a.h, windowing(), core.GraphicsInfo()),
		fmt.Sprintf("terminal %dx%d  %.1f MB in  scrollback %d lines %.1f MB  bands %d  band draw %.2f ms  logs %d lines  log draw %.2f ms",
			cols, rows, float64(in)/(1<<20), sbLines, float64(sbBytes)/(1<<20), a.tw.LastBands,
			float64(a.tw.LastDraw.Microseconds())/1000, a.store.Len(), float64(a.lv.LastDraw.Microseconds())/1000))
	readout := make([]gui.View, len(lines))
	for i, l := range lines {
		readout[i] = mono(l, colMuted)
	}
	tabs := []gui.View{text("Terminal", colFg, 15)}
	for i, label := range []string{"Shell: " + a.pod + "/app (" + a.shell + ")", "Logs: " + a.pod + " (all containers)"} {
		i := i
		v := gui.ButtonGhost
		if i == a.tab {
			v = gui.ButtonPrimary
		}
		tabs = append(tabs, gui.Button(gui.ButtonCfg{ID: fmt.Sprint("tab-", i), Label: label, Variant: v, OnClick: func(ctx gui.EventCtx) {
			gui.State[App](ctx.Window).setTab(ctx.Window, i)
			ctx.Consume()
		}}))
	}
	// Today's panel: −/+ font size shared by terminal and logs, Clear.
	button := func(id, label string, fn func()) gui.View {
		return gui.Button(gui.ButtonCfg{ID: id, Label: label, Variant: gui.ButtonGhost, OnClick: func(ctx gui.EventCtx) {
			fn()
			ctx.Consume()
		}})
	}
	font := func(d float32) func() {
		return func() {
			size := min(max(a.tw.FontSize()+d, 8), 24)
			a.tw.SetFontSize(size)
			a.lv.SetFontSize(size)
		}
	}
	tabs = append(tabs, button("font-down", "A−", font(-1)), button("font-up", "A+", font(1)))
	if a.tab == 0 {
		tabs = append(tabs, button("clear", "Clear", func() { a.term.Clear(); a.tw.Wake() }))
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PadAll(8),
		Spacing: gui.SpacingMedium,
		VAlign:  gui.VAlignMiddle,
		Content: append(tabs, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Content: []gui.View{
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
	parts := []string{"fake cluster: " + a.ns + "/" + a.pod}
	if a.tab == 0 {
		a.term.Lock()
		title := a.term.Title()
		a.term.Unlock()
		if title != "" {
			parts = append(parts, "title: "+title)
		}
		if a.exec != nil {
			parts = append(parts, fmt.Sprintf("exec via internal/exec: %.1f MB received", float64(a.exec.Received.Load())/(1<<20)))
		}
		if a.ended.Load() {
			parts = append(parts, "session ended")
		}
		parts = append(parts, "Ctrl+Shift+C/V copy/paste · Ctrl+Shift+F find · Shift+PgUp/PgDn scroll · Ctrl+PgUp/PgDn tabs")
	} else {
		parts = append(parts, "logs via internal/logs (follow, timestamps)")
		if a.logs != nil && a.logs.EOF.Load() {
			parts = append(parts, "end of stream")
		}
		if a.logs != nil {
			if e, ok := a.logs.Err.Load().(string); ok {
				parts = append(parts, "error: "+e)
			}
		}
		parts = append(parts, "Ctrl+F search · Ctrl+L filter · End follow · W wrap · T time · H levels · Ctrl+PgUp/PgDn tabs")
	}
	if a.msg != "" {
		parts = append(parts, a.msg)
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
