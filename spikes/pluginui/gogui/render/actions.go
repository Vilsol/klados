package render

import (
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

func (r *renderer) actions(id string, as []tmpl.VAction) gui.View {
	buttons := make([]gui.View, len(as))
	var reasons []gui.View
	for i, a := range as {
		buttons[i] = r.button(fmt.Sprintf("%s.%d", id, i), a)
		if a.Disabled && a.DisabledReason != "" {
			reasons = append(reasons, text(a.Label+": "+a.DisabledReason, ColMuted, 12))
		}
	}
	return column(6, append([]gui.View{row(8, buttons...)}, reasons...)...)
}

func (r *renderer) button(id string, a tmpl.VAction) gui.View {
	variant := gui.ButtonSecondary
	if a.Kind == "command" && a.Mutates {
		variant = gui.ButtonPrimary
	}
	b := gui.Button(gui.ButtonCfg{
		ID:       r.id + ":" + id,
		Label:    a.Label,
		Variant:  variant,
		Disabled: a.Disabled,
		OnClick: func(ctx gui.EventCtx) {
			r.run(ctx.Window, a)
			ctx.Consume()
		},
	})
	if a.Disabled {
		return tip(r.w, id, a.DisabledReason, b)
	}
	return b
}

// run performs an action: copy to the clipboard, open a ref, or a command
// after its confirmation.
func (r *renderer) run(w *gui.Window, a tmpl.VAction) {
	if a.Disabled {
		return
	}
	switch a.Kind {
	case "copy":
		w.SetClipboard(a.Copy)
		w.Toast(gui.ToastCfg{Title: "Copied", Body: a.Label, Severity: gui.ToastSuccess})
	case "open":
		if a.Ref != nil && r.opt.OnOpen != nil {
			r.opt.OnOpen(*a.Ref)
		}
	case "command":
		if a.Confirm == "" {
			r.command(w, a)
			return
		}
		w.Dialog(gui.DialogCfg{
			DialogType:  gui.DialogConfirm,
			Title:       a.Label,
			Body:        a.Confirm,
			Color:       ColSurface,
			ColorBorder: ColSurfaceHover,
			OnOkYes:     func(w *gui.Window) { r.command(w, a) },
		})
	}
}

func (r *renderer) command(w *gui.Window, a tmpl.VAction) {
	if r.opt.OnCommand == nil {
		return
	}
	if err := r.opt.OnCommand(a); err != nil {
		w.Toast(gui.ToastCfg{Title: a.Label + " failed", Body: err.Error(), Severity: gui.ToastError})
		return
	}
	w.Toast(gui.ToastCfg{Title: a.Label, Body: "Done", Severity: gui.ToastSuccess})
}
