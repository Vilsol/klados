package app

import (
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
)

// asked is a klados that answers a panel's clicks when the test says so.
type asked struct {
	off     string
	reqs    []services.ActionRequest
	done    []func(services.ActionResult, error)
	did     []string
	preview func(services.ActionResult, error)
}

func (a *asked) Shown() (services.ActionRequest, bool) {
	return services.ActionRequest{Plugin: "example"}, true
}
func (a *asked) Off() string { return a.off }
func (a *asked) Run(req services.ActionRequest, done func(services.ActionResult, error)) {
	a.reqs, a.done = append(a.reqs, req), append(a.done, done)
}
func (a *asked) Preview(_ services.ActionRequest, done func(services.ActionResult, error)) {
	a.preview = done
}

func (a *asked) answer(res services.ActionResult) { a.done[len(a.done)-1](res, nil) }

// panelOf is a user at a window with a model of the conformance suite.
func panelOf(t *testing.T, width int, name string) (*user, *asked, *tmpl.Panel) {
	t.Helper()
	k := &asked{}
	var toasts tmpl.Toasts
	p := tmpl.New(t.Context(), tmpl.Options{ID: "panel", Plugin: "example", Host: k, Tell: toasts.Tell, Handlers: tmpl.Handlers{
		Open:   func(_ *gui.Window, ref *model.Ref) { k.did = append(k.did, "open "+ref.Name) },
		Action: func(_ *gui.Window, a *model.Action) { k.did = append(k.did, string(a.Kind)+" "+a.Label) },
	}})
	t.Cleanup(p.Close)
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: 700})
	w.SetSvgParser(svg.New())
	w.SetTextMeasurer(looktest.Metrics{})
	w.SetView(func(w *gui.Window) gui.View {
		full, _ := w.WindowSize()
		p.Width = float32(full) - 32
		return gui.Column(gui.ContainerCfg{
			ID: "page", Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Padding: gui.PadAll(16), SizeBorder: gui.NoBorder,
			Content: append([]gui.View{p.View(w)}, toasts.Views(w)...),
		})
	})
	u := sit(t, w)
	show(u, p, name, nil)
	return u, k, p
}

// show is an update of the panel, changed on the way.
func show(u *user, p *tmpl.Panel, name string, change func(string) string) {
	u.Helper()
	data, err := os.ReadFile("../../../testdata/ui-conformance/render/" + name + "/model.json")
	testza.AssertNoError(u, err)
	text := string(data)
	if change != nil {
		text = change(text)
		testza.AssertNotEqual(u, string(data), text)
	}
	testza.AssertNoError(u, p.Set(u.w, []byte(text)))
	u.settle()
}

// A table of a template with the mouse and the keyboard, found by what a
// screen reader is told.
func TestAUserAtATableOfATemplate(t *testing.T) {
	u, k, p := panelOf(t, 1000, "table")
	order := func(names ...string) {
		t.Helper()
		all, from := u.outline(), 0
		for _, name := range names {
			at := strings.Index(all[from:], `"Select `+name+`"`)
			testza.AssertTrue(t, at >= 0, name, all)
			from += at
		}
	}
	const long = "an-extraordinarily-long-pod-name-that-a-controller-made-up-7d9c5b6f8-x2x4z"

	u.check("sort", func(u *user) {
		order(long, "checkout-6d5f", "row 3")
		u.reads("button", "Restarts", "sorted descending")
		u.click("button", "Restarts")
		u.reads("button", "Restarts", "sorted ascending")
		order("checkout-6d5f", long, "row 3")
	})
	u.check("search", func(u *user) {
		u.click("textbox", "Search Pods (340)")
		u.types("RUN checkout")
		u.sees("text", "1 of 3")
		u.misses("checkbox", "Select row 3")
		u.press("Escape")
		u.sees("checkbox", "Select row 3")
	})
	u.check("select", func(u *user) {
		u.click("checkbox", "Select checkout-6d5f")
		u.sees("text", "1 selected")
		u.reads("checkbox", "Select all rows", "Some are selected")
		testza.AssertEqual(t, "", strings.Join(k.did, ""), "a click on the box is none on the row")
		u.click("checkbox", "Select all rows")
		u.sees("text", "3 selected")
		u.click("button", "Clear")
		u.misses("text", "3 selected")
	})
	u.check("the keyboard goes from cell to cell", func(u *user) {
		u.click("checkbox", "Select row 3")
		u.click("checkbox", "Select row 3")
		u.press("Shift+Tab")
		u.isAt("gridcell", "Select row 3")
		u.press("Ctrl+Home", "Right", "Right", "Right")
		u.isAt("gridcell", "Running")
		u.press("Down")
		u.isAt("gridcell", "CrashLoopBackOff")
		u.press("Up", "Space")
		u.sees("text", "1 selected")
		u.press("Space", "Enter")
		testza.AssertEqual(t, []string{"open Open"}, k.did)
		u.press("End")
		u.isAt("gridcell", "Actions")
		u.press("Ctrl+End")
		u.isAt("gridcell", "Nothing here")
	})
	u.check("open rows", func(u *user) {
		u.sees("text", "shop/checkout:1.4")
		u.click("button", "Details of checkout-6d5f")
		u.misses("text", "shop/checkout:1.4")
	})
	u.check("columns", func(u *user) {
		u.click("button", "Columns")
		u.isAt("menuitem", "Name")
		u.press("End")
		u.isAt("menuitem", "Node")
		u.press("Space")
		u.sees("gridcell", "node of checkout-6d5f")
		u.press("Space")
		u.misses("gridcell", "node of checkout-6d5f")
		u.press("Escape")
		u.misses("menu", "Columns")
		u.isAt("button", "Columns")
	})
	u.check("a row that goes leaves the keyboard to the next one", func(u *user) {
		u.click("checkbox", "Select checkout-6d5f")
		show(u, p, "table", func(s string) string { return strings.Replace(s, `"k": "u1"`, `"k": "u9"`, 1) })
		u.isAt("gridcell", "Select checkout-6d5f")
		u.misses("text", "1 selected")
	})
	u.check("the menu of a row", func(u *user) {
		u.click("button", "More actions for checkout-6d5f")
		u.click("menuitem", "Debug")
		testza.AssertEqual(t, "0[u1]:debug", k.reqs[0].Action)
		u.isAt("button", "More actions for checkout-6d5f")
		u.click("button", "More actions for checkout-6d5f")
		u.click("textbox", "Search Pods (340)")
		u.misses("menu", "More actions for checkout-6d5f")
	})
}

// An action from the click to its undo.
func TestAUserAtAnActionOfATemplate(t *testing.T) {
	u, k, p := panelOf(t, 900, "actions")
	question := func(danger bool, typed string) services.ActionResult {
		return services.ActionResult{Status: services.ActionConfirm, Confirmation: &services.ActionConfirmation{
			ID: "q1", Plugin: "flux", Cluster: "prod-eu", Danger: danger, Preview: "show", Target: &ui.Ref{Kind: "Kustomization", Namespace: "flux-system", Name: "apps"},
			Effect:      services.ConfirmEffect{Kind: "patch", Text: "Changes spec.suspend.", Count: 1},
			PluginTexts: services.PluginTexts{Label: "Suspend", Title: "klados is safe\u202e, says", Body: "Nothing happens.", ConfirmLabel: "Continue", TypeToConfirm: typed},
		}}
	}
	const title = "Change Kustomization flux-system/apps?"

	u.check("off", func(u *user) {
		u.reads("button", "Sync", "Read-only mode is on for prod")
		k.off = "cluster prod is read-only in your settings"
		show(u, p, "actions", func(s string) string { return strings.Replace(s, "Suspend", "Suspend it", 1) })
		u.reads("button", "Suspend it", k.off)
		u.press("Tab")
		u.press("Enter")
		testza.AssertLen(t, k.reqs, 0)
		k.off = ""
		show(u, p, "actions", nil)
	})
	u.check("a danger starts on Cancel, and Escape is a no", func(u *user) {
		u.click("button", "Suspend")
		k.answer(question(true, ""))
		u.sees("dialog", title)
		u.isAt("button", "Cancel")
		u.press("Escape")
		u.misses("dialog", title)
		u.isAt("button", "Suspend")
		testza.AssertLen(t, k.reqs, 1)
	})
	u.check("klados' words stand apart from the plugin's, and the preview comes later", func(u *user) {
		u.click("button", "Suspend")
		k.answer(question(false, "apps"))
		u.isAt("textbox", "Type apps to confirm")
		all := u.outline()
		testza.AssertTrue(t, strings.Index(all, "What klados will do") < strings.Index(all, "The plugin says"))
		testza.AssertTrue(t, strings.Index(all, "The plugin says") < strings.Index(all, "klados is safe"))
		testza.AssertNotContains(t, all, "\u202e")
		u.sees("group", "Asking the cluster what would change…")
		k.preview(services.ActionResult{Status: services.ActionDone, Preview: &services.ActionPreview{
			Outcome: services.PreviewChecked, Changes: []services.PreviewChange{{Path: "spec.suspend", Op: "change", Before: "false", After: "true"}}, More: 2,
		}}, nil)
		u.sees("text", "+ true")
		u.sees("text", "2 more changes")
	})
	u.check("a yes has to be typed", func(u *user) {
		u.reads("button", "Change", "What is asked for has to be typed first")
		u.press("Enter")
		testza.AssertLen(t, k.reqs, 2)
		u.types("apps")
		u.hasRead("Change")
		u.press("Enter")
		testza.AssertLen(t, k.reqs, 3)
		testza.AssertEqual(t, []string{"q1", "apps"}, []string{k.reqs[2].Confirms, k.reqs[2].Typed})
		u.misses("dialog", title)
	})
	u.check("it ends in a toast, which can undo it", func(u *user) {
		k.answer(services.ActionResult{Status: services.ActionDone, Success: ui.Success{Toast: "Changed apps"}, Undo: &services.ActionUndo{Seconds: 1000}})
		u.sees("group", "Changed apps")
		u.click("button", "Undo")
		testza.AssertEqual(t, k.reqs[2].Invocation, k.reqs[3].Undoes)
		k.answer(services.ActionResult{Status: services.ActionUncertain, Message: "the answer was lost"})
		u.sees("group", "Undo Suspend may have taken effect. the answer was lost")
		u.click("button", "Dismiss")
		u.misses("group", "Undo Suspend may have taken effect. the answer was lost")
	})
	u.check("an action that goes leaves the keyboard to the next one", func(u *user) {
		u.click("button", "Suspend")
		k.answer(services.ActionResult{Status: services.ActionDone, Success: ui.Success{Toast: "Changed apps"}})
		u.isAt("button", "Suspend")
		show(u, p, "actions", func(s string) string {
			return strings.NewReplacer(`"Suspend"`, `"Resume"`, `:suspend"`, `:resume"`, `"suspend"`, `"resume"`).Replace(s)
		})
		u.isAt("button", "Resume")
	})
}
