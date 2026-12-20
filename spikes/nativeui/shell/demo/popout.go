package main

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// popouts shows panel tabs in their own OS windows (the app's pop-out
// panels): go-gui's App opens a second window in the same process, both
// draw from the same client state, and each closes on its own.
type popouts struct {
	d    *demo
	wins map[int]*gui.Window // panel tab id
}

func newPopouts(d *demo) *popouts { return &popouts{d: d, wins: map[int]*gui.Window{}} }

func (p *popouts) count() int { return len(p.wins) }

func (p *popouts) popOutActive() {
	if t, ok := p.d.app.ActivePanelTab(); ok && !t.PoppedOut {
		p.open(t)
	}
}

func (p *popouts) open(t shell.PanelTab) {
	d := p.d
	page := d.sh.PanelPageOf(t.ID)
	if page == nil {
		return
	}
	id := t.ID
	d.app.SetPoppedOut(id, true)
	d.gapp.OpenWindow(gui.WindowCfg{
		Title:   "klados: " + t.Title(),
		Width:   1100,
		Height:  650,
		BgColor: d.sh.C.Bg,
		OnInit: func(w *gui.Window) {
			p.wins[id] = w
			w.SetView(func(w *gui.Window) gui.View {
				return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Color: d.sh.C.Bg, Padding: gui.PaddingNone, Content: []gui.View{page.View(w)}})
			})
		},
		OnCloseRequest: func(w *gui.Window) {
			delete(p.wins, id)
			d.app.SetPoppedOut(id, false)
			w.Close()
		},
	})
}

// sync closes pop-outs whose tab was brought back or closed; the main
// window's frame calls it.
func (p *popouts) sync() {
	live := map[int]bool{}
	for _, t := range p.d.app.Panel.Tabs {
		if t.PoppedOut {
			live[t.ID] = true
		}
	}
	for id, w := range p.wins {
		if !live[id] {
			delete(p.wins, id)
			w.Close()
		}
	}
}
