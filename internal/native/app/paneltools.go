package app

import (
	"context"
	"errors"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// site is where the panels of the tab stand, with what their plugin may see.
func (t *opened) site() *detail.Site {
	s := t.a.sh.Site(t.about)
	if name := t.req.Plugin; name != "" && name != ui.App {
		access := t.a.b.PluginAccess(name)
		s.Plugin, s.Access = name, &access
	}
	return s
}

// tools are the widgets of the window for the host blocks of a panel.
func (t *opened) tools() tmpl.Tools {
	a := t.a
	return tmpl.Tools{
		Logs: func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, d *model.BlockLogs) tmpl.Tool {
			opt := a.logsOf(w, id, d)
			opt.Below = func(w *gui.Window) { a.showBelow(w, detail.Logs, of, opt.Container) }
			return logsTool{podlogs.Open(ctx, w, a.b, of, opt), a}
		},
		LogsOf: func(ctx context.Context, w *gui.Window, id, context string, d *model.BlockLogs) tmpl.Tool {
			return logsTool{podlogs.OpenSelected(ctx, w, a.b, context, d.Selector.Namespace, d.Selector.Labels, a.logsOf(w, id, d)), a}
		},
		Shell: func(ctx context.Context, _ *gui.Window, id string, of realtime.ObjectRef, d *model.BlockTerminal) tmpl.Tool {
			s := a.term.shells.Tab(ctx, of)
			s.ID, s.Fits, s.Model.Only = id, true, true
			if len(d.Command) > 0 {
				s.Model.Command = d.Command[0]
			}
			s.Model.Choose(panelview.Or(d.Container, ""))
			return shellTool{s}
		},
		YAML: func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, locked func() string) tmpl.Tool {
			kind := a.sh.KindOf(of.GVR)
			return yamlTool{yamlview.Open(ctx, w, a.b, of, yamlview.Options{
				ID: id, Kind: kind, Open: a.openLink, Say: a.sh.Say, Window: a.ctx, Late: a.savedLate(kind + " " + of.Name),
				Locked: func() string {
					if why := a.sh.ReadOnly(); why != "" {
						return why
					}
					return locked()
				},
				Discard: func(w *gui.Window, then func()) {
					before := w.FocusID()
					a.asks(w, &question{title: "Discard your changes?", text: kind + " " + of.Name + " has changes that are not saved.", keep: "Keep editing", lose: "Discard", done: func(lose bool) {
						if lose {
							then()
						} else {
							w.SetFocus(before)
						}
					}})
				},
			})}
		},
	}
}

// savedLate says what became of an edit whose object is not on screen any more.
func (a *App) savedLate(name string) func(error) {
	return func(err error) {
		if err == nil {
			a.sh.Say("The YAML of " + name + " was saved")
		} else if _, uncertain := errors.AsType[*cluster.UncertainWriteError](err); uncertain {
			a.sh.Say("It is not known whether the YAML of " + name + " was saved: " + err.Error())
		} else {
			a.sh.Say("The YAML of " + name + " was not saved: " + err.Error())
		}
	}
}

// logsOf is how a logs block wants its log read.
func (a *App) logsOf(w *gui.Window, id string, d *model.BlockLogs) podlogs.Options {
	shown := a.logs.shown
	shown.Timestamps = panelview.Or(d.Timestamps, false)
	return podlogs.Options{
		ID: id, Container: panelview.Or(d.Container, ""), Previous: panelview.Or(d.Previous, false), Lines: panelview.Or(d.Tail, 500), Once: !panelview.Or(d.Follow, true),
		Shown: &shown, Changed: w.InvalidateLayout, OnSave: a.saveLogs,
	}
}

type logsTool struct {
	*podlogs.View
	a *App
}

func (t logsTool) Draw(w *gui.Window, width float32) gui.View {
	t.Width = width
	t.SetFontSize(t.a.term.shells.Size())
	return t.View.View(w)
}
func (logsTool) Tall() bool     { return true }
func (logsTool) Unsaved() bool  { return false }
func (t logsTool) Rest(on bool) { t.Model.Rest(on) }

type shellTool struct{ *podshell.Tab }

func (t shellTool) Draw(w *gui.Window, width float32) gui.View {
	t.Width = width
	return t.Tab.View(w)
}
func (t shellTool) Tall() bool  { return t.Model.Shown() != nil }
func (shellTool) Unsaved() bool { return false } // a shell is the window's and goes on
func (shellTool) Rest(bool)     {}

type yamlTool struct{ *yamlview.View }

func (t yamlTool) Draw(w *gui.Window, width float32) gui.View {
	t.Width = width
	return t.View.View(w)
}
func (yamlTool) Tall() bool      { return true }
func (t yamlTool) Unsaved() bool { return t.Model.Unsaved() }
func (yamlTool) Rest(bool)       {} // it watches the one object, as the YAML tab does
