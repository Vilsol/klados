package main

import (
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// focusPanel gives a new terminal tab the keyboard once it is drawn.
func (d *demo) focusPanel(id int) {
	d.sh.Window().QueueCommand(func(w *gui.Window) { w.SetFocus(fmt.Sprintf("term:%d", id)) })
}

func (d *demo) focusSearch() {
	if lp, ok := d.sh.ActivePage().(*listPage); ok {
		d.sh.Window().SetFocus(lp.filterID())
	}
}

func (d *demo) openFile() { d.app.Toast(shell.ToastInfo, "Open file: not wired yet", "") }
func (d *demo) saveFile() { d.app.Toast(shell.ToastInfo, "Save file: not wired yet", "") }

// demoCommands add palette entries that exercise the shell's dialogs.
func (d *demo) demoCommands() {
	a := d.app
	a.Cmds.Add(shell.Command{ID: "demo:typedConfirm", Title: "Demo: Typed Confirmation", Category: "Actions", Run: func() {
		a.AskConfirm(shell.Confirm{Title: "Delete namespace team-a", Typed: "team-a", Action: "Delete", Destructive: true,
			Body: "Deletes namespace team-a in cluster " + a.Label(a.Active) + " and everything in it. This cannot be undone. (The spike deletes nothing.)",
			Run:  func() { a.Toast(shell.ToastSuccess, "Confirmed (nothing was deleted)", "") }})
	}})
	a.Cmds.Add(shell.Command{ID: "demo:modal", Title: "Demo: Modal Form", Category: "Actions", Run: d.modalForm})
	a.Cmds.Add(shell.Command{ID: "popIn", Title: "Bring Back Popped-out Panels", Category: "View", Run: func() {
		for _, t := range a.Panel.Tabs {
			if t.PoppedOut {
				a.SetPoppedOut(t.ID, false)
			}
		}
	}})
	a.Cmds.Add(shell.Command{ID: "demo:errorToast", Title: "Demo: Error Toast", Category: "Actions", Run: func() {
		a.Toast(shell.ToastError, "Something failed", "The spike made this error up to show an error toast.")
	}})
}

// modalForm is a dialog with several focusable controls, to see the
// focus trap and the backdrop.
func (d *demo) modalForm() {
	var name, ns string
	w := d.sh.Window()
	d.sh.ShowModal(w, "Create ConfigMap", "modal:name", func(w *gui.Window) gui.View {
		d.sh.TextField("modal:name")
		d.sh.TextField("modal:ns")
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, Content: []gui.View{
			d.muted("Tab and Shift+Tab stay inside the dialog; Escape closes it."),
			gui.Input(gui.InputCfg{ID: "modal:name", Text: name, Placeholder: "name", Sizing: gui.FillFit,
				A11YCfg: gui.A11YCfg{A11YLabel: "Name"}, OnTextChanged: func(s string, _ gui.EventCtx) { name = s }}),
			gui.Input(gui.InputCfg{ID: "modal:ns", Text: ns, Placeholder: "namespace", Sizing: gui.FillFit,
				A11YCfg: gui.A11YCfg{A11YLabel: "Namespace"}, OnTextChanged: func(s string, _ gui.EventCtx) { ns = s }}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: []gui.View{
				gui.Button(gui.ButtonCfg{ID: "modal:cancel", Label: "Cancel", OnClick: func(ctx gui.EventCtx) { ctx.Window.DialogDismiss(); ctx.Consume() }}),
				gui.Button(gui.ButtonCfg{ID: "modal:create", Label: "Create", OnClick: func(ctx gui.EventCtx) {
					ctx.Window.DialogDismiss()
					d.app.Toast(shell.ToastInfo, "Would create "+ns+"/"+name+" (the spike writes nothing)", "")
					ctx.Consume()
				}}),
			}}),
		}})
	})
}
