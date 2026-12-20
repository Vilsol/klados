// Command demo is the klados app shell on go-gui (spikes/nativeui/shell):
// the client core over klados' services in process (the fake cluster,
// two more kubeconfig files, one unreachable context), the go-gui shell
// around it, and the other spikes' widgets composed inside: the list as a
// list route's page, the YAML editor and a plugin template tab in the
// detail page, the terminal and log view in the bottom panel.
// SHELLTEST=1 runs the scripted measurements and prints SHELLTEST lines.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/core/podstreams"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
	"github.com/Vilsol/klados/spikes/nativeui/shell/demo/kbackend"
	sg "github.com/Vilsol/klados/spikes/nativeui/shell/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/demo/kconn"
	"github.com/Vilsol/klados/spikes/pluginui/plugins"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// demo holds what the pages share.
type demo struct {
	eng       *core.Engine
	be        kbackend.Backend
	app       *shell.App
	sh        *sg.Shell
	gapp      *gui.App
	hello     *tmpl.Compiled
	shellName string
	meter     *core.FrameMeter
	test      *shellTest
	started   time.Time
	popouts   *popouts
}

func (d *demo) kdeps() kconn.Deps {
	dp := d.eng.Deps()
	return kconn.Deps{App: dp.App, Exec: dp.Exec, Log: dp.Log}
}

func main() {
	started := time.Now()
	spec := flag.String("fake-cluster", "pods=100000,deployments=200,churn=1000", "synthetic cluster spec, as klados --fake-cluster")
	shellName := flag.String("shell", "", "shell for exec into a fake pod (bash, zsh, sh; default bash if found)")
	shot := flag.String("screenshot", "", "render one frame with go-gui's CPU renderer into this PNG and exit; no window")
	open := flag.String("open", "", "route to open at start, e.g. /c/<id>/core.v1.pods (the first context's id is substituted for @)")
	flag.Parse()

	ctx := logging.Setup()
	d := &demo{meter: core.NewFrameMeter(), started: started}
	d.shellName = *shellName
	if d.shellName == "" {
		d.shellName = "sh"
		if _, err := exec.LookPath("bash"); err == nil {
			d.shellName = "bash"
		}
	}
	core.Profile()
	eng, err := core.StartWith(ctx, *spec, core.Options{
		Wrap:        podstreams.Wrap(podstreams.Options{LocalShell: true, LogLines: 20_000, LogRate: 20}),
		Kubeconfigs: kbackend.ExtraContexts,
	})
	if err != nil {
		log.Fatal(err)
	}
	d.eng = eng
	d.be = kbackend.Backend{E: eng}
	if _, ts, err := plugins.LoadPlugin("hello-plugin"); err == nil && len(ts) > 0 {
		d.hello = ts[0]
	} else if err != nil {
		log.Printf("hello-plugin: %v", err)
	}

	var sh *sg.Shell
	app, err := shell.New(d.be, func(fn func()) { sh.Post(fn) }, func() { sh.Redraw() })
	if err != nil {
		log.Fatal(err)
	}
	app.RegisterDefaults()
	d.app = app
	sh = sg.New(app, pages{d})
	d.sh = sh
	d.test = newShellTest(d)
	sh.Readout = d.readout
	gui.OnPresented = d.presented

	d.gapp = gui.NewApp()
	d.popouts = newPopouts(d)
	sh.Extra = d.popouts.count
	sh.OnFrame = func(w *gui.Window) { d.popouts.sync() }
	app.Hooks.PopOutPanel = d.popouts.popOutActive
	app.Hooks.Quit = func() { d.quit() }
	app.Hooks.OpenFile = func() { d.openFile() }
	app.Hooks.SaveFile = func() { d.saveFile() }
	app.Hooks.FocusSearch = func() { d.focusSearch() }

	d.demoCommands()
	cfg := sh.WindowCfg("klados native shell on go-gui")
	init := cfg.OnInit
	cfg.OnInit = func(w *gui.Window) {
		init(w)
		if *open != "" {
			path := strings.ReplaceAll(*open, "@", eng.Context)
			if err := app.NavigatePath(path); err != nil {
				app.Toast(shell.ToastError, "Bad route "+path, err.Error())
			}
		} else {
			app.Start()
		}
	}
	w := gui.NewWindow(cfg)
	sh.Attach(w)
	if *shot != "" {
		cfg.OnInit(w)
		time.Sleep(3 * time.Second)
		if err := soft.RenderToPNG(w, 1, *shot); err != nil {
			log.Fatal(err)
		}
		d.close()
		return
	}
	backend.RunApp(d.gapp, w)
	d.close()
	os.Exit(0)
}

func (d *demo) close() {
	_ = d.be.Flush()
	d.sh.CloseAll()
	d.eng.Close()
}

func (d *demo) quit() {
	w := d.sh.Window()
	d.sh.SaveGeometry(w)
	for _, pw := range d.gapp.Windows() {
		if pw != w {
			pw.Close()
		}
	}
	w.Close()
}

// presented is called by go-gui (patches/0002) after a frame of any
// window is presented; the meter counts the main window's.
func (d *demo) presented(w *gui.Window, submit time.Duration) {
	if w != d.sh.Window() {
		return
	}
	t := w.Timings()
	end := time.Now()
	built := end.Add(-submit)
	d.meter.End(built.Add(-(t.ViewGen + t.LayoutArrange + t.RenderBuild)), built, end)
	d.test.presented(w)
}

func (d *demo) readout() string {
	st := d.meter.Stats()
	lines := st.Lines()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	s := ""
	if len(lines) > 0 {
		s = lines[0]
	}
	return fmt.Sprintf("%s · heap %d MB", s, ms.HeapInuse>>20)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// pages makes the demo's pages for the shell.
type pages struct{ d *demo }

func (p pages) Page(_ *sg.Shell, tabID int, r shell.Route) sg.Page {
	switch r.Kind {
	case shell.RouteList:
		return newListPage(p.d, tabID, r)
	case shell.RouteDetail:
		return newDetailPage(p.d, tabID, r)
	}
	return nil
}

func (p pages) PanelPage(_ *sg.Shell, t shell.PanelTab) sg.Page {
	switch t.Kind {
	case shell.PanelTerminal:
		return newTermPage(p.d, t)
	case shell.PanelLogs:
		return newLogsPage(p.d, t)
	}
	return nil
}
