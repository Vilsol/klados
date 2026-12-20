package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	egui "github.com/Vilsol/klados/spikes/nativeui/editor/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
	"github.com/Vilsol/klados/spikes/nativeui/shell/demo/portal"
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

// openFile asks the XDG portal for a manifest (off the UI thread) and
// falls back to go-gui's own dialog (zenity, kdialog or its in-window
// browser) when there is no portal; the file shows in the editor widget
// in a modal.
func (d *demo) openFile() {
	go func() {
		path, err := portal.OpenFile("Open Manifest", portal.Filter{Name: "Manifests", Patterns: []string{"*.yaml", "*.yml", "*.json"}})
		d.sh.Post(func() {
			switch {
			case errors.Is(err, portal.ErrUnavailable):
				d.app.Toast(shell.ToastInfo, "No file chooser portal: using go-gui's dialog", err.Error())
				d.sh.Window().NativeOpenDialog(gui.NativeOpenDialogCfg{Title: "Open Manifest",
					Filters: []gui.NativeFileFilter{{Name: "Manifests", Extensions: []string{"yaml", "yml", "json"}}},
					OnDone: func(r gui.NativeDialogResult, w *gui.Window) {
						if r.Status == gui.DialogOK && len(r.Paths) > 0 {
							d.showFile(r.Paths[0].Path)
						}
					}})
			case err != nil:
				d.app.Toast(shell.ToastError, "Open failed", err.Error())
			case path != "":
				d.showFile(path)
			}
		})
	}()
}

func (d *demo) showFile(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		d.app.Toast(shell.ToastError, "Cannot read "+path, err.Error())
		return
	}
	sess := editor.NewSession(string(b))
	ed := egui.New(sess, egui.Options{ID: "file:editor", ReadOnly: true, FontSize: float32(d.app.FontSize())})
	d.sh.ShowModal(d.sh.Window(), filepath.Base(path), ed.ID(), func(w *gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 420, Padding: gui.PaddingNone, Content: []gui.View{ed.View(w)}})
	})
}

// saveFile saves the active detail page's YAML through the portal.
func (d *demo) saveFile() {
	p, ok := d.sh.ActivePage().(*detailPage)
	if !ok || p.sess == nil {
		d.app.Toast(shell.ToastInfo, "Open an object's YAML tab to save it", "")
		return
	}
	text := p.sess.Doc.Text().String()
	name := p.route.Name + ".yaml"
	write := func(path string) {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			d.app.Toast(shell.ToastError, "Save failed", err.Error())
			return
		}
		d.app.Toast(shell.ToastSuccess, "Saved "+path, "")
	}
	go func() {
		path, err := portal.SaveFile("Save YAML", name)
		d.sh.Post(func() {
			switch {
			case errors.Is(err, portal.ErrUnavailable):
				d.sh.Window().NativeSaveDialog(gui.NativeSaveDialogCfg{Title: "Save YAML", DefaultName: name, ConfirmOverwrite: true,
					OnDone: func(r gui.NativeDialogResult, w *gui.Window) {
						if r.Status == gui.DialogOK && len(r.Paths) > 0 {
							write(r.Paths[0].Path)
						}
					}})
			case err != nil:
				d.app.Toast(shell.ToastError, "Save failed", err.Error())
			case path != "":
				write(path)
			}
		})
	}()
}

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
	a.Cmds.Add(shell.Command{ID: "demo:text", Title: "Demo: Text Samples (RTL, CJK, emoji)", Category: "Actions", Run: d.textSamples})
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

// textSamples shows scripts go-gui has to shape and lay out, as labels
// and in editable inputs (bidi, CJK, emoji, combining marks).
func (d *demo) textSamples() {
	samples := []string{
		"English: The quick brown fox · Größe überschritten",
		"Hebrew: שלום עולם, pod-0001 נכשל",
		"Arabic: مرحبا بالعالم 123",
		"Mixed: namespace \"תור-ראשי\" has 3 pods",
		"CJK: 中文字符 日本語 한국어",
		"Emoji: 👩‍💻 🇩🇪 ❤️ 😀",
		"Combining: e\u0301 n\u0303 a\u0308 · Z\u0335a\u0336l\u0337g\u0338o",
	}
	texts := make([]string, len(samples))
	copy(texts, samples)
	d.sh.ShowModal(d.sh.Window(), "Text samples", "text:0", func(w *gui.Window) gui.View {
		rows := []gui.View{d.muted("Labels, then the same strings in inputs (editable; the caret, selection and IME go through go-gui)")}
		for _, s := range samples {
			rows = append(rows, gui.Text(gui.TextCfg{Text: s}))
		}
		for i := range texts {
			id := fmt.Sprintf("text:%d", i)
			d.sh.TextField(id)
			rows = append(rows, gui.Input(gui.InputCfg{ID: id, Text: texts[i], Sizing: gui.FillFit,
				A11YCfg:       gui.A11YCfg{A11YLabel: "sample " + id},
				OnTextChanged: func(s string, _ gui.EventCtx) { texts[i] = s }}))
		}
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: rows})
	})
}
