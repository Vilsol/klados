package builtin

import (
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

func TestTemplates(t *testing.T) {
	for _, p := range Set().Problems {
		t.Errorf("%s:%d:%d %s: %s", p.File, p.Line, p.Column, p.Path, p.Message)
	}
	testza.AssertGreater(t, len(Set().Templates), 0)
	for _, tm := range Set().Templates {
		testza.AssertEqual(t, tm.ID+".yaml", tm.File)
		if tm.Slot != "detailTab" {
			continue
		}
		testza.AssertEqual(t, "detailTab", tm.Slot, tm.File)
		slot := Set().Slots[slices.Index(Set().Templates, tm)]
		testza.AssertFalse(t, slot.Depends, tm.File+": the descriptor says that the tab is there, and its label is in the tab bar before the panel is open")
	}
}

// What a template does besides reading is what the lists in builtin.go say.
func TestTemplatesDoWhatTheyMay(t *testing.T) {
	verbs := map[string]string{"patch": "patch", "delete": "delete", "apply": "create", "saveSettings": ""}
	opens, commands := 0, 0
	var walk func(tm *ui.Template, v any, dialog bool)
	walk = func(tm *ui.Template, v any, dialog bool) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(tm, x, dialog)
			}
		case map[string]any:
			for key, x := range v {
				if verb, writes := verbs[key]; writes && v["label"] != nil {
					testza.AssertTrue(t, Allows(tm.GVR, verb), tm.File+": "+key)
				}
				if p, ok := x.(map[string]any); ok && key == "patch" {
					body, _ := p["body"].(string)
					testza.AssertTrue(t, strings.HasPrefix(body, "{'metadata': {'labels': {") || strings.HasPrefix(body, "{'metadata': {'annotations': {"), tm.File+" patches "+body)
				}
				if name, ok := v["command"].(string); ok && key == "command" {
					mutates, known := Commands[name]
					testza.AssertTrue(t, known && mutates == v["mutates"], tm.File+": "+name)
					testza.AssertTrue(t, !mutates || dialog || v["confirm"] != nil, tm.File+": "+name+" asks nobody")
					commands++
				}
				if name, ok := v["fn"].(string); ok && key == "fn" {
					testza.AssertTrue(t, Functions[name].Name == name, tm.File+": "+name)
				}
				if panel, ok := v["openPanel"].(string); ok && key == "openPanel" {
					opens++
					testza.AssertTrue(t, Opens(panel), tm.File+": "+panel)
				}
				walk(tm, x, dialog || key == "dialogs")
			}
		}
	}
	for _, tm := range Set().Templates {
		walk(tm, tm.Raw, false)
	}
	testza.AssertGreater(t, opens, 0, "the port-forward button of a Service")
	testza.AssertGreater(t, commands, 0, "the drain of a node")
	testza.AssertFalse(t, Allows("core.v1.pods", "delete") || Allows("core.v1.pods", "") || Opens("edit"))
}

// Every template is the panel of a kind, and of that one.
func TestDescriptorsNameTheTemplates(t *testing.T) {
	named := map[string]bool{}
	for _, d := range append(resource.BuiltinDescriptors(), resource.GenerateDescriptor(cluster.APIResource{GVR: "example.com.v1.widgets", Kind: "Widget"})) {
		for _, panel := range d.DetailPanels {
			if tm := Set().Template("detailTab", panel); tm != nil {
				named[panel] = true
				testza.AssertTrue(t, tm.GVR == "*" || tm.GVR == d.GVR(), tm.File+" is not for "+d.GVR())
			}
		}
	}
	for _, tm := range Set().Templates {
		testza.AssertTrue(t, tm.Slot != "detailTab" || named[tm.ID], tm.File+": no descriptor has it in detailPanels")
	}
}
