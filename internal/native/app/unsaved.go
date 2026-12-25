package app

import (
	"context"
	"slices"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	text "github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

const questionID = "question:"

// question is asked before what somebody typed, or a shell, is given up.
type question struct {
	title, text string
	keep, lose  string // the buttons
	// harmless: nothing is lost with the second one.
	harmless bool
	// of is the edit, nil for a form, a shell or a harmless one, and done runs
	// with the answer.
	of   *yamlview.View
	done func(lose bool)
	// body stands in the place of text, in the room it is given, and wide gives
	// it more.
	body func(width float32) []gui.View
	wide bool
	// careful: the second button does something that nobody may do by accident.
	// It is off until read, and never takes a key that is held down.
	careful, read bool
}

// modal says whether a dialog has the window.
func (a *App) modal() bool {
	return a.change != nil || a.question != nil || a.dialog != nil || a.draft != nil || a.sheet != nil || a.w.DialogIsVisible()
}

// openYAML is the YAML of an object on its page or in the bottom panel, until ctx
// ends.
func (a *App) openYAML(ctx context.Context, w *gui.Window, ref realtime.ObjectRef, kind, id string) *yamlview.View {
	var v *yamlview.View
	v = yamlview.Open(ctx, w, a.b, ref, yamlview.Options{
		ID: id, Kind: kind, Window: a.ctx, Late: a.savedLate(kind + " " + ref.Name), Export: a.saveYAML(ref.Name), Open: a.openLink, Say: a.sh.Say, Redraw: a.redraw,
		Locked: func() string {
			if why := a.sh.LockedIn(cluster.ContextID(ref.Context), ref.GVR); why != "" {
				return why
			}
			if why := a.sh.Refused(cluster.ContextID(ref.Context), "edit", ref.GVR, realtime.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}); why != "" {
				return why
			}
			return a.editedElsewhere(ref, v)
		},
		Discard: func(w *gui.Window, then func()) { a.discard(w, v, then) },
	})
	return v
}

// editedElsewhere says where else somebody edits the YAML of an object, "" for
// nowhere: one text at a time is changed.
func (a *App) editedElsewhere(ref realtime.ObjectRef, here *yamlview.View) string {
	for _, v := range a.yamls() {
		if v == here || v.Model.Ref() != ref || !v.Model.Editing() {
			continue
		}
		if v == a.yaml {
			return "it is being edited on the page of the object"
		} else if a.windowOf(v) != nil {
			return "it is being edited in a window of its own"
		}
		return "it is being edited in the bottom panel"
	}
	return ""
}

// yamls are those of the page, the bottom panel and the windows.
func (a *App) yamls() (out []*yamlview.View) {
	if a.yaml != nil {
		out = append(out, a.yaml)
	}
	for _, t := range a.allBelow() {
		if v, ok := t.tab.(*yamlview.View); ok {
			out = append(out, v)
		}
	}
	return out
}

// edited is the text that is being changed, nil for none.
func (a *App) edited() *text.Editor {
	switch f := a.draft; {
	case f != nil && f.text.Editable() && f.leaves == nil:
		return f.text
	case f != nil || a.modal():
	case a.yamlHere() != nil:
		return a.yamlHere().Edited()
	case a.yaml != nil && a.page.on == detail.YAML:
		return a.yaml.Edited()
	}
	return nil
}

// yamlHere is that in the bottom panel while the keyboard is there, nil for none.
func (a *App) yamlHere() *yamlview.View {
	if v, ok := a.belowTab().(*yamlview.View); ok && a.inBottom() {
		return v
	}
	return nil
}

// canEdit says whether there is a text to edit, or one that is being edited.
func (a *App) canEdit() bool {
	v := a.yamlHere()
	if v == nil {
		v = a.yaml
	}
	if v == nil {
		return a.page.has(detail.YAML) && a.sh.Locked(a.page.o.ID.GVR) == ""
	}
	return v.HasText() && (v.Model.Editing() || v.Model.Locked() == "")
}

// stays asks about an edit or a form that would be lost; again runs once it may
// be.
func (a *App) stays(w *gui.Window, again func()) bool {
	if a.yaml == nil || !a.yaml.Model.Unsaved() {
		return a.formStays(w, again)
	}
	a.discard(w, a.yaml, func() {
		a.yaml.Model.Cancel()
		again()
	})
	return true
}

func (a *App) formStays(w *gui.Window, again func()) bool {
	if a.page == nil {
		return false
	}
	for _, open := range a.page.open {
		t, ok := open.(*panelTab)
		if !ok || !t.p.Typed() {
			continue
		}
		before := w.FocusID()
		a.asks(w, &question{title: "Discard what you entered?", text: "What you entered in " + t.tab.Label + " of " + t.page.o.Kind + " " + t.page.o.ID.Name + " was not sent.", keep: "Keep editing", lose: "Discard", done: func(lose bool) {
			if lose {
				t.p.Close()
				again()
			} else {
				w.SetFocus(before)
			}
		}})
		return true
	}
	return false
}

// unsaved is what is lost with an edit, "" for nothing.
func unsaved(v *yamlview.View, kind string) string {
	name := kind + " " + v.Model.Ref().Name
	switch {
	case !v.Model.Unsaved():
		return ""
	case v.Model.Saving():
		return "The changes of " + name + " are being saved. That goes on, but if the cluster refuses them they are lost."
	}
	return name + " has changes that are not saved."
}

// discard asks in the window of v.
func (a *App) discard(w *gui.Window, v *yamlview.View, then func()) {
	q := &question{title: "Discard your changes?", text: unsaved(v, a.sh.KindOf(v.Model.Ref().GVR)), keep: "Keep editing", lose: "Discard", of: v, done: func(lose bool) {
		if lose {
			then()
		} else {
			v.Focus(w)
		}
	}}
	if p := a.windowOf(v); p != nil {
		p.asks(q)
		return
	}
	a.asks(w, q)
}

// orphaned keeps what was typed when its cluster went away: disconnected, or
// not in the kubeconfigs any more.
func (a *App) orphaned(w *gui.Window, yaml *yamlview.View) {
	of := yaml.Model.Ref()
	a.asks(w, &question{
		title: "The cluster went away while you edited", of: yaml,
		text: "Your changes of " + a.sh.KindOf(of.GVR) + " " + of.Name + " cannot be saved any more. You can take the text with you.",
		keep: "Copy the text", lose: "Discard",
		done: func(lose bool) {
			if !lose {
				w.SetClipboard(yaml.Model.Session.Doc.Text().String())
			}
		},
	})
}

func (a *App) asks(w *gui.Window, q *question) {
	if a.change != nil || a.question == nil && a.modal() {
		a.waiting = q
		return
	}
	if a.question != nil {
		w.DialogDismiss()
	}
	a.question = q
	q.open(w, a.questionView)
}

func (q *question) open(w *gui.Window, view func(*gui.Window) gui.View) {
	if q.careful {
		look.After(w)(look.ReadTime, func() {
			q.read = true
			w.InvalidateLayout()
		})
	}
	most := float32(440)
	if q.wide {
		most = 560
	}
	popup{name: func() string { return q.title }, focus: questionID + "keep", pad: 18, width: func(w *gui.Window) float32 { return within(w, most) }, view: view}.show(w)
}

// settleQuestion asks the one that waits, and answers one that has no object
// any more: what was typed is saved.
func (a *App) settleQuestion(w *gui.Window) {
	if q := a.waiting; q != nil && !a.modal() {
		a.waiting = nil
		w.QueueCommand(func(w *gui.Window) { a.asks(w, q) })
	}
	if q := a.question; q != nil && q.settled() {
		w.QueueCommand(func(w *gui.Window) {
			if a.question == q {
				a.answer(w, true)
			}
		})
	}
}

// settled: what it is about is saved by now.
func (q *question) settled() bool { return q.of != nil && !q.of.Model.Unsaved() }

func (a *App) answer(w *gui.Window, lose bool) {
	q := a.question
	a.question = nil
	w.DialogDismiss()
	q.done(lose)
	w.InvalidateLayout()
}

func (a *App) questionView(w *gui.Window) gui.View {
	if a.question == nil {
		return box(gui.FitFit, look.Current().Surface)
	}
	return a.question.view(w, a.answer)
}

func (q *question) view(w *gui.Window, answer func(w *gui.Window, lose bool)) gui.View {
	c := look.Current()
	text := wrapped(q.text, c.Muted, 13)
	if q.body != nil {
		width, height := w.WindowSize()
		text = gui.Column(gui.ContainerCfg{ID: questionID + "body", Sizing: gui.FillFit, MaxHeight: max(float32(height)-190, 90), Scrollable: true, Focusable: true, Padding: gui.NewPadding(0, 10, 0, 0), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "What it may do"}, Content: q.body(min(560, float32(width)-24) - 46)})
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(12), SizeBorder: gui.NoBorder,
		Content: []gui.View{
			wrappedStrong(q.title, c.Fg, 15),
			text,
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Content: []gui.View{
				look.Gap(),
				look.Button{ID: questionID + "keep", Label: q.keep, Do: func(w *gui.Window) { answer(w, false) }}.View(c),
				look.Button{ID: questionID + "lose", Label: q.lose, Danger: !q.harmless, On: q.harmless && !q.careful, Careful: q.careful, Disabled: q.careful && !q.read, Do: func(w *gui.Window) { answer(w, true) }}.View(c),
			}}),
		},
	})
}

func (a *App) disconnect(w *gui.Window, id cluster.ContextID) {
	do := func() { a.sh.Store.Disconnect(id) }
	if id != a.sh.Place().Context || !a.stays(w, do) {
		do()
	}
}

// quit closes the window, once nothing would be lost with it.
func (a *App) quit(w *gui.Window) {
	if len(a.doing) > 0 {
		a.asks(w, &question{
			title: "Quit now?", text: a.doing[0].Doing() + " goes on. What is not begun yet will not be done.", keep: "Stay", lose: "Quit",
			done: func(lose bool) {
				if lose {
					w.Close()
				}
			},
		})
		return
	}
	if i := slices.IndexFunc(a.plugins.Now.Operations, func(op services.Operation) bool { return op.Whole && op.Status == services.ActionRunning }); i >= 0 {
		a.asks(w, &question{
			title: "Quit now?", text: panelview.Plain(a.plugins.Now.Operations[i].Label) + " is not done. The window closes, and klados gives it 10 seconds to finish. Then it is stopped, which can leave it half done.", keep: "Stay", lose: "Quit",
			done: func(lose bool) {
				if lose {
					w.Close()
				}
			},
		})
		return
	}
	if a.dialog != nil {
		a.leaveDialog(func() { a.quit(w) })
		return
	}
	if a.draft != nil {
		a.leaveDraft(w, func() { a.quit(w) })
		return
	}
	for _, p := range a.added.settings.list {
		if !p.p.Typed() {
			continue
		}
		page := ofPlugin + p.e.Plugin
		a.asks(w, &question{title: "Discard what you entered?", text: "The settings of the plugin " + a.settingsTitle(page) + " have changes that are not saved.", keep: "Keep editing", lose: "Discard", done: func(lose bool) {
			if lose {
				p.p.Close()
				a.quit(w)
			} else {
				a.openSettings("", page)
			}
		}})
		return
	}
	for name, f := range a.prefs.schemas {
		if !f.unsaved() {
			continue
		}
		page := ofPlugin + name
		a.asks(w, &question{title: "Discard what you entered?", text: "The settings of the plugin " + a.settingsTitle(page) + " have changes that could not be saved.", keep: "Keep editing", lose: "Discard", done: func(lose bool) {
			if lose {
				delete(a.prefs.schemas, name)
				a.quit(w)
			} else {
				a.openSettings("", page)
			}
		}})
		return
	}
	for _, t := range a.allBelow() {
		v, ok := t.tab.(*yamlview.View)
		if !ok || !v.Model.Unsaved() {
			continue
		}
		a.asks(w, &question{title: "Discard your changes?", text: t.loses(), keep: "Keep editing", lose: "Discard", of: v, done: func(lose bool) {
			if lose {
				v.Model.Cancel()
				a.quit(w)
			} else if a.windowOf(v) == nil {
				a.goBelow(w, t)
			}
		}})
		return
	}
	end := func() {
		loses := a.losesShells()
		if loses == "" {
			w.Close()
			return
		}
		a.asks(w, &question{title: "Quit klados?", text: loses, keep: "Stay", lose: "Quit", done: func(lose bool) {
			if a.home = !lose; lose {
				w.Close()
			}
		}})
	}
	if !a.stays(w, end) {
		end()
	}
}
