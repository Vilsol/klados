package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

// What the later stages need of a window without a display, on one of its own:
// the client has none of it yet.
func TestAUserAtAnyWindow(t *testing.T) {
	toolkit := gui.NewApp()
	var said []string
	say := func(s string) { said = append(said, s) }
	button := func(label string, do func(*gui.Window)) gui.View {
		return gui.Button(gui.ButtonCfg{ID: label, Label: label, A11YCfg: gui.A11YCfg{A11YLabel: label}, OnClick: func(ctx gui.EventCtx) {
			do(ctx.Window)
			ctx.Consume()
		}})
	}
	var picked []string
	typed := ""
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 600, Height: 500})
	toolkit.Register(1, w)
	w.SetView(func(w *gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{
			button("Delete", func(w *gui.Window) {
				w.Dialog(gui.DialogCfg{DialogType: gui.DialogCustom, CustomView: func(*gui.Window) gui.View {
					return button("Yes, delete pod-1", func(w *gui.Window) {
						say("deleted")
						w.DialogDismiss()
					})
				}})
			}),
			button("Say it", func(w *gui.Window) { w.Toast(gui.ToastCfg{Title: "Saved", Body: "pod-1 is saved"}) }),
			button("Export", func(w *gui.Window) {
				w.NativeSaveDialog(gui.NativeSaveDialogCfg{DefaultName: "pods.csv", OnDone: func(r gui.NativeDialogResult, _ *gui.Window) { say(r.Paths[0].Path) }})
			}),
			button("Pop out", func(w *gui.Window) {
				w.App().OpenWindow(gui.WindowCfg{Title: "Logs", OnInit: func(w *gui.Window) {
					w.SetView(func(*gui.Window) gui.View { return button("Stop", func(*gui.Window) { say("stopped") }) })
				}})
			}),
			gui.ContextMenu(w, gui.ContextMenuCfg{
				ID: "row", Width: 200, Height: 30, Sizing: gui.FixedFixed, Content: []gui.View{gui.Text(gui.TextCfg{Text: "pod-1"})},
				Items:  []gui.MenuItemCfg{gui.MenuItemText("yaml", "View YAML"), gui.MenuSubmenu("more", "More", []gui.MenuItemCfg{gui.MenuItemText("evict", "Evict")})},
				Action: func(id string, _ gui.EventCtx) { say(id) },
			}),
			gui.Select(gui.SelectCfg{
				ID: "kind", Options: []gui.SelectOption{{Value: "pod", Label: "Pod"}, {Value: "node", Label: "Node"}}, Selected: picked, A11YCfg: gui.A11YCfg{A11YLabel: "Kind"},
				OnSelect: func(s []string, _ gui.EventCtx) { picked = s },
			}),
			gui.Input(gui.InputCfg{ID: "name", Text: typed, Width: 200, A11YCfg: gui.A11YCfg{A11YLabel: "Name"}, OnTextChanged: func(s string, _ gui.EventCtx) { typed = s }}),
		}})
	})
	u := sit(t, w)

	hidden := func(role, name string) {
		t.Helper()
		u.wait(role, name, "out of reach", func(h thing) bool { return h.hidden })
	}

	u.click("button", "Delete")
	hidden("button", "Export")
	u.press("Enter")
	u.misses("dialog", "")
	u.isAt("button", "Delete")

	u.clickWith(gui.MouseRight, "text", "pod-1")
	u.point("menuitem", "More")
	u.click("menuitem", "Evict")
	u.misses("menu", "")

	u.click("combobox", "Kind")
	u.click("text", "Node") // go-gui gives an option no role of its own
	testza.AssertEqual(t, []string{"node"}, picked)

	u.click("textbox", "Name")
	u.types("pod-2")
	testza.AssertEqual(t, "pod-2", typed)

	// The clock is the harness's: what goes by itself is gone after some frames.
	u.click("button", "Say it")
	testza.AssertContains(t, u.outline(), "pod-1 is saved")
	u.misses("group", "Saved")

	u.desk.saveTo = "/home/me/pods.csv"
	u.click("button", "Export")
	testza.AssertEqual(t, "pods.csv", u.desk.saveName)

	// Another window: the toolkit's own loop would open it. Each has its user.
	u.click("button", "Pop out")
	other := gui.NewTestWindow(t, <-toolkit.PendingOpen())
	toolkit.Register(2, other)
	sit(t, other).click("button", "Stop")
	u.sees("button", "Pop out")
	testza.AssertEqual(t, []string{"deleted", "evict", "/home/me/pods.csv", "stopped"}, said)
}
