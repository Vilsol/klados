package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const flowTab = `blocks: [{actions: [{label: Open, dialog: flow}]}]
dialogs:
  flow:
    title: Back up ${metadata.name}
    submit: {label: Create, patch: {body: "{'spec': input}"}}
    steps:
      - id: what
        title: What
        inputs:
          - {id: scope, label: Scope, type: select, options: [all, some], default: "'all'"}
          - {id: name, label: Name, type: text, required: true}
        validate: [{rule: "input.name != 'web' || input.scope == 'some'", message: "${input.name} is taken."}]
      - id: which
        title: Which
        when: input.scope == 'some'
        inputs:
          - {id: names, label: Names, type: stringList, required: true}
          - {id: token, label: Token, type: text, sensitive: true}
        validate: [{rule: size(input.names) < 3, message: At most two.}]
      - id: sum
        title: Summary
        inputs: []
        blocks: [{text: "${input.name}: ${input.names == null ? 'all' : string(size(input.names))} ${input.token}"}]
`

func drawnFlow(t *testing.T, tmpl *Template, values string) *Dialog {
	t.Helper()
	in := podInputs(map[string]any{"n": int64(1)})
	if values != "" {
		in.Forms = map[string]FormValues{"": {Rev: 4, Values: jsonMap(t, values)}}
	}
	res := EvaluateDialog(context.Background(), tmpl, "flow", in)
	if res.Model == nil {
		t.Fatal(res.Message)
	}
	assertValidModel(t, res.JSON)
	return res.Model.Dialog
}

func submittedFlow(t *testing.T, tmpl *Template, values string) *ResolvedAction {
	t.Helper()
	in := podInputs(map[string]any{"n": int64(1)})
	in.Input = jsonMap(t, values)
	a, err := ResolveAction(context.Background(), tmpl, "flow", in, "dialog:flow:submit:create", nil)
	testza.AssertNoError(t, err)
	return a
}

func stepIDs(d *Dialog) string {
	var ids []string
	for _, st := range d.Steps {
		ids = append(ids, st.ID)
	}
	return strings.Join(ids, " ")
}

func TestFlow_AStepThatIsHiddenCountsForNothing(t *testing.T) {
	tmpl := resolveTemplate(t, flowTab)
	d := drawnFlow(t, tmpl, `{"name": "a", "scope": "some", "names": ["x", "y"], "token": "t"}`)
	testza.AssertEqual(t, "what which sum", stepIDs(d))
	testza.AssertEqual(t, 4, *d.InputRev)
	testza.AssertEqual(t, "a: 2 •••", d.Steps[2].Blocks[0].Text)

	d = drawnFlow(t, tmpl, `{"name": "a", "scope": "all", "names": ["x", "y"], "token": "t"}`)
	testza.AssertEqual(t, "what sum", stepIDs(d))
	testza.AssertEqual(t, "a: all ", d.Steps[1].Blocks[0].Text)

	a := submittedFlow(t, tmpl, `{"name": "a", "scope": "all", "names": ["x", "y", "z"], "token": "t"}`)
	testza.AssertTrue(t, a.Form.OK(), "%v", a.Form)
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"name": "a", "scope": "all", "names": nil, "token": nil}}, a.Effect.Patch.Body)
}

// Whether a step is shown may depend on what a later step decides, and on
// itself: what was sent decides then, and nothing flips.
func TestFlow_StepsThatDecideEachOther(t *testing.T) {
	tmpl := resolveTemplate(t, strings.Replace(flowTab, "id: what\n", "id: what\n        when: size(input.?names.orValue([])) != 1\n", 1))
	for values, want := range map[string]string{
		`{"scope": "some", "name": "a", "names": ["x", "y"]}`: "what which sum",
		`{"scope": "some", "name": "a", "names": ["x"]}`:      "which sum",
	} {
		first := stepIDs(drawnFlow(t, tmpl, values))
		for range 5 {
			testza.AssertEqual(t, first, stepIDs(drawnFlow(t, tmpl, values)), values)
		}
		testza.AssertEqual(t, want, first, values)
	}
}

func TestFlow_StepsAreValidated(t *testing.T) {
	tmpl := resolveTemplate(t, flowTab)
	d := drawnFlow(t, tmpl, `{"scope": "some", "names": ["x"]}`)
	testza.AssertEqual(t, "This field is required.", d.Steps[0].Inputs[1].Error)
	testza.AssertLen(t, d.Steps[0].Errors, 0, "not before its inputs are in order")

	d = drawnFlow(t, tmpl, `{"scope": "some", "name": "web", "names": ["x", "y", "z"]}`)
	testza.AssertLen(t, d.Steps[0].Errors, 0)
	testza.AssertEqual(t, []string{"At most two."}, d.Steps[1].Errors)
	d = drawnFlow(t, tmpl, `{"scope": "all", "name": "web"}`)
	testza.AssertEqual(t, []string{"web is taken."}, d.Steps[0].Errors)

	c := submittedFlow(t, tmpl, `{"scope": "some", "name": "web", "names": ["x", "y", "z"], "token": ""}`).Form
	testza.AssertEqual(t, []string{"At most two."}, c.Errors)
	c = submittedFlow(t, tmpl, `{"scope": "some", "name": "", "names": [], "token": ""}`).Form
	testza.AssertEqual(t, map[string]string{"name": "This field is required.", "names": "This field is required."}, c.Fields)
	c = submittedFlow(t, tmpl, `{"scope": "some", "name": "a"}`).Form
	testza.AssertEqual(t, map[string]string{"names": "This field is required.", "token": "This field was not there when you submitted. Check it."}, c.Fields, "a step that the user was not shown")
}

func TestDialog_FormIsValidated(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks: [{actions: [{label: Open, dialog: flow}]}]
dialogs:
  flow:
    title: Scale
    form:
      layout: grid
      inputs: [{id: a, label: A, type: number}, {id: b, label: B, type: number}]
      validate: [{rule: input.a < input.b, message: "${input.a} is not below ${input.b}."}]
    submit: {label: Create, patch: {body: "{'spec': input}"}}
  about: {title: About, blocks: [{text: Hello}]}
`)
	d := drawnFlow(t, tmpl, `{"a": 3, "b": 2}`)
	testza.AssertEqual(t, []string{"3 is not below 2."}, d.Errors)
	testza.AssertEqual(t, "grid", d.Layout)
	testza.AssertEqual(t, "Cancel", d.CancelLabel)
	testza.AssertEqual(t, []string{"3 is not below 2."}, submittedFlow(t, tmpl, `{"a": 3, "b": 2}`).Form.Errors)
	testza.AssertTrue(t, submittedFlow(t, tmpl, `{"a": 1, "b": 2}`).Form.OK())

	about := EvaluateDialog(context.Background(), tmpl, "about", podInputs(nil)).Model.Dialog
	testza.AssertEqual(t, "Close", about.CancelLabel, "there is nothing to cancel")
}

func TestFlow_InputsOfAllStepsHaveIDsOfTheirOwn(t *testing.T) {
	dir := plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: detailTab\nid: t\nlabel: T\ngvr: core.v1.pods\n" + strings.Replace(flowTab, "id: names,", "id: name,", 1)})
	testza.AssertContains(t, problemLines(loadPlugin(t, dir, manifest(t, resolveManifest)).Problems), "two inputs have the id name")
}
