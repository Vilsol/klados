package tmpl

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func formOf(k string, more string, inputs ...string) string {
	return `{"t":"form","k":"` + k + `","id":"f",` + more + `"submit":{"t":"action","k":"` + k + `:submit:go","id":"go","label":"Go","kind":"patch","mutates":true},"inputs":[` + strings.Join(inputs, ",") + `]}`
}

func input(id, kind, more string) string {
	if more != "" {
		more = "," + more
	}
	return `{"t":"input","k":"0:` + id + `","id":"` + id + `","type":"` + kind + `","label":"The ` + id + `"` + more + `}`
}

// Inputs that mean harm: too many choices, rows and fields, long texts, values of
// other types, forms in forms.
func TestHostileForm(t *testing.T) {
	same := func(n int, item string) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	var options, pairs, fields []string
	for i := range 10_000 {
		options = append(options, fmt.Sprintf(`{"value":"v%d","label":"\u202eOption %d","description":"d"}`, i, i))
		pairs = append(pairs, fmt.Sprintf(`"k%d":"v"`, i))
	}
	for i := range 3000 {
		fields = append(fields, input(fmt.Sprint("x", i), "text", ""))
	}
	many, long, longest := `"options":[`+strings.Join(options, ",")+`]`, strings.Repeat("long ", 2000), strings.Repeat("long ", 1<<20/5)
	draw := func(name string, width int, forms string) *rig {
		r := newRig(t, width, 600, page(forms+`,{"t":"text","k":"end","text":"the end"}`))
		testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"), name)
		testza.AssertTrue(t, r.reads("the end"), name)
		testza.AssertLess(t, len(r.w.Renderers()), 20_000, name)
		return r
	}
	for _, width := range []int{40, 280, 1600} {
		r := draw("choices", width, formOf("0", "", input("a", "select", many), input("b", "select", `"style":"radio",`+many), input("c", "multiSelect", `"style":"checkboxes","value":[`+same(5000, `"v1"`)+`],`+many)))
		r.click("panel:0:a:input")
		testza.AssertNotNil(t, r.hears(gui.AccessRoleTextField, "Find in The a"))
		testza.AssertLess(t, r.counts(gui.AccessRoleListItem), 50, "only the lines in sight")
		inside(t, r, fmt.Sprintf("a menu at %d", width))
		draw("rows", width, formOf("0", "", input("a", "keyValue", `"value":{`+strings.Join(pairs, ",")+`}`), input("b", "stringList", `"value":[`+same(10_000, `"x"`)+`]`)))
		draw("fields", width, formOf("0", `"errors":[`+same(100, `"`+long+`"`)+`],`, fields...))
		draw("types", width, formOf("0", "",
			input("a", "number", `"value":1e308,"min":"x","max":{},"step":-1e308`), input("b", "quantity", `"value":{},"unit":"parsecs"`), input("c", "duration", `"value":7`), input("d", "datetime", `"value":"0000","min":[]`),
			input("e", "file", `"value":7,"accept":[`+same(500, `".x"`)+`],"maxSize":-1`), input("f", "resourcePicker", `"value":[{},7,{"name":"`+long+`"}],"view":{"gvr":7}`), input("g", "namespacePicker", `"value":{}`),
			input("h", "hologram", `"value":7`), input("h", "toggle", `"value":"yes"`), input("i", "toggle", `"state":"melted","error":"\u0000`+long+`"`), input("j", "textarea", `"rows":1000000`), `7`, `{"t":"input"}`,
		)+`,`+strings.Repeat(`{"t":"section","k":"s","title":"d","blocks":[`, 300)+formOf("deep", "", input("a", "text", ""))+strings.Repeat(`]}`, 300)+`,{"t":"form","k":"none"}`)
	}
	// klados gives back no text over 64 KiB, but for what its editor is made for.
	draw("long texts", 280, formOf("0", "", input("a", "textarea", `"value":"`+longest[:100_000]+`","help":"`+longest+`"`), input("b", "code", `"language":"yaml","value":"`+longest+`"`), input("c", "code", `"language":"yaml","value":"`+strings.Repeat(`a: b\n`, 1<<20/5)+`"`)))
}

// Dialogs mean harm too.
func TestHostileDialog(t *testing.T) {
	steps := make([]string, 500)
	for i := range steps {
		steps[i] = fmt.Sprintf(`{"id":"same","title":"%s","inputs":[%s],"errors":["no"]}`, strings.Repeat("t", 3000), input("x", "text", ""))
	}
	deep := strings.Repeat(`{"t":"group","k":"s","blocks":[`, 300) + strings.Repeat(`]}`, 300)
	for _, dialog := range []string{
		`{"title":"` + strings.Repeat("w", 100_000) + `","size":"huge","steps":[` + strings.Join(steps, ",") + `],"blocks":[` + deep + `]}`,
		`{}`, `{"steps":[],"submit":{}}`, `{"steps":[7,{}],"inputs":[{}],"title":7}`,
	} {
		for _, width := range []int{40, 1600} {
			r := newRig(t, width, 600, `{"model":"model/1.0","dialog":`+dialog+`}`)
			testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"))
			testza.AssertLess(t, len(r.w.Renderers()), 40_000)
		}
	}
}

// What a form says to klados, by whom, and that nothing of it stays.
func TestAFormAndItsHost(t *testing.T) {
	r := newRig(t, 600, 700, page(`{"t":"text","k":"9","text":"-"}`))
	var sent []realtime.PanelInput
	r.p.opt.Input = func(in realtime.PanelInput) { sent = append(sent, in) }
	form := func(more string) string {
		return page(formOf("0", more, input("a", "text", `"value":"x"`), input("b", "toggle", "")))
	}
	r.set(form(`"inputRev":0,`))
	r.frames(2)
	r.click("panel:0:b:input")
	testza.AssertLen(t, sent, 1)
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"a": "x", "b": true}}, sent[0])
	r.set(page(`{"t":"form","k":"0","id":"f","state":"pending"}`))
	r.frames(2)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleSwitchToggle, "The b"), "it stays while klados works on all of it")
	r.set(page(`{"t":"text","k":"9","text":"-"}`))
	r.frames(2)
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 2}, sent[1], "it is closed")

	r.set(form(`"inputRev":2,`))
	r.frames(2)
	r.click("panel:0:submit")
	testza.AssertEqual(t, `{"a":"x","b":null}`, strings.Replace(string(r.klados.runs[0].Input), `"b":false`, `"b":null`, 1))
	r.answer(services.ActionResult{Status: services.ActionRefused, Refusal: services.RefusedInput, FieldErrors: map[string]string{"a": "Taken"}, Message: "Not so"})
	testza.AssertTrue(t, r.reads("Taken") && r.reads("Not so"))
	testza.AssertEqual(t, "panel:0:a:input", r.w.FocusID())
	r.click("panel:0:submit")
	r.p.Close()
	r.answer(services.ActionResult{Status: services.ActionRefused, Message: "Too late"})
	shown, _ := r.toasts.list.At(r.now)
	testza.AssertEqual(t, "Go: Too late", shown[0].Text, "nobody sees the form any more")
}

// A dialog that was closed while its submit ran tells of a refusal in a toast.
func TestADialogOutOfSight(t *testing.T) {
	r := newRig(t, 600, 700, page(""))
	hidden, done := false, 0
	r.p.opt.Frame = &Frame{Blocked: func() string { return "" }, Done: func() { done++ }, Hidden: func() bool { return hidden }}
	r.set(`{"model":"model/1.0","dialog":{"title":"D","inputs":[` + input("a", "text", "") + `],"submit":{"t":"action","k":"s","id":"s","label":"Save it","kind":"patch","mutates":true}}}`)
	r.frames(3)
	testza.AssertEqual(t, "panel:dialog:a:input", r.w.FocusID())
	r.click("panel:dialog:forward")
	hidden = true
	r.answer(services.ActionResult{Status: services.ActionRefused, FieldErrors: map[string]string{"a": "Taken"}})
	shown, _ := r.toasts.list.At(r.now)
	testza.AssertEqual(t, "Save it: The a: Taken", shown[0].Text)
	testza.AssertEqual(t, 1, done)
}

// The accessibility tree goes to every program that asks for it.
func TestASecretIsNotInTheTree(t *testing.T) {
	const secret = "hunter2"
	r := newRig(t, 600, 900, page(formOf("0", "", input("a", "text", `"sensitive":true,"value":"`+secret+`"`), input("b", "textarea", `"sensitive":true,"value":"`+secret+`"`),
		input("c", "code", `"language":"yaml","sensitive":true,"value":"`+secret+`"`), input("d", "stringList", `"sensitive":true,"value":["`+secret+`"]`), input("e", "keyValue", `"sensitive":true,"value":{"k":"`+secret+`"}`))))
	tree := func() string { return fmt.Sprintf("%+v", r.desk.nodes) }
	testza.AssertNotContains(t, tree(), secret)
	for _, field := range []string{"a", "b", "c", "d", "e"} {
		r.click("panel:0:" + field + ":eye")
		testza.AssertContains(t, tree(), secret, field)
		r.click("panel:0:" + field + ":eye")
		testza.AssertNotContains(t, tree(), secret, field)
	}
	r.click("panel:0:a:eye")
	r.now = r.now.Add(revealFor + time.Second)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertNotContains(t, tree(), secret, "it hides again by itself")
}

// The states of a form that the models of the suite have none of.
func TestGalleryOfForms(t *testing.T) {
	defer gui.SetTheme(gui.CurrentTheme())
	options := `"options":[{"value":"a","label":"Small nodes","description":"2 cores, 4 GiB"},{"value":"b","label":"Big nodes","description":"32 cores, 128 GiB, only on weekdays and for those who asked"},{"value":"c"}]`
	data := page(formOf("0", `"layout":"grid",`,
		input("name", "text", `"placeholder":"my-app","help":"Lowercase letters, digits and dashes."`), input("count", "number", `"required":true,"value":3`), input("when", "datetime", `"value":"2026-12-20T12:00:00Z"`),
		input("pool", "select", options), input("style", "select", `"style":"segmented","value":"b",`+options), input("sizes", "multiSelect", `"style":"checkboxes","value":["a","c"],`+options), input("agree", "toggle", `"style":"checkbox","value":true`),
		input("off", "text", `"disabled":true,"disabledReason":"Set by the autoscaler","value":"auto"`), input("cert", "file", `"accept":[".pem",".crt"]`), input("hosts", "stringList", `"value":["a.example","b.example"]`), input("spec", "code", `"language":"yaml","value":"a: 1\nb: [x, y]\n"`)))
	for _, width := range []int{280, 1280} {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			gui.SetTheme(theme)
			shoot := func(r *rig, name string) {
				inside(t, r, fmt.Sprintf("%s at %d", name, width))
				r.shoot(fmt.Sprintf("form-%s-%d-%s", name, width, strings.TrimPrefix(theme.Name, "klados-")))
			}
			r := newRig(t, width, 1300, data)
			r.p.opt.Sources.File = func(*gui.Window, []string, int, func(string, []byte, error)) {}
			r.w.InvalidateLayout()
			r.frames(2)
			shoot(r, "open")
			r.click("panel:0:pool:input")
			shoot(r, "choices")
			r.click("panel:0:name:input")
			testza.AssertNoError(t, r.w.TestType("panel:0:name:input", "x"))
			r.click("panel:0:submit")
			r.answer(services.ActionResult{Status: services.ActionRefused, Message: "Nothing of it is right.", FieldErrors: map[string]string{"name": "This name is in use by another app of this cluster.", "count": "Too many.", "sizes": "Choose another.", "hosts": "Not this one."}})
			shoot(r, "refused")
		}
	}
}

// A form that klados fails at keeps what was typed, which can be copied meanwhile.
func TestAFormThatFailsKeepsWhatWasTyped(t *testing.T) {
	r := newRig(t, 600, 700, page(""))
	form := func(help string) string {
		return page(formOf("0", "", input("a", "text", `"help":"`+help+`"`), input("b", "text", "")))
	}
	r.set(form("one"))
	r.frames(2)
	v := r.p.forms["0"]
	v.form.Field("a").Edit(panelview.Draft{Text: "abc"}, true)
	first := v.first
	v.first = nil
	r.w.InvalidateLayout()
	r.frames(3)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"))
	testza.AssertTrue(t, r.p.Typed(), "nobody leaves it unasked")
	r.click("panel:0:copy-typed")
	testza.AssertContains(t, r.done, "copy The a: abc")
	v.first = first
	r.set(form("two"))
	r.frames(2)
	testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"))
	testza.AssertTrue(t, r.reads("abc"))
}
