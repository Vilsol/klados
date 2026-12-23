package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// noteForms has the panels of the create form of the node-annotator example.
type noteForms struct {
	t      *testing.T
	tmpl   *ui.Template
	opened []realtime.PanelRequest
}

type notePanel struct {
	backend.Panel
	of    *noteForms
	forms map[string]ui.FormValues
	see   func(realtime.PanelState)
	rev   uint64
}

func (b *noteForms) OpenPanel(_ context.Context, req realtime.PanelRequest, see func(realtime.PanelState)) backend.Panel {
	b.opened = append(b.opened, req)
	p := &notePanel{of: b, forms: map[string]ui.FormValues{}, see: see}
	p.show()
	return p
}

func (p *notePanel) show() {
	r := ui.Evaluate(context.Background(), p.of.tmpl, &ui.Bindings{Forms: p.forms, Host: ui.Host{GVR: "core.v1.configmaps", Plugin: "node-annotator", Now: time.Unix(0, 0)}})
	testza.AssertEqual(p.of.t, ui.StatusOK, r.Status, r.Message)
	p.rev++
	p.see(realtime.PanelState{Revision: p.rev, Status: realtime.PanelLive, Model: r.JSON})
}

func (p *notePanel) SetInput(in realtime.PanelInput) {
	p.forms[in.Form], _ = p.of.tmpl.UpdateForm("", in.Form, p.forms[in.Form], in.Rev, in.Values)
	p.show()
}

func (p *notePanel) SetHost(realtime.PanelHost) {}
func (p *notePanel) Close()                     {}

func noteTemplate(t *testing.T) *ui.Template {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "examples", "plugin-node-annotator")
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	testza.AssertNoError(t, err)
	var m types.ManifestV1Json
	testza.AssertNoError(t, json.Unmarshal(data, &m))
	tmpl := ui.Load(ui.Input{Dir: dir, Manifest: &m, OwnKey: "nodeAnnotator"}).Template("createForm", "maintenance-note")
	testza.AssertNotNil(t, tmpl)
	return tmpl
}

// A plugin's form in the dialog of a new object: it makes the text, says what is
// wrong with it, and leaves the text to the user who takes it over. What is
// created goes the way of any other object.
func TestCreate_WithAFormOfAPlugin(t *testing.T) {
	u, prod := writer(t, two())
	b := &noteForms{t: t, tmpl: noteTemplate(t)}
	u.client.makerPanel = b.OpenPanel
	u.client.createForms = func(gvr string) []createForm {
		if gvr != "core.v1.configmaps" {
			return nil
		}
		return []createForm{{Plugin: "node-annotator", ID: "maintenance-note", Label: "Maintenance note"}}
	}
	u.press("Escape")
	for _, k := range u.client.sh.Snapshot().Kinds {
		if k.GVR == "core.v1.configmaps" {
			u.client.openDraft(u.w, true, k)
		}
	}
	u.sees("dialog", "New ConfigMap in prod")
	u.sees("button", "Template ConfigMap") // which moves the others
	u.click("button", "Maintenance note, a form of the plugin node-annotator")
	testza.AssertEqual(t, "core.v1.configmaps", b.opened[0].Target.GVR)
	u.sees("group", "Form of the plugin node-annotator")
	u.client.shot("create-form", 1)
	u.until("the YAML of the form", func() bool { u.look(); return strings.Contains(u.manifest(), "name: maintenance") })
	u.misses("button", "Create note")

	u.click("button", "Check, and see what would change")
	u.until("what is wrong", func() bool { u.look(); return strings.Contains(u.outline(), "This field is required.") })
	testza.AssertLen(t, prod.Tries(), 0)

	fill := func(id, text string) {
		t.Helper()
		testza.AssertNoError(t, u.w.TestType(id, text))
		u.settle()
	}
	fill("draft:maker:1:note:input", "Disk is swapped")
	u.until("what was typed", func() bool { u.look(); return strings.Contains(u.manifest(), "note: Disk is swapped") })
	u.client.draft.maker.live.SetInput(realtime.PanelInput{Form: "note", Rev: 9, Values: map[string]any{"namespace": "ns-000"}})
	u.settle()

	u.click("button", "Edit the YAML")
	u.reads("text", "You edit the YAML now, and the form does not change it.", "")
	u.press("Enter", "Up")
	u.types("# mine")
	u.click("button", "Maintenance note, a form of the plugin node-annotator")
	u.sees("text", "Discard what you wrote?")
	u.click("button", "Go on")
	testza.AssertTrue(t, strings.HasPrefix(u.manifest(), "# mine"), u.manifest())
	u.click("button", "Check, and see what would change")
	u.sees("group", "Create 1 object in prod?")
	u.click("button", "Create 1 object")
	u.misses("dialog", "…")
	testza.AssertEqual(t, []string{"POST /api/v1/namespaces/ns-000/configmaps (dry run)"}, prod.Tries())
	testza.AssertEqual(t, []string{"POST /api/v1/namespaces/ns-000/configmaps"}, prod.Writes())
	testza.AssertNil(t, u.client.draft)
}
