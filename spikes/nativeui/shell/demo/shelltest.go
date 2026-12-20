package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// shellTest runs the scripted measurements (SHELLTEST=1): cold start,
// memory, then scenarios that each change the shell every presented frame
// and print one SHELLTEST line. SHELLTEST_FRAMES scales the frame counts
// (default 1.0); SHELLTEST_KEEP=1 leaves the window open afterwards.
type shellTest struct {
	d       *demo
	on      bool
	scale   float64
	phase   int
	frame   int
	waitTil time.Time
	firstAt time.Time
	idleRSS int64
	listRSS int64
	scen    []scenario
	cur     int
	tabs    struct{ pods, podDetail, depDetail, settings int }
	panel   struct{ term, logs int }
}

type scenario struct {
	name   string
	frames int
	setup  func(w *gui.Window)
	step   func(w *gui.Window, i int)
}

func newShellTest(d *demo) *shellTest {
	t := &shellTest{d: d, on: os.Getenv("SHELLTEST") == "1", scale: 1}
	if v, err := strconv.ParseFloat(os.Getenv("SHELLTEST_FRAMES"), 64); err == nil && v > 0 {
		t.scale = v
	}
	return t
}

func (t *shellTest) n(frames int) int { return max(int(float64(frames)*t.scale), 10) }

// listFirst is unused by the scenarios (the list keeps its own scroll).
func (t *shellTest) listFirst(*listPage) int { return -1 }

func rssMB() int64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return -1
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64)
			return kb / 1024
		}
	}
	return -1
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64)
}

func (t *shellTest) printf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "SHELLTEST "+format+"\n", args...)
}

// presented runs on the UI thread after each presented frame of the main
// window.
func (t *shellTest) presented(w *gui.Window) {
	if !t.on {
		return
	}
	d := t.d
	a := d.app
	now := time.Now()
	if t.firstAt.IsZero() {
		t.firstAt = now
		t.printf("start first_frame_ms=%d", now.Sub(d.started).Milliseconds())
		t.waitTil = now.Add(3 * time.Second)
	}
	redraw := func() { w.QueueCommand(func(w *gui.Window) { w.UpdateWindow() }) }
	switch t.phase {
	case 0: // idle at home, then the pod list
		if now.Before(t.waitTil) {
			redraw()
			return
		}
		t.idleRSS = rssMB()
		t.phase++
		t.waitTil = now
		a.Navigate(shell.Route{Kind: shell.RouteList, Context: d.eng.Context, GVR: "core.v1.pods"})
		t.tabs.pods = a.ActiveTab
	case 1: // until the list shows live rows
		if lp, ok := d.sh.ActivePage().(*listPage); ok && lp.rows.Total > 0 && lp.tbl.Live() {
			t.printf("start first_rows_ms=%d list_rows=%d (from the list's opening: %d ms)", now.Sub(d.started).Milliseconds(), lp.rows.Total, now.Sub(t.waitTil).Milliseconds())
			t.phase++
			t.waitTil = now.Add(3 * time.Second)
		}
		redraw()
	case 2: // settle, then RSS with the list, then open everything
		if now.Before(t.waitTil) {
			redraw()
			return
		}
		t.listRSS = rssMB()
		t.printf("memory rss_idle_mb=%d rss_100k_list_mb=%d", t.idleRSS, t.listRSS)
		t.openAll(w)
		t.phase++
		t.waitTil = now.Add(4 * time.Second)
	case 3:
		if now.Before(t.waitTil) {
			redraw()
			return
		}
		t.scen = t.scenarios()
		t.phase++
		t.cur, t.frame = 0, 0
		t.scen[0].setup(w)
		d.meter.Record(true)
	case 4:
		s := t.scen[t.cur]
		if t.frame < s.frames {
			s.step(w, t.frame)
			t.frame++
			redraw()
			return
		}
		d.meter.Record(false)
		st := d.meter.History()
		t.printf("%s frames=%d build_avg=%s build_p95=%s build_max=%s submit_avg=%s submit_max=%s interval_avg=%s interval_p95=%s interval_max=%s dropped=%d alloc_per_frame_kb=%d rss_mb=%d",
			s.name, st.Frames, ms(st.BuildAvg), ms(st.BuildP95), ms(st.BuildMax), ms(st.SubmitAvg), ms(st.SubmitMax),
			ms(st.IntervalAvg), ms(st.IntervalP95), ms(st.IntervalMax), st.Dropped, st.AllocAvg/1024, rssMB())
		t.cur++
		if t.cur >= len(t.scen) {
			t.phase++
			t.printf("done rss_end_mb=%d", rssMB())
			if os.Getenv("SHELLTEST_KEEP") != "1" {
				w.QueueCommand(func(*gui.Window) { d.quit() })
			}
			return
		}
		t.frame = 0
		t.scen[t.cur].setup(w)
		d.meter.Record(true)
		redraw()
	}
}

// openAll opens the tabs and panel tabs the scenarios switch between:
// the pod list, a pod's YAML in the editor, a Deployment's plugin tab,
// settings; a shell and the logs in the panel.
func (t *shellTest) openAll(w *gui.Window) {
	d := t.d
	a := d.app
	ctx := d.eng.Context
	pod := d.eng.Cluster.Name("core.v1.pods", 0)
	ns := d.eng.Cluster.Namespace("core.v1.pods", 0)
	dep := d.eng.Cluster.Name("apps.v1.deployments", 0)
	dns := d.eng.Cluster.Namespace("apps.v1.deployments", 0)
	podR := shell.Route{Kind: shell.RouteDetail, Context: ctx, GVR: "core.v1.pods", Namespace: ns, Name: pod}
	depR := shell.Route{Kind: shell.RouteDetail, Context: ctx, GVR: "apps.v1.deployments", Namespace: dns, Name: dep}
	d.initialTab[podR.Path()] = "yaml"
	d.initialTab[depR.Path()] = "plugin"
	a.OpenTab(podR)
	t.tabs.podDetail = a.ActiveTab
	a.OpenTab(depR)
	t.tabs.depDetail = a.ActiveTab
	a.OpenTab(shell.Route{Kind: shell.RouteSettings})
	t.tabs.settings = a.ActiveTab
	t.panel.logs = a.OpenPanelTab(shell.PanelTab{Kind: shell.PanelLogs, Context: ctx, GVR: "core.v1.pods", Namespace: ns, Name: pod})
	t.panel.term = a.OpenPanelTab(shell.PanelTab{Kind: shell.PanelTerminal, Context: ctx, GVR: "core.v1.pods", Namespace: ns, Name: pod, Container: "app"})
}

func (t *shellTest) scenarios() []scenario {
	d := t.d
	a := d.app
	ctx := d.eng.Context
	nop := func(*gui.Window) {}
	routes := []shell.Route{
		{Kind: shell.RouteList, Context: ctx, GVR: "core.v1.pods"},
		{Kind: shell.RouteList, Context: ctx, GVR: "apps.v1.deployments"},
		{Kind: shell.RouteCluster, Context: ctx},
		{Kind: shell.RouteSettings},
		{Kind: shell.RouteHome},
	}
	tabs := []int{t.tabs.pods, t.tabs.podDetail, t.tabs.depDetail, t.tabs.settings}
	return []scenario{
		{name: "idle-redraw", frames: t.n(300), setup: func(*gui.Window) { a.ActivateTab(t.tabs.pods) }, step: func(*gui.Window, int) {}},
		{name: "tabs", frames: t.n(400), setup: nop, step: func(_ *gui.Window, i int) { a.ActivateTab(tabs[i%len(tabs)]) }},
		{name: "routes", frames: t.n(250), setup: func(*gui.Window) { a.ActivateTab(t.tabs.settings) }, step: func(_ *gui.Window, i int) {
			a.Navigate(routes[i%len(routes)])
		}},
		{name: "palette", frames: t.n(300), setup: func(*gui.Window) { a.ActivateTab(t.tabs.pods) }, step: func(_ *gui.Window, i int) {
			if a.Palette.Open {
				a.ClosePalette()
			} else {
				a.OpenPalette()
				a.SetPaletteQuery([]string{"po", "dep", "sw", "set"}[i%4])
			}
		}},
		{name: "dialog", frames: t.n(300), setup: nop, step: func(w *gui.Window, i int) {
			if w.DialogIsVisible() {
				w.DialogDismiss()
				a.ResolveConfirm(false, "")
			} else {
				a.AskConfirm(shell.Confirm{Title: "Delete namespace team-a", Body: "Measured: opening and closing a dialog every frame.", Typed: "team-a"})
			}
		}},
		{name: "splitters", frames: t.n(400), setup: func(*gui.Window) { a.Panel.Collapsed = false }, step: func(_ *gui.Window, i int) {
			ph := i % 100
			if ph >= 50 {
				ph = 100 - ph
			}
			a.SetSidebarWidth(shell.SidebarMin + ph*6)
			a.SetPanelHeight(shell.PanelMin + ph*8)
		}},
		{name: "resize", frames: t.n(240), setup: nop, step: func(w *gui.Window, i int) {
			if i%4 == 0 {
				if (i/4)%2 == 0 {
					w.SetWindowSize(1300, 850)
				} else {
					w.SetWindowSize(1600, 1000)
				}
			}
		}},
		{name: "heavy", frames: t.n(600), setup: func(w *gui.Window) {
			// All four heavy widgets alive: the 100k pod list drawn, the
			// shell below it flooded with output, the logs popped out
			// into a second window and following, the editor and the
			// plugin tab open in other tabs.
			a.ActivateTab(t.tabs.pods)
			a.Panel.Collapsed = false
			a.SetPanelHeight(320)
			for i, pt := range a.Panel.Tabs {
				if pt.ID == t.panel.logs {
					a.Panel.Active = i
				}
			}
			w.QueueCommand(func(w *gui.Window) {
				if pt, ok := a.ActivePanelTab(); ok && pt.ID == t.panel.logs {
					d.popouts.open(pt)
				}
				for i, pt := range a.Panel.Tabs {
					if pt.ID == t.panel.term {
						a.Panel.Active = i
					}
				}
				if tp, ok := d.sh.PanelPageOf(t.panel.term).(*termPage); ok && tp.exec != nil {
					tp.exec.Write([]byte("for i in $(seq 1 400000); do echo \"line $i $RANDOM $RANDOM\"; done\n"))
				}
			})
		}, step: func(w *gui.Window, i int) {
			if i%30 == 0 {
				w.ScrollToIndex(fmt.Sprintf("list:%d", a.Tabs[t.tabs.pods].ID), (i*97)%90000)
			}
		}},
	}
}
