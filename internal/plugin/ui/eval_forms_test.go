package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const formSubmit = "\n      submit: {label: Go, patch: {body: \"{'spec': input}\"}}\n"

// formTemplate is a pod's tab with one form f of these inputs.
func formTemplate(t *testing.T, inputs string) *Template {
	t.Helper()
	return resolveTemplate(t, "blocks:\n  - form:\n      id: f\n      inputs:\n"+indentBy(inputs, 8)+formSubmit)
}

func indentBy(s string, n int) string {
	pad := strings.Repeat(" ", n)
	return pad + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n"+pad)
}

func jsonMap(t testing.TB, s string) map[string]any {
	t.Helper()
	var v any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	testza.AssertNoError(t, dec.Decode(&v))
	m, _ := normalise(v).(map[string]any)
	return m
}

// typed evaluates the template as a window that sent values has it.
func typed(t *testing.T, tmpl *Template, values string) *Block {
	t.Helper()
	in := podInputs(map[string]any{"replicas": int64(3), "kinds": []any{"a", "b"}})
	if values != "" {
		in.Forms = map[string]FormValues{"f": {Rev: 7, Values: jsonMap(t, values)}}
	}
	res := Evaluate(context.Background(), tmpl, in)
	if res.Model == nil {
		t.Fatal(res.Message)
	}
	assertValidModel(t, res.JSON)
	return res.Model.Blocks[0]
}

// submitted is the check of the values at the submit.
func submitted(t *testing.T, tmpl *Template, values string) *FormCheck {
	t.Helper()
	in := podInputs(map[string]any{"replicas": int64(3), "kinds": []any{"a", "b"}})
	in.Input = jsonMap(t, values)
	a := resolveIt(t, tmpl, in, "0:submit:go", nil)
	testza.AssertNotNil(t, a.Form)
	return a.Form
}

func problemsOf(b *Block) map[string]string {
	out := map[string]string{}
	for _, in := range b.Inputs {
		if in.Error != "" {
			out[in.ID] = in.Error
		}
	}
	return out
}

func TestForm_ValuesByType(t *testing.T) {
	long := strings.Repeat("x", 1025)
	for _, tc := range []struct{ input, value, want, problem string }{
		{"{type: text}", `"a"`, `"a"`, ""},
		{"{type: text}", `5`, ``, "This is no value for this field."},
		{"{type: text}", `{"a": 1}`, ``, "This is no value for this field."},
		{"{type: text}", `null`, `""`, ""},
		{"{type: text, required: true}", `""`, `""`, "This field is required."},
		{"{type: text}", `"` + long + `"`, `"` + long + `"`, "At most 1,024 characters."},
		{"{type: text, minLength: 2}", `"é"`, `"é"`, "At least 2 characters."},
		{"{type: text, maxLength: 2}", `"éé"`, `"éé"`, ""},
		{"{type: text, pattern: '^v[0-9]+$'}", `"v1"`, `"v1"`, ""},
		{"{type: text, pattern: '^v[0-9]+$'}", `"x"`, `"x"`, "Does not match the pattern ^v[0-9]+$"},
		{"{type: text, format: dns1123Label}", `"a.b"`, `"a.b"`, "Use at most 63 lowercase letters, digits and “-”, starting and ending with a letter or digit."},
		{"{type: number}", `5`, `5`, ""},
		{"{type: number}", `"5"`, ``, "This is no value for this field."},
		{"{type: number}", `1.5`, `1.5`, "Must be a whole number."},
		{"{type: number, min: 2}", `1`, `1`, "Must be at least 2."},
		{"{type: number, max: 2}", `3`, `3`, "Must be at most 2."},
		{"{type: number, required: true}", `null`, `null`, "This field is required."},
		{"{type: quantity, unit: bytes}", `"512Mi"`, `"512Mi"`, ""},
		{"{type: quantity, unit: bytes}", `"512m"`, `"512m"`, "m is a fraction of a byte. Use Mi or M."},
		{"{type: quantity, unit: bytes, max: 1Gi}", `"2Gi"`, `"2Gi"`, "Must be at most 1Gi."},
		{"{type: quantity, unit: cpu}", `"-1"`, `"-1"`, "Must not be negative."},
		{"{type: quantity, unit: cpu}", `"0.0001"`, `"0.0001"`, "CPU cannot be finer than 1m."},
		{"{type: quantity}", `"1e999999999"`, `"1e999999999"`, "Not a quantity. Write a number and a unit, such as 512Mi, 1.5Gi or 100m."},
		{"{type: quantity}", `"` + strings.Repeat("9", 5000) + `"`, `"` + strings.Repeat("9", 5000) + `"`, "Too long."},
		{"{type: duration, max: 1h}", `"90m"`, `"90m"`, "Must be at most 1h."},
		{"{type: duration}", `"1d"`, `"1d"`, "Not a duration. Write it like 30s, 10m or 1h30m."},
		{"{type: datetime, min: \"timestamp('2026-12-20T00:00:00Z')\"}", `"2026-12-19T10:00:00Z"`, `"2026-12-19T10:00:00Z"`, "Must not be before 2026-12-20 00:00 UTC."},
		{"{type: datetime, dateOnly: true}", `"2026-12-19T10:00:00Z"`, `"2026-12-19T10:00:00Z"`, "Not a complete date."},
		{"{type: text, format: url, maxLength: 9000000}", `"https://a/` + strings.Repeat("x", 9000) + `"`, `"https://a/` + strings.Repeat("x", 9000) + `"`, "Too long."},
		{"{type: multiSelect, options: [a, b]}", `[` + strings.Repeat(`"b",`, 10_000) + `"b"]`, ``, "This is no value for this field."},
		{"{type: select, options: [a, b]}", `"a"`, `"a"`, ""},
		{"{type: select, options: [a, b]}", `"c"`, `"c"`, "“c” is no longer available. Choose again."},
		{"{type: select, options: [a, b], allowCustom: true}", `"c"`, `"c"`, ""},
		{"{type: multiSelect, options: [a, b]}", `["a","c"]`, `["a","c"]`, "“c” is no longer available. Choose again."},
		{"{type: multiSelect, options: [a, b], minItems: 2}", `["a"]`, `["a"]`, "Choose at least 2."},
		{"{type: multiSelect, options: [a, b]}", `["a",1]`, ``, "This is no value for this field."},
		{"{type: toggle}", `true`, `true`, ""},
		{"{type: toggle}", `"true"`, ``, "This is no value for this field."},
		{"{type: namespacePicker}", `"Shop"`, `"Shop"`, "“Shop”: Not a namespace's name."},
		{"{type: resourcePicker, gvr: core.v1.pods}", `{"name":"web","namespace":"shop","extra":[1]}`, `{"gvr":"core.v1.pods","name":"web","namespace":"shop"}`, ""},
		{"{type: resourcePicker, gvr: core.v1.pods}", `{"gvr":"core.v1.secrets","name":"web"}`, ``, "This is no value for this field."},
		{"{type: resourcePicker, gvr: core.v1.pods}", `{"name":"../web"}`, `{"gvr":"core.v1.pods","name":"../web"}`, "This is no object's name."},
		{"{type: keyValue, keyFormat: labelKey}", `{"a b":"1"}`, `{"a b":"1"}`, "Key “a b”: Not a label key. Use letters, digits, “-”, “_” and “.”, after a DNS name and “/” if it has a prefix."},
		{"{type: keyValue}", `{"a":1}`, ``, "This is no value for this field."},
		{"{type: stringList, maxItems: 1}", `["a","b"]`, `["a","b"]`, "At most 1 item."},
		{"{type: code}", `"a: 1"`, `"a: 1"`, ""},
		{"{type: file, maxSize: 3}", `"abcd"`, `"abcd"`, "The file is larger than 3 bytes."},
		{"{type: file, as: base64, maxSize: 3}", `"YWJj"`, `"YWJj"`, ""},
		{"{type: file, as: base64}", `"%%%"`, `"%%%"`, "The file did not arrive in one piece. Choose it again."},
	} {
		tmpl := formTemplate(t, "- {id: x, label: X, "+tc.input[1:])
		got := submitted(t, tmpl, `{"x": `+tc.value+`}`)
		eq(t, tc.problem, got.Fields["x"])
		testza.AssertEqual(t, tc.problem == "", got.OK(), tc.input, tc.value)
		if tc.want == "" {
			continue
		}
		eq(t, tc.want, jsonOf(t, got.Values["x"]))
		// The same is said while the user types.
		b := typed(t, tmpl, `{"x": `+tc.value+`}`)
		eq(t, tc.problem, b.Inputs[0].Error)
		testza.AssertEqual(t, 7, *b.InputRev)
	}
}

// A whole number typed into an input for fractions is a double for CEL, which
// does not mix them.
func TestForm_NumbersAreOfTheDeclaredKind(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: a, label: A, type: number, integer: false, validate: [{rule: "input.a * 1.5 < 10.0", message: Too much}]}
- {id: b, label: B, type: number, validate: [{rule: "input.b + 1 < 10", message: Too much}]}`)
	testza.AssertEqual(t, map[string]string{}, problemsOf(typed(t, tmpl, `{"a": 4, "b": 4.0}`)))
	testza.AssertEqual(t, map[string]string{"a": "Too much", "b": "Too much"}, problemsOf(typed(t, tmpl, `{"a": 8, "b": 9}`)))
}

func shownIDs(b *Block) string {
	ids := []string{}
	for _, in := range b.Inputs {
		ids = append(ids, in.ID)
	}
	return strings.Join(ids, " ")
}

func TestForm_WhenHidesAndHiddenIsNull(t *testing.T) {
	// c is written first and reads b, which reads a: a hidden b counts as
	// null for c, whatever was typed into it.
	tmpl := formTemplate(t, `
- {id: c, label: C, type: text, when: "input.b == 'on'"}
- {id: a, label: A, type: toggle}
- {id: b, label: B, type: text, when: input.a}`)
	eq(t, "a", shownIDs(typed(t, tmpl, "")))
	eq(t, "c a b", shownIDs(typed(t, tmpl, `{"a": true, "b": "on", "c": "x"}`)))
	eq(t, "a", shownIDs(typed(t, tmpl, `{"a": false, "b": "on", "c": "x"}`)))
	check := submitted(t, tmpl, `{"a": false, "b": "on", "c": "smuggled"}`)
	testza.AssertTrue(t, check.OK())
	eq(t, `{"a":false,"b":null,"c":null}`, jsonOf(t, check.Values))

	// One that decides about itself, and two about each other, do not flip.
	circle := formTemplate(t, `
- {id: a, label: A, type: text, when: "input.a != 'x' && input.b != 'x'"}
- {id: b, label: B, type: text, when: "input.a != 'y'"}`)
	for values, want := range map[string]string{`{"a":"x","b":""}`: "b", `{"a":"y","b":""}`: "a", `{"a":"","b":"x"}`: "b", `{"a":"","b":""}`: "a b"} {
		for range 3 {
			eq(t, want, shownIDs(typed(t, circle, values)))
		}
	}
}

func TestForm_Defaults(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: num, label: Num, type: number, default: spec.replicas}
- {id: size, label: Size, type: text, default: "'s-' + string(input.num)"}
- {id: labels, label: Labels, type: keyValue, default: "{'a': 1}"}
- {id: bad, label: Bad, type: number, default: "'x'"}`)
	b := typed(t, tmpl, "")
	eq(t, "3 s-3", fmt.Sprint(b.Inputs[0].Value, " ", b.Inputs[1].Value))
	eq(t, `{"a":"1"}`, jsonOf(t, b.Inputs[2].Value))
	eq(t, "error", b.Inputs[3].State)
	testza.AssertContains(t, b.Inputs[3].Error, `the default is "x", which is no value of a number input`)
	testza.AssertEqual(t, 0, *b.InputRev)

	// A default follows what it reads until the window has one of its own. null
	// is one. One of another type, of the template before a reload, is none.
	b = typed(t, tmpl, `{"num": 9}`)
	eq(t, "s-9", b.Inputs[1].Value.(string))
	b = typed(t, tmpl, `{"num": null, "size": "mine"}`)
	testza.AssertNil(t, b.Inputs[0].Value)
	eq(t, "mine", b.Inputs[1].Value.(string))
	b = typed(t, tmpl, `{"num": "nine"}`)
	testza.AssertEqual(t, int64(3), b.Inputs[0].Value)
	eq(t, "", b.Inputs[0].Error)
}

func TestForm_DisabledCountsAsItsDefault(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: auto, label: Auto, type: toggle}
- {id: num, label: Num, type: number, default: spec.replicas, max: 5, disabledWhen: input.auto, disabledReason: Set by the autoscaler}`)
	b := typed(t, tmpl, `{"auto": true, "num": 9}`)
	testza.AssertEqual(t, int64(3), b.Inputs[1].Value)
	eq(t, "Set by the autoscaler", b.Inputs[1].DisabledReason)
	check := submitted(t, tmpl, `{"auto": true, "num": 9}`)
	testza.AssertTrue(t, check.OK())
	eq(t, `{"auto":true,"num":3}`, jsonOf(t, check.Values))
	testza.AssertFalse(t, submitted(t, tmpl, `{"auto": false, "num": 9}`).OK())
}

func TestForm_DependentOptions(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: kind, label: Kind, type: select, options: spec.kinds}
- {id: item, label: Item, type: select, options: "[input.kind + '1', input.kind + '2']"}`)
	b := typed(t, tmpl, `{"kind": "a", "item": "a2"}`)
	eq(t, "a1 a2", b.Inputs[1].Options[0].Value+" "+b.Inputs[1].Options[1].Value)
	eq(t, "", b.Inputs[1].Error)
	b = typed(t, tmpl, `{"kind": "b", "item": "a2"}`)
	eq(t, "“a2” is no longer available. Choose again.", b.Inputs[1].Error)
	eq(t, "a2", b.Inputs[1].Value.(string))
	eq(t, "“z” is no longer available. Choose again.", submitted(t, tmpl, `{"kind": "z", "item": "z1"}`).Fields["kind"])
}

func TestForm_WhatIsLoadingStopsTheSubmit(t *testing.T) {
	tmpl := resolveTemplate(t, `data:
  cm: {lookup: {gvr: core.v1.configmaps, namespace: "'default'", name: "'x'"}}
blocks:
  - form:
      id: f
      inputs:
        - {id: a, label: A, type: select, options: data.cm.names}
        - {id: b, label: B, type: text, validate: [{rule: "input.b in data.cm.names", message: Unknown}]}
        - {id: c, label: C, type: text, when: data.cm.c}`+formSubmit)
	b := typed(t, tmpl, `{"a": "x", "b": "y"}`)
	eq(t, "pending", b.Inputs[0].State)
	eq(t, "", b.Inputs[1].Error)
	eq(t, "pending", b.Inputs[2].State)
	check := submitted(t, tmpl, `{"a": "x", "b": "y"}`)
	testza.AssertEqual(t, map[string]string{"a": "Still loading.", "b": "Something this check needs is still loading.", "c": "Still loading."}, check.Fields)
}

func TestForm_Validate(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - form:
      id: f
      inputs:
        - {id: low, label: Low, type: number, validate: [{rule: "input.low != 7", message: "${input.low} is taken"}, {rule: "input.low < spec.replicas * 10", message: Too many}]}
        - {id: high, label: High, type: number, max: 100}
        - {id: odd, label: Odd, type: text, validate: [{rule: "int(input.odd) > 0", message: Never}]}
      validate:
        - {rule: "input.low < input.high", message: Low must be under high}
        - {rule: "input.low + input.high < 50", message: Too many in all}`+formSubmit)
	b := typed(t, tmpl, `{"low": 7, "high": 200, "odd": "1"}`)
	testza.AssertEqual(t, map[string]string{"low": "7 is taken", "high": "Must be at most 100."}, problemsOf(b))
	testza.AssertLen(t, b.Errors, 0)
	testza.AssertEqual(t, map[string]string{"low": "Too many"}, problemsOf(typed(t, tmpl, `{"low": 30, "high": 40, "odd": "1"}`)))
	b = typed(t, tmpl, `{"low": 29, "high": 28, "odd": "1"}`)
	testza.AssertEqual(t, map[string]string{}, problemsOf(b))
	testza.AssertEqual(t, []string{"Low must be under high", "Too many in all"}, b.Errors)
	testza.AssertEqual(t, []string{"Too many in all"}, submitted(t, tmpl, `{"low": 25, "high": 28, "odd": "1"}`).Errors)
	testza.AssertTrue(t, submitted(t, tmpl, `{"low": 2, "high": 3, "odd": "1"}`).OK())

	// Rules are not asked of a number that is not there; one that fails to
	// say is a no.
	check := submitted(t, tmpl, `{"low": null, "high": 3, "odd": "x"}`)
	eq(t, "", check.Fields["low"])
	testza.AssertContains(t, check.Fields["odd"], "This could not be checked: ")
}

func TestForm_SubmitOfAFieldTheUserDidNotSee(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: a, label: A, type: toggle}
- {id: b, label: B, type: text, when: input.a}`)
	eq(t, "This field was not there when you submitted. Check it.", submitted(t, tmpl, `{"a": true}`).Fields["b"])
	testza.AssertTrue(t, submitted(t, tmpl, `{"a": false, "gone": 1}`).OK())
}

func TestForm_SensitiveStaysOut(t *testing.T) {
	const secret = "hunter2"
	tmpl := formTemplate(t, `
- {id: pw, label: Password, type: text, sensitive: true, minLength: 9, validate: [{rule: "int(input.pw) > 0", message: Weak}]}
- {id: again, label: Again, type: text, sensitive: true, validate: [{rule: "int(input.pw) > 0", message: Not the same}]}
- {id: keys, label: Keys, type: keyValue, sensitive: true, keyFormat: labelKey}
- {id: list, label: List, type: stringList, sensitive: true, itemFormat: dns1123Label}
- {id: pick, label: Pick, type: select, sensitive: true, options: [a]}
- {id: hint, label: Hint, type: text, when: "int(input.pw) > 0"}`)
	in := podInputs(nil)
	in.Forms = map[string]FormValues{"f": {Rev: 1, Values: jsonMap(t, strings.ReplaceAll(`{"pw":"S","again":"S","keys":{"S !":"S"},"list":["S !"],"pick":"S"}`, "S", secret))}}
	res := Evaluate(context.Background(), tmpl, in)
	testza.AssertNotContains(t, string(res.JSON), secret)
	testza.AssertNotContains(t, jsonOf(t, res.Diagnostics), secret)
	testza.AssertLen(t, problemsOf(res.Model.Blocks[0]), 6)

	kept := tmpl.WithoutSecrets("", "f", map[string]any{"pw": secret, "hint": "x"})
	testza.AssertEqual(t, map[string]any{"hint": "x"}, kept)
}

// What a template shows of a sensitive input is that there is one; what it
// decides by it, checks and sends has the value.
func TestForm_SensitiveIsNotShown(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - form:
      id: f
      inputs:
        - {id: pw, label: "Password ${input.pw}", type: text, sensitive: true, help: "${input}", validate: [{rule: "input.pw == 'hunter2'", message: "not ${input.pw}"}]}
        - {id: other, label: Other, type: text, default: "input['p' + 'w']", disabledWhen: "input.pw != 'hunter2'"}
        - {id: list, label: List, type: stringList, sensitive: true}
      submit: {label: "Save ${input.pw}", id: save, confirm: "Save ${input.pw}?", patch: {body: "{'spec': {'pw': input.pw}}"}}
`)
	in := podInputs(nil)
	for _, pw := range []string{"hunter2", "hunter3"} {
		in.Forms = map[string]FormValues{"f": {Rev: 1, Values: map[string]any{"pw": pw, "list": []any{pw}}}}
		res := Evaluate(context.Background(), tmpl, in)
		b := res.Model.Blocks[0]
		testza.AssertNotContains(t, string(res.JSON), "hunter")
		eq(t, "Password •••", b.Inputs[0].Label)
		eq(t, "•••", b.Inputs[1].Value.(string))
		testza.AssertEqual(t, pw != "hunter2", b.Inputs[1].Disabled)
		testza.AssertEqual(t, pw != "hunter2", b.Inputs[0].Error == "not •••")
	}
	in.Input = map[string]any{"pw": "hunter2", "other": "x", "list": []any{}}
	a := resolveIt(t, tmpl, in, "0:submit:save", nil)
	eq(t, "Save •••", a.Label)
	eq(t, `{"spec":{"pw":"hunter2"}}`, jsonOf(t, a.Effect.Patch.Body))
	in.Input["pw"] = ""
	eq(t, "Save ", resolveIt(t, tmpl, in, "0:submit:save", nil).Label)
}

func TestForm_LiveValuesAreThePanels(t *testing.T) {
	tmpl := resolveTemplate(t, `let:
  shown: "'<' + input.search + '>'"
blocks:
  - text: "${let.shown} of ${input.max}"
  - form:
      id: f
      live: true
      inputs:
        - {id: search, label: Search, type: text, default: "'a'"}
        - {id: max, label: Max, type: number, default: size(let.shown)}
`)
	in := podInputs(nil)
	text := func() string { return Evaluate(context.Background(), tmpl, in).Model.Blocks[0].Text }
	eq(t, "<a> of 2", text())
	in.Forms = map[string]FormValues{"f": {Rev: 1, Values: map[string]any{"search": "cc"}}}
	eq(t, "<cc> of 4", text())
	in.Forms = map[string]FormValues{"f": {Rev: 1, Values: map[string]any{"search": []any{"c"}, "max": int64(5)}}}
	eq(t, "<a> of 5", text())
}

// The let of a template is evaluated for its dialogs as well: a live form of the
// panel is there as it is at first, and is no part of what the dialog submits.
func TestForm_LiveOnesOfThePanelInADialog(t *testing.T) {
	tmpl := resolveTemplate(t, `let:
  shown: "spec.kinds.filter(k, k.contains(input.search))"
dialogs:
  scale:
    title: "Of ${size(let.shown)}"
    form: {id: s, inputs: [{id: num, label: Number, type: number, default: size(let.shown)}]}
    submit: {label: Go, patch: {body: "{'spec': {'n': input.num}}"}}
  look:
    title: Look
    blocks:
      - form: {id: own, live: true, inputs: [{id: more, label: More, type: text, default: "'c'"}]}
      - text: "${let.shown.join(', ')}, ${input.more}"
blocks:
  - form: {id: f, live: true, inputs: [{id: search, label: Search, type: text, default: "'a'"}]}
`)
	in := podInputs(map[string]any{"kinds": []any{"a", "ab", "b"}})
	in.Input = map[string]any{"num": int64(5), "search": "b"}
	scale := EvaluateDialog(context.Background(), tmpl, "scale", in)
	testza.AssertEqual(t, 0, len(scale.Diagnostics))
	eq(t, "Of 2", scale.Model.Dialog.Title)
	a, err := ResolveAction(context.Background(), tmpl, "scale", in, "dialog:scale:submit:go", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]any{"num": int64(5)}, a.Effect.Input)
	in.Input = nil
	look := EvaluateDialog(context.Background(), tmpl, "look", in)
	testza.AssertEqual(t, 0, len(look.Diagnostics))
	eq(t, "a, ab, c", look.Model.Dialog.Blocks[1].Text)
}

func TestForm_TwoOfOneIDAreRefused(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - repeat: spec.kinds
    blocks:
      - form: {id: f, inputs: [{id: a, label: A, type: text}], submit: {label: Go, patch: {body: "{'spec': input}"}}}
`)
	items := Evaluate(context.Background(), tmpl, podInputs(map[string]any{"kinds": []any{"a", "b"}})).JSON
	testza.AssertEqual(t, 1, strings.Count(string(items), "the view has more than one form f"))
}

// A long text does not come back with every keystroke, and never costs the form
// its fields.
func TestForm_LargeValues(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: yaml, label: YAML, type: code, validate: [{rule: "input.yaml.contains('kind')", message: Has no kind}]}
- {id: cert, label: Cert, type: file, as: base64}
- {id: name, label: Name, type: text}`)
	in := podInputs(nil)
	in.Forms = map[string]FormValues{"f": {Rev: 1, Values: map[string]any{"yaml": strings.Repeat("a: b\n", 200_000), "cert": strings.Repeat("YWJj", 300_000), "name": "x"}}}
	res := Evaluate(context.Background(), tmpl, in)
	testza.AssertEqual(t, "", res.Message)
	b := res.Model.Blocks[0]
	testza.AssertLen(t, b.Inputs, 3)
	testza.AssertEqual(t, map[string]string{"yaml": "Has no kind"}, problemsOf(b))
	testza.AssertNil(t, b.Inputs[0].Value)
	eq(t, "x", b.Inputs[2].Value.(string))
	testza.AssertLess(t, len(res.JSON), 4096)
}

// A default that does not fit would be an empty field, and submitted as one.
func TestForm_ADefaultThatDoesNotFit(t *testing.T) {
	tmpl := formTemplate(t, `- {id: yaml, label: YAML, type: code, default: spec.text}`)
	in := podInputs(map[string]any{"text": strings.Repeat("a: b\n", 200_000)})
	b := Evaluate(context.Background(), tmpl, in).Model.Blocks[0]
	eq(t, "error", b.Inputs[0].State)
	eq(t, "The value is too large to be shown here.", b.Inputs[0].Error)
}

// Checks are paid for as expressions are: a template cannot make them cost more
// than a panel may.
func TestForm_HostileChecksAreBounded(t *testing.T) {
	var inputs strings.Builder
	for i := range 40 {
		fmt.Fprintf(&inputs, "- {id: i%d, label: I, type: text, maxLength: 9000000, pattern: '(.*a){200}b', validate: [{rule: \"input.i%d.matches('(.*a){200}b')\", message: Bad}]}\n", i, i)
	}
	tmpl := formTemplate(t, inputs.String())
	in := podInputs(nil)
	values := map[string]any{}
	for i := range 40 {
		values[fmt.Sprintf("i%d", i)] = strings.Repeat("a", 200_000)
	}
	in.Forms = map[string]FormValues{"f": {Rev: 1, Values: values}}
	res := Evaluate(context.Background(), tmpl, in)
	testza.AssertTrue(t, res.TooExpensive || len(problemsOf(res.Model.Blocks[0])) == 40)
	testza.AssertNotContains(t, string(res.JSON), "aaaa")
}

func TestForm_ChecksAreCheckedAtLoad(t *testing.T) {
	for input, want := range map[string]string{
		"{id: a, label: A, type: text, pattern: '(a'}":                     "the pattern is no RE2 expression",
		"{id: a, label: A, type: quantity, max: 1XB}":                      "is not a quantity",
		"{id: a, label: A, type: text, sensitive: true, default: \"'x'\"}": "the default of a sensitive input is not used",
	} {
		dir := plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: detailTab\nid: t\nlabel: T\ngvr: core.v1.pods\nblocks:\n  - form:\n      id: f\n      inputs:\n        - " + input + formSubmit})
		testza.AssertContains(t, problemLines(loadPlugin(t, dir, manifest(t, resolveManifest)).Problems), want)
	}
}

// A renderer that lets the user fill in a read-only form has to know which
// inputs the template disables.
func TestForm_ReadOnlyKeepsTheTemplatesReason(t *testing.T) {
	tmpl := formTemplate(t, `
- {id: auto, label: Auto, type: toggle}
- {id: num, label: Num, type: number, disabledWhen: input.auto, disabledReason: Set by the autoscaler}`)
	for values, want := range map[string]string{`{"auto":true}`: "Set by the autoscaler", `{"auto":false}`: "Read-only mode is on for k1"} {
		in := podInputs(nil)
		in.Host.ReadOnly = true
		in.Forms = map[string]FormValues{"f": {Rev: 1, Values: jsonMap(t, values)}}
		num := Evaluate(context.Background(), tmpl, in).Model.Blocks[0].Inputs[1]
		testza.AssertTrue(t, num.Disabled)
		testza.AssertEqual(t, want, num.DisabledReason)
	}
}
