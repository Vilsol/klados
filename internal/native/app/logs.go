package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
)

// podsGVR is the kind that has logs and shells.
const podsGVR = "core.v1.pods"

// logsTab is the tab beside the YAML of a pod.
type logsTab struct {
	// on: the user looks at logs, whatever pod they go to.
	on    bool
	view  *podlogs.View // of the pod on screen, once it was shown
	shown podlogs.Shown
}

// tab is what an open object shows below its name.
type tab interface {
	// HasText says whether there is something to give the keyboard to, and
	// FocusID what that is.
	HasText() bool
	FocusID() string
	Focus(*gui.Window)
	Types(*gui.Window) bool
	Escape(*gui.Window) bool
	Shortcut(*gui.Event, *gui.Window) bool
	View(*gui.Window) gui.View
}

// hasLogs says whether the open object has any.
func (a *App) hasLogs() bool { return a.sh.Object() != nil && a.sh.Object().ID.GVR == podsGVR }

// logsShown says whether they are on screen, and not its YAML.
func (a *App) logsShown() bool {
	return a.logs.on && !a.terminalShown() && a.logs.view != nil && a.hasLogs()
}

// tab is the one that is shown of the open object, of which there is one.
func (a *App) tab() tab {
	if a.terminalShown() {
		return a.term.view
	}
	if a.logsShown() {
		return a.logs.view
	}
	return a.yaml
}

// openLogs reads the logs that are to be shown.
func (a *App) openLogs(w *gui.Window) {
	if !a.logs.on || a.logs.view != nil || a.yaml == nil || !a.hasLogs() {
		return
	}
	o := a.sh.Object()
	a.logs.view = podlogs.Open(o.Ctx, w, a.b, o.Ref, podlogs.Options{ID: logsID, Shown: &a.logs.shown, Changed: func() {
		if !a.logsShown() {
			return
		}
		if v := a.logs.view; v.HasText() && w.FocusID() == objectPane {
			v.Focus(w) // the pane had the keyboard until there was a log
		}
		w.InvalidateLayout()
	}})
}

// showLogs shows the logs of the open pod, or its YAML.
func (a *App) showLogs(w *gui.Window, on bool) {
	if on == a.logsShown() && !a.terminalShown() {
		return
	}
	a.logs.on, a.term.on = on, false
	a.openLogs(w)
	if t := a.tab(); t.HasText() {
		t.Focus(w)
	} else {
		w.SetFocus(objectPane)
	}
	w.InvalidateLayout()
}

// tabs is the bar to choose one, if the open object has more than its YAML.
func (a *App) tabs(c *look.Colors) []gui.View {
	if !a.hasLogs() {
		return nil
	}
	item := func(id, label string, on bool, show func(*gui.Window)) gui.View {
		line, ink := c.Bg, c.Muted
		state := gui.AccessStateNone
		if on {
			line, ink, state = c.Accent, c.Fg, gui.AccessStateSelected
		}
		clear := c.Bg.WithOpacity(0)
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FitFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{
				gui.Button(gui.ButtonCfg{
					ID: "object:tab-" + id, Padding: gui.NewPadding(4, 12, 4, 12), SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(3), A11YRole: gui.AccessRoleTabItem, A11YState: state,
					Colors:  gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
					A11YCfg: gui.A11YCfg{A11YLabel: label}, Content: []gui.View{look.Small(label, ink)},
					OnClick: func(ctx gui.EventCtx) {
						show(ctx.Window)
						ctx.Consume()
					},
				}),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 2, Color: line, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0)}),
			},
		})
	}
	return []gui.View{gui.Row(gui.ContainerCfg{
		ID: "object:tabs", Sizing: gui.FillFit, Padding: gui.NewPadding(0, 8, 0, 4), Spacing: gui.SpacingPx(2), SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleTab, A11YCfg: gui.A11YCfg{A11YLabel: "What to show of the pod"},
		Content: []gui.View{
			item("yaml", "YAML", a.tab() == a.yaml, func(w *gui.Window) { a.showLogs(w, false) }),
			item("logs", "Logs", a.logsShown(), func(w *gui.Window) { a.showLogs(w, true) }),
			item("terminal", "Terminal", a.terminalShown(), a.showTerminal),
		},
	})}
}

// tabView is the tab in the room there is.
func (a *App) tabView(w *gui.Window, width float32) gui.View {
	switch {
	case a.terminalShown():
		a.term.view.Width = width
	case a.logsShown():
		a.logs.view.Width = width
		a.logs.view.SetFontSize(a.term.shells.Size())
	default:
		a.yaml.Width = width
	}
	return a.tab().View(w)
}

// editYAML begins an edit, or ends it; from another tab it goes back to one.
func (a *App) editYAML(w *gui.Window) {
	if a.tab() != a.yaml {
		a.showLogs(w, false)
		if a.yaml.Model.Editing() {
			return
		}
	}
	a.yaml.Edit(w)
}
