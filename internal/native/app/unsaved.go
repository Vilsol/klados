package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/shell"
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
}

// modal says whether a dialog has the window.
func (a *App) modal() bool {
	return a.change != nil || a.question != nil || a.dialog != nil || a.draft != nil || a.w.DialogIsVisible()
}

func (a *App) openYAML(w *gui.Window, o *shell.Object) *yamlview.View {
	name := o.Kind + " " + o.ID.Name
	return yamlview.Open(o.Ctx, w, a.b, o.Ref, yamlview.Options{
		ID: yamlID, Kind: o.Kind, Window: a.ctx, Locked: a.sh.ReadOnly, Late: a.savedLate(name), Export: a.saveYAML(o.ID.Name), Help: a.helpFor(o),
		Discard: func(w *gui.Window, then func()) { a.discard(w, then) },
	})
}

// helpFor is the schema of the kind of an object, which is read when it is first
// needed.
func (a *App) helpFor(o *shell.Object) *schema.Completer {
	var known *schema.Schema
	asked := false
	return &schema.Completer{For: func(string, string) *schema.Schema {
		if !asked {
			asked = true
			a.b.Schema(o.Ctx, cluster.ContextID(o.Ref.Context), backend.Kind{GVR: o.ID.GVR, Kind: o.Kind}, func(got map[string]any, err error) {
				if err == nil {
					known = schema.OfKind(got)
				}
			})
		}
		return known
	}}
}

// canEdit says whether there is a text to edit, or one that is being edited.
func (a *App) canEdit() bool {
	if a.yaml == nil {
		return a.page.has(detail.YAML) && a.sh.ReadOnly() == ""
	}
	return a.yaml.HasText() && (a.yaml.Model.Editing() || a.yaml.Model.Locked() == "")
}

// stays asks about an edit or a form that would be lost; again runs once it may
// be.
func (a *App) stays(w *gui.Window, again func()) bool {
	if a.yaml == nil || !a.yaml.Model.Unsaved() {
		return a.formStays(w, again)
	}
	a.discard(w, func() {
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

func (a *App) discard(w *gui.Window, then func()) {
	o := a.sh.Object()
	text := o.Kind + " " + o.ID.Name + " has changes that are not saved."
	if a.yaml.Model.Saving() {
		text = "The changes of " + o.Kind + " " + o.ID.Name + " are being saved. That goes on, but if the cluster refuses them they are lost."
	}
	a.asks(w, &question{title: "Discard your changes?", text: text, keep: "Keep editing", lose: "Discard", of: a.yaml, done: func(lose bool) {
		if lose {
			then()
		} else {
			a.yaml.Focus(w)
		}
	}})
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
	c := look.Current()
	width, _ := w.WindowSize()
	w.Dialog(gui.DialogCfg{
		DialogType: gui.DialogCustom, A11YCfg: gui.A11YCfg{A11YLabel: q.title}, FocusID: questionID + "keep", CustomView: view, EscapeDisabled: true,
		Width: min(440, float32(width)-24), Padding: gui.PadAll(18), Color: c.Surface, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8),
	})
	w.InvalidateLayout()
}

// settleQuestion asks the one that waits, and answers one that has no object
// any more: what was typed is saved.
func (a *App) settleQuestion(w *gui.Window) {
	if q := a.waiting; q != nil && !a.modal() {
		a.waiting = nil
		w.QueueCommand(func(w *gui.Window) { a.asks(w, q) })
	}
	if q := a.question; q != nil && q.of != nil && q.of == a.yaml && !q.of.Model.Unsaved() {
		w.QueueCommand(func(w *gui.Window) {
			if a.question == q {
				a.answer(w, true)
			}
		})
	}
}

func (a *App) answer(w *gui.Window, lose bool) {
	q := a.question
	a.question = nil
	w.DialogDismiss()
	q.done(lose)
	w.InvalidateLayout()
}

func (a *App) questionView(*gui.Window) gui.View {
	if a.question == nil {
		return box(gui.FitFit, look.Current().Surface)
	}
	return a.question.view(a.answer)
}

func (q *question) view(answer func(w *gui.Window, lose bool)) gui.View {
	c := look.Current()
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(12), SizeBorder: gui.NoBorder,
		Content: []gui.View{
			wrappedStrong(q.title, c.Fg, 15),
			wrapped(q.text, c.Muted, 13),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Content: []gui.View{
				look.Gap(),
				look.Button{ID: questionID + "keep", Label: q.keep, Do: func(w *gui.Window) { answer(w, false) }}.View(c),
				look.Button{ID: questionID + "lose", Label: q.lose, Danger: !q.harmless, On: q.harmless, Do: func(w *gui.Window) { answer(w, true) }}.View(c),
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
	if a.dialog != nil {
		a.leaveDialog(func() { a.quit(w) })
		return
	}
	if a.draft != nil {
		a.leaveDraft(w, func() { a.quit(w) })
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
