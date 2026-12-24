package app

import (
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	model "github.com/Vilsol/klados/internal/ui/podshell"
)

const (
	popWidth, popHeight = 960, 600
	// opens is how long a window may take to open; after that its tab is back.
	opens = 5 * time.Second
)

// popped is a tab of the bottom panel in a window of its own. All windows are drawn
// on one goroutine, so it shows what the tab has, as it is: the same lines and the
// same shells. Closing the window puts the tab back; it ends with the tab, and with
// the main window.
type popped struct {
	a        *App
	t        *bottomTab
	w        *gui.Window // nil until it is open
	question *question
	entering bool
}

// windowCommands are those for logs and windows.
func (a *App) windowCommands() []command {
	return []command{
		{id: "pop-out", group: inPanel, title: "Open the logs, the terminal or the YAML of the bottom panel in a window of its own", keys: "Alt+W", when: a.canPopOut, do: a.popOut},
		{id: "windows-back", group: inPanel, title: "Put all windows back into the bottom panel", when: func() bool { return len(a.popped) > 0 }, do: func(*gui.Window) {
			for _, p := range slices.Clone(a.popped) {
				p.leave()
			}
		}},
		{id: "download-log", group: inObject, title: "Download the whole log", when: func() bool { return a.logHere() != nil && a.logHere().HasText() }, do: func(w *gui.Window) { a.saveLogs(w, a.logHere(), true) }},
		{id: "download-shown-log", group: inObject, title: "Save the lines of the log that are shown", when: func() bool { return a.logHere() != nil && a.logHere().HasText() }, do: func(w *gui.Window) { a.saveLogs(w, a.logHere(), false) }},
		{id: "stop-log-downloads", group: inObject, title: "Stop the downloads of logs", when: func() bool { return len(a.saves) > 0 }, do: a.stopSaves},
	}
}

// register has w take the keys that the user has for some commands, for what
// they are in that window.
func (a *App) register(w *gui.Window, can func(*gui.Window) bool, does map[string]func()) {
	for _, s := range a.shortcuts {
		do := does[s.id]
		if do == nil {
			continue
		}
		for _, chord := range s.Chords {
			err := w.RegisterCommand(gui.Command{
				ID: "app:" + s.id + ":" + chord.String(), Label: s.title, Shortcut: keyCode(chord), Global: true,
				CanExecute: can, Execute: func(_ *gui.Event, w *gui.Window) {
					do()
					w.InvalidateLayout()
				},
			})
			if err != nil {
				panic(err) // Resolve gave two commands one key
			}
		}
	}
}

// redraw is for what several windows show.
func (a *App) redraw() {
	a.w.InvalidateLayout()
	for _, p := range a.popped {
		p.redraw()
	}
}

func (p *popped) redraw() {
	if p.w != nil {
		p.w.InvalidateLayout()
	}
}

// allBelow are the tabs of the bottom panel with those in windows.
func (a *App) allBelow() []*bottomTab {
	tabs := slices.Clone(a.bottom.Tabs())
	for _, p := range a.popped {
		tabs = append(tabs, p.t)
	}
	return tabs
}

// windowOf is the window that a tab is in, nil for none, and windowWith the one with
// the shells of a pod.
func (a *App) windowOf(t tab) *popped {
	if i := slices.IndexFunc(a.popped, func(p *popped) bool { return p.t.tab == t }); i >= 0 {
		return a.popped[i]
	}
	return nil
}

func (a *App) windowWith(pod realtime.ObjectRef) *popped {
	if i := slices.IndexFunc(a.popped, func(p *popped) bool { return p.t.what == "Terminal" && p.t.ref == pod }); i >= 0 {
		return a.popped[i]
	}
	return nil
}

func (a *App) canPopOut() bool { return a.popsBelow() || a.canGoToBottom() }

// popsBelow says whether what the bottom panel shows can have a window of its own.
func (a *App) popsBelow() bool {
	switch a.belowTab().(type) {
	case *podlogs.View, *podshell.Tab, *yamlview.View:
		return true
	}
	return false
}

// popOut moves the tab of the bottom panel, or the logs or the shells on the page
// when the keyboard is not in the panel, into a window of its own.
func (a *App) popOut(w *gui.Window) {
	if a.canGoToBottom() && !(a.inBottom() && a.popsBelow()) {
		a.toBottom(w)
	}
	t := a.bottom.On()
	p := &popped{a: a, t: t, entering: true}
	a.popped = append(a.popped, p)
	a.takeOut(w, t, false)
	w.App().OpenWindow(gui.WindowCfg{
		Title: t.what + " of " + t.ref.Name + ", " + a.clusterOf(t) + ". " + a.title, WMClass: ID, Width: popWidth, Height: popHeight, MinWidth: minWidth, MinHeight: minHeight,
		OnInit: p.init, OnEvent: p.onEvent, OnCloseRequest: func(*gui.Window) { p.leave() },
	})
	time.AfterFunc(opens, func() {
		w.QueueCommand(func(*gui.Window) {
			if p.w == nil && slices.Contains(a.popped, p) {
				p.leave()
				a.tell(a.w, "error", "The window did not open", "")
			}
		})
	})
}

func (p *popped) init(w *gui.Window) {
	if !slices.Contains(p.a.popped, p) {
		w.Close() // too late
		return
	}
	p.w = w
	w.SetTheme(p.a.w.Theme())
	p.a.register(w, func(w *gui.Window) bool { return p.question == nil && !p.grabs(w) }, map[string]func(){
		"format-yaml": func() {
			if v, ok := p.t.tab.(*yamlview.View); ok && v.Edited() != nil {
				v.Edited().Format(w)
			}
		},
		"to-bottom": p.leave, "close-bottom-tab": func() { p.close() }, "quit": func() { p.a.quit(p.a.w) },
	})
	w.SetView(p.view)
}

func (p *popped) grabs(w *gui.Window) bool {
	t, ok := p.t.tab.(*podshell.Tab)
	return ok && t.Grabs(w)
}

// dressWindows has the other windows in the colours of the main one.
func (a *App) dressWindows() {
	for _, p := range a.popped {
		if p.w != nil && p.w.Theme().Name != a.w.Theme().Name {
			p.w.SetTheme(a.w.Theme())
			p.w.InvalidateLayout()
		}
	}
}

// drop closes the window without its tab.
func (p *popped) drop() bool {
	a := p.a
	i := slices.Index(a.popped, p)
	if i < 0 {
		return false
	}
	a.popped = slices.Delete(a.popped, i, i+1)
	if p.w != nil {
		p.w.Close()
	}
	a.redraw()
	return true
}

// leave puts the tab back into the bottom panel, with the keyboard.
func (p *popped) leave() {
	if p.drop() {
		p.a.goBelow(p.a.w, p.t)
	}
}

// close ends the tab, unless the user wants to keep what runs in it.
func (p *popped) close() {
	if p.t.loses() == "" {
		p.drop()
		p.t.end()
		return
	}
	p.asks(p.a.toClose(p.t, func(lose bool) {
		if lose {
			p.drop()
			p.t.end()
		} else {
			p.entering = true
		}
	}))
}

func (p *popped) asks(q *question) {
	p.question = q
	q.open(p.w, func(w *gui.Window) gui.View {
		if p.question == nil {
			return box(gui.FitFit, look.Current().Surface)
		}
		return p.question.view(w, p.answer)
	})
}

func (p *popped) answer(w *gui.Window, lose bool) {
	q := p.question
	p.question = nil
	w.DialogDismiss()
	q.done(lose)
	w.InvalidateLayout()
}

func (p *popped) onEvent(e *gui.Event, w *gui.Window) {
	if e.IsHandled || e.Type != gui.EventKeyDown {
		return
	}
	escape := e.KeyCode == gui.KeyEscape && e.Modifiers == 0
	switch {
	case p.question != nil && escape:
		p.answer(w, false)
		e.IsHandled = true
	case p.question != nil || p.grabs(w):
	case escape:
		e.IsHandled = p.t.tab.Escape(w)
	default:
		e.IsHandled = p.t.tab.Shortcut(e, w)
	}
}

func (p *popped) view(w *gui.Window) gui.View {
	a, c := p.a, look.Current()
	a.term.shells.HideIn(w)
	if q := p.question; q != nil && q.settled() {
		w.QueueCommand(func(w *gui.Window) {
			if p.question == q {
				p.answer(w, true)
			}
		})
	}
	if t := p.t.tab; p.question == nil && (p.entering || w.FocusID() == "") && t.HasText() {
		p.entering = false
		w.QueueCommand(t.Focus)
	}
	width, _ := w.WindowSize()
	writes, tone := a.sh.AllowsWrites(), list.Warn
	hint := "Alt+J: back into the bottom panel  ·  Ctrl+W: close"
	if writes {
		tone = list.Bad
	} else {
		hint = "Read-only: nothing here changes a cluster  ·  " + hint
	}
	if p.grabs(w) {
		hint = "Ctrl+Shift+M gives klados its keys  ·  " + hint
	}
	says := append([]gui.View{look.Small(hint, c.Muted)}, a.savesLink(c)...)
	if said := a.sh.Said(); said != "" {
		says[0] = look.Strong(said, c.Fg, 12)
	}
	mark := Mark(writes)
	name := look.CutMiddle(w, a.nameOf(p.t), 13, true, max(float32(width)-330, 60))
	head := gui.Row(gui.ContainerCfg{
		ID: "pop:bar", Sizing: gui.FillFixed, Height: look.Room(headerHeight), Color: c.Surface, Padding: gui.NewPadding(0, 12, 0, 12), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder,
		Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleToolbar, A11YCfg: gui.A11YCfg{A11YLabel: "Header"}, Content: []gui.View{
			look.Icon(p.t.icon, c.Muted, 13), look.Strong(name, c.Fg, 13), look.Gap(),
			look.Button{ID: "pop:back", Icon: gui.IconArrowDown, Label: "Put back", Says: "Put it back into the bottom panel", Do: func(*gui.Window) { p.leave() }}.View(c),
			look.Badge(mark, c.Tones[tone]),
		},
	})
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		Content: []gui.View{head, look.Rule(c), a.tabView(w, p.t.tab, float32(width)), look.Rule(c), gui.Row(gui.ContainerCfg{
			ID: "pop:status", Sizing: gui.FillFixed, Height: statusHeight, Color: c.Surface, Padding: gui.NewPadding(0, 12, 0, 12), Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
			VAlign: gui.VAlignMiddle, Clip: true, Content: says,
		})},
	})
}

// logHere is the log that commands are about: that of the bottom panel if the
// keyboard is there, or of the page.
func (a *App) logHere() *podlogs.View {
	if v, ok := a.belowTab().(*podlogs.View); ok && (a.inBottom() || !a.logsShown()) {
		return v
	}
	if a.logsShown() {
		v, _ := a.tab().(*podlogs.View)
		return v
	}
	return nil
}

// losesShells is what ends with klados, "" for nothing.
func (a *App) losesShells() string {
	switch n := a.term.shells.Model.Open(); n {
	case 0:
		return ""
	case 1:
		x := a.term.shells.Model.All()
		at := slices.IndexFunc(x, func(x *model.Session) bool { return !x.Ended() })
		return "A shell still runs: " + strings.TrimSuffix(x[at].Title()+" in "+x[at].Where(), " in ") + ". It ends with klados, and so does what runs in it."
	default:
		return counted(n, "shell") + " still run. They end with klados, and so does what runs in them."
	}
}
