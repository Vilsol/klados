package panelview

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// typist is a user at a form, with a klados that answers when the test says so.
type typist struct {
	*testing.T
	f      *Form
	sent   []map[string]any
	revs   []int
	paused []*func()
}

func (u *typist) host() FormHost {
	return FormHost{
		Send: func(rev int, values map[string]any) { u.revs, u.sent = append(u.revs, rev), append(u.sent, values) },
		After: func(d time.Duration, fn func()) func() {
			u.paused = append(u.paused, &fn)
			return func() { fn = func() {} }
		},
	}
}

// pause is long enough for all that waits for one.
func (u *typist) pause() {
	waiting := u.paused
	u.paused = nil
	for _, fn := range waiting {
		(*fn)()
	}
}

func formModel(t *testing.T, data string) FormModel {
	t.Helper()
	var m model.BlockForm
	doc := map[string]any{}
	testza.AssertNoError(t, json.Unmarshal([]byte(data), &doc))
	doc["t"] = "form"
	b := toBlock(doc, 0)
	m = *b.V.(*model.BlockForm)
	return FormModel{Inputs: Pointers(m.Inputs), Rev: m.InputRev, Errors: m.Errors, ReadOnly: m.ReadOnly}
}

func typing(t *testing.T, data string) *typist {
	u := &typist{T: t}
	u.f = NewForm(formModel(t, data), u.host())
	return u
}

func (u *typist) model(data string) bool { u.Helper(); return u.f.Apply(formModel(u.T, data)) }

func (u *typist) types(id, text string) { u.f.Field(id).Edit(Draft{Text: text}, true) }

func shown(f *Field) string { p, _ := f.Shown(); return p }

func TestFormSendsWhatWasTyped(t *testing.T) {
	u := typing(t, `{"inputs":[{"id":"name","type":"text","label":"Name","value":"web","required":true},{"id":"n","type":"number","label":"N","integer":true,"value":3}],"inputRev":0}`)
	u.types("name", "a")
	u.types("name", "ab")
	testza.AssertLen(t, u.sent, 0, "while they type")
	u.pause()
	testza.AssertEqual(t, []map[string]any{{"name": "ab", "n": float64(3)}}, u.sent)
	testza.AssertFalse(t, u.f.Settled || len(u.revs) != 1)

	u.f.Field("n").Edit(Draft{Text: "4"}, false)
	testza.AssertEqual(t, int64(4), u.sent[1]["n"], "a choice goes at once")
	testza.AssertFalse(t, u.model(`{"inputs":[{"id":"name","type":"text","label":"Name","error":"late"}],"inputRev":1}`), "an answer to older values")
	testza.AssertLen(t, u.f.Fields, 2)
	testza.AssertTrue(t, u.model(`{"inputs":[{"id":"name","type":"text","label":"Name","value":"ab","error":"Taken."},{"id":"n","type":"number","label":"N"}],"inputRev":2}`))
	testza.AssertTrue(t, u.f.Settled)
	testza.AssertEqual(t, "", shown(u.f.Field("name")), "they are still in it")
	u.f.Field("name").Left()
	testza.AssertEqual(t, "Taken.", shown(u.f.Field("name")))
	u.types("name", "abc")
	testza.AssertEqual(t, "", shown(u.f.Field("name")), "it was about another value")
	u.f.Close()
	u.pause()
	testza.AssertEqual(t, []int{1, 2, 3}, u.revs)
	testza.AssertNil(t, u.sent[2], "the form was closed")
}

func TestTheValuesOfAFormAreTheUsers(t *testing.T) {
	const both = `{"id":"name","type":"text","label":"Name","value":"web"},{"id":"n","type":"quantity","label":"N","value":"1e3"}`
	u := typing(t, `{"inputs":[`+both+`]}`)
	testza.AssertEqual(t, map[string]any{"name": "web", "n": "1e3"}, u.f.ShownValues(), "as it came")
	u.model(`{"inputs":[{"id":"name","type":"text","label":"Name","value":"db"}]}`)
	testza.AssertEqual(t, "web", u.f.Field("name").Draft.Text, "the object changed under it")
	testza.AssertEqual(t, map[string]any{"name": "web"}, u.f.ShownValues(), "a hidden one is not submitted")
	testza.AssertLen(t, u.f.Values(), 2, "klados decides which count")
	u.types("name", "mine")
	u.model(`{"inputs":[{"id":"name","type":"text","label":"Name","value":"web","disabled":true,"disabledReason":"Not now"},{"id":"n","type":"quantity","label":"N"}]}`)
	f := u.f.Field("name")
	testza.AssertEqual(t, []string{"web", "Not now"}, []string{f.Draft.Text, f.Reason()}, "what counts")
	testza.AssertEqual(t, "mine", f.Value())
	u.types("name", "no")
	u.model(`{"inputs":[` + both + `]}`)
	testza.AssertEqual(t, []string{"mine", "1"}, []string{u.f.Field("name").Draft.Text, u.f.Field("n").Draft.Text[:1]})
}

func TestAFormThatIsReadOnlyCanBeFilledIn(t *testing.T) {
	const why = `"disabled":true,"disabledReason":"Read-only mode is on"`
	u := typing(t, `{"inputs":[{"id":"a","type":"text","label":"A",`+why+`},{"id":"b","type":"text","label":"B","disabled":true,"disabledReason":"Of no use"}],"readOnly":{"reason":"Read-only mode is on"}}`)
	testza.AssertEqual(t, "Read-only mode is on", u.f.ReadOnly)
	u.types("a", "x")
	u.types("b", "x")
	testza.AssertEqual(t, []string{"x", ""}, []string{u.f.Field("a").Draft.Text, u.f.Field("b").Draft.Text})
	u.pause()
	testza.AssertEqual(t, "x", u.sent[0]["a"])
}

func TestChoicesThatGo(t *testing.T) {
	const options = `"options":[{"value":"a"},{"value":"b"}]`
	u := typing(t, `{"inputs":[{"id":"z","type":"select","label":"Z","value":"a",`+options+`},{"id":"m","type":"multiSelect","label":"M","minItems":2,`+options+`}]}`)
	u.model(`{"inputs":[{"id":"z","type":"select","label":"Z","state":"pending"},{"id":"m","type":"multiSelect","label":"M",` + options + `}]}`)
	f := u.f.Field("z")
	testza.AssertTrue(t, f.Pending && f.Disabled() && len(f.Input.Options) == 2, "it keeps the last ones")
	testza.AssertTrue(t, u.f.Attempt(), "nothing is judged against options that load")
	u.f.Attempted = false
	u.model(`{"inputs":[{"id":"z","type":"select","label":"Z","options":[{"value":"b"}]},{"id":"m","type":"multiSelect","label":"M","minItems":2,` + options + `}]}`)
	testza.AssertEqual(t, "“a” is no longer available. Choose again.", shown(f), "at once")
	testza.AssertEqual(t, []string{"a"}, f.Missing())
	testza.AssertFalse(t, u.f.Attempt())
	f.Choose([]string{"b"})
	testza.AssertTrue(t, u.f.Attempt())
	u.f.Field("m").Choose([]string{"a"})
	testza.AssertEqual(t, "Choose at least 2.", shown(u.f.Field("m")))
	testza.AssertEqual(t, []any{"a"}, u.sent[1]["m"])
}

func TestDrafts(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Riga")
	testza.AssertNoError(t, err)
	row := func(kv ...string) (out Draft) {
		for i := 0; i < len(kv); i += 2 {
			out.Rows = append(out.Rows, Entry{N: i/2 + 1, Key: kv[i], Value: kv[i+1]})
		}
		return out
	}
	for _, c := range []struct {
		input string
		draft Draft
		value any
		wrong string
		row   int
	}{
		{`"type":"text","required":true`, Draft{}, "", "This field is required.", 0},
		{`"type":"text","maxLength":2`, Draft{Text: "žžž"}, "žžž", "At most 2 characters.", 0},
		{`"type":"text","pattern":"^x$"`, Draft{Text: "y"}, "y", "", 0}, // klados checks that
		{`"type":"number","integer":true,"max":10`, Draft{Text: " 12 "}, int64(12), "Must be at most 10.", 0},
		{`"type":"number","integer":true`, Draft{Text: "1.5"}, 1.5, "Must be a whole number.", 0},
		{`"type":"number"`, Draft{Text: "0x10"}, nil, "Not a number.", 0},
		{`"type":"number"`, Draft{Text: "9007199254740993"}, nil, "Too large.", 0},
		{`"type":"number"`, Draft{}, nil, "", 0},
		{`"type":"quantity","unit":"bytes"`, Draft{Text: "512", Part: "Mi"}, "512Mi", "", 0},
		{`"type":"quantity","unit":"bytes"`, Draft{Text: "512m", Part: "Mi"}, "512m", "m is a fraction of a byte. Use Mi or M.", 0},
		{`"type":"quantity","max":"1Gi"`, Draft{Text: "2", Part: "Gi"}, "2Gi", "Must be at most 1Gi.", 0},
		{`"type":"quantity"`, Draft{Text: "5x"}, nil, "Not a quantity. Write a number and a unit, such as 512Mi, 1.5Gi or 100m.", 0},
		{`"type":"duration","min":"1m"`, Draft{Text: "30s"}, "30s", "Must be at least 1m.", 0},
		{`"type":"duration"`, Draft{Text: "1.5d"}, nil, "Days are not supported. Write 36h.", 0},
		{`"type":"duration"`, Draft{Text: "5"}, nil, "Add a unit, such as 5m or 5s.", 0},
		{`"type":"datetime"`, Draft{Text: "2026-12-20", Part: "14:30"}, "2026-12-20T12:30:00Z", "", 0},
		{`"type":"datetime"`, Draft{Text: "2026-03-29", Part: "03:30"}, nil, "The clock skips this time on that day.", 0},
		{`"type":"datetime"`, Draft{Text: "2026-12-20"}, nil, "Add the time.", 0},
		{`"type":"datetime","dateOnly":true`, Draft{Text: "2026-12-20"}, "2026-12-20T00:00:00Z", "", 0},
		{`"type":"resourcePicker","gvr":"core.v1.pods"`, Draft{Refs: []Object{{"shop", "web"}}}, map[string]any{"gvr": "core.v1.pods", "namespace": "shop", "name": "web"}, "", 0},
		{`"type":"resourcePicker","gvr":"core.v1.pods","required":true`, Draft{}, nil, "This field is required.", 0},
		{`"type":"namespacePicker","multi":true`, Draft{List: []string{"shop", "Nope"}}, []any{"shop", "Nope"}, "“Nope”: Not a namespace's name.", 0},
		{`"type":"keyValue"`, row("a", "1", "", ""), map[string]any{"a": "1"}, "", 0},
		{`"type":"keyValue"`, row("a", "1", "a", "2"), map[string]any{"a": "2"}, "The key “a” is there twice.", 2},
		{`"type":"keyValue"`, row("a", "1", "", "2"), map[string]any{"a": "1", "": "2"}, "Add the key.", 2},
		{`"type":"keyValue","keyFormat":"dns1123Label","sensitive":true`, row("a", "1", "B", "2"), map[string]any{"a": "1", "B": "2"}, "Use at most 63 lowercase letters, digits and “-”, starting and ending with a letter or digit.", 2},
		{`"type":"stringList","itemFormat":"email"`, row("", "a@b", "", "x"), []any{"a@b", "x"}, "“x”: Not an email address.", 2},
		{`"type":"file","maxSize":2`, Draft{File: &File{Content: "abc"}}, "abc", "The file is larger than 2 bytes.", 0},
		{`"type":"toggle"`, Draft{On: true}, true, "", 0},
		{`"type":"unheard"`, Draft{Text: "x"}, "x", "", 0},
	} {
		f := NewForm(formModel(t, `{"inputs":[{"id":"x","label":"X",`+c.input+`}]}`), FormHost{After: func(time.Duration, func()) func() { return func() {} }, Zone: zone})
		x := f.Field("x")
		x.Edit(c.draft, true)
		x.Left()
		wrong, at := x.Shown()
		testza.AssertEqual(t, c.value, x.Value(), c.input)
		testza.AssertEqual(t, c.wrong, wrong, c.input)
		testza.AssertEqual(t, c.row, at, c.input)
	}
}

func TestAUnitThatIsTypedMoves(t *testing.T) {
	u := typing(t, `{"inputs":[{"id":"q","type":"quantity","label":"Q","unit":"bytes","value":"1Gi"}]}`)
	u.f.Field("q").Edit(Draft{Text: "512Mi", Part: "Gi"}, true)
	testza.AssertEqual(t, "512Mi", u.f.Field("q").Value())
	u.f.Field("q").Left()
	testza.AssertEqual(t, Draft{Text: "512", Part: "Mi"}, u.f.Field("q").Draft)
}

func TestReadFile(t *testing.T) {
	in := &model.Input{Accept: []string{".pem"}, MaxSize: new(4)}
	file, why := ReadFile(in, "/x/a.PEM", []byte("abc"))
	testza.AssertEqual(t, "", why)
	testza.AssertEqual(t, File{Name: "a.PEM", Content: "abc", Size: 3}, *file)
	for name, want := range map[string]string{"a.txt": "a.txt is not a .pem file.", "b.pem": "b.pem is too large: at most 4 bytes are allowed."} {
		_, why = ReadFile(in, name, []byte("abcde"))
		testza.AssertEqual(t, want, why)
	}
	_, why = ReadFile(in, "a.pem", []byte{0xff})
	testza.AssertEqual(t, "a.pem is not a text file.", why)
	base64 := model.InputAsBase64
	in.As = &base64
	file, _ = ReadFile(in, "a.pem", []byte{0xff})
	testza.AssertEqual(t, "/w==", file.Content)
}

func dialogModel(t *testing.T, data string) *model.Dialog {
	t.Helper()
	m, err := Decode([]byte(`{"dialog":` + data + `}`))
	testza.AssertNoError(t, err)
	return m.Dialog
}

const (
	stepName = `{"id":"name","title":"Name","inputs":[{"id":"name","type":"text","label":"Name","required":true}]}`
	stepSum  = `{"id":"sum","title":"Summary"}`
)

func TestADialogWithSteps(t *testing.T) {
	u := &typist{T: t}
	d := NewDialog(u.host())
	d.Apply(dialogModel(t, `{"title":"Copy","steps":[`+stepName+`,`+stepSum+`],"inputRev":0}`))
	went := []bool{}
	next := func() { d.Next(func(on bool) { went = append(went, on) }) }

	next()
	testza.AssertEqual(t, []bool{false}, went)
	testza.AssertEqual(t, "This field is required.", shown(d.Fields()[0]))
	d.Fields()[0].Edit(Draft{Text: "x"}, true)
	next()
	testza.AssertTrue(t, d.Checking && len(u.sent) == 1, "without waiting for a pause")
	d.Apply(dialogModel(t, `{"title":"Copy","steps":[`+strings.Replace(stepName, `"title"`, `"errors":["Taken."],"title"`, 1)+`,`+stepSum+`],"inputRev":1}`))
	testza.AssertEqual(t, []bool{false, false}, went)
	testza.AssertEqual(t, []string{"Taken."}, d.Errors())

	d.Fields()[0].Edit(Draft{Text: "y"}, true)
	next()
	d.Back() // which does not wait for it
	d.Apply(dialogModel(t, `{"title":"Copy","steps":[`+stepName+`,{"id":"which","title":"Which"},`+stepSum+`],"inputRev":2}`))
	testza.AssertEqual(t, []any{"name", 2}, []any{d.Step().Id, len(went)})
	next()
	testza.AssertEqual(t, "which", d.Step().Id)
	d.Apply(dialogModel(t, `{"title":"Copy","steps":[`+stepName+`,`+stepSum+`],"inputRev":2}`))
	testza.AssertEqual(t, "sum", d.Step().Id, "the one in the place of a step that went")
	testza.AssertTrue(t, d.Last() && d.Dirty())
	d.Back()
	testza.AssertEqual(t, "y", d.Fields()[0].Draft.Text)
}

func TestTheSubmitOfADialog(t *testing.T) {
	u := &typist{T: t}
	d := NewDialog(u.host())
	d.Apply(dialogModel(t, `{"title":"Copy","steps":[`+stepName+`,`+stepSum+`]}`))
	var end func(SubmitEnd)
	var values map[string]any
	done := []bool{}
	submit := func() {
		d.Submit(func(v map[string]any, fn func(SubmitEnd)) { values, end = v, fn }, func(yes bool) { done = append(done, yes) })
	}
	d.show(1)
	submit()
	testza.AssertTrue(t, end == nil && d.Step().Id == "name", "it goes where something is missing")
	d.Fields()[0].Edit(Draft{Text: "x"}, false)
	d.show(1)
	submit()
	submit() // once
	testza.AssertEqual(t, map[string]any{"name": "x"}, values)
	end(SubmitEnd{Refused: &Refusal{Message: "No.", Fields: map[string]string{"name": "Taken.", "gone": "What?"}}})
	testza.AssertEqual(t, "name", d.Step().Id)
	testza.AssertEqual(t, "No. What? Name: Taken.", Wrong(d.Errors(), d.Fields()))
	submit()
	end(SubmitEnd{Uncertain: "Lost."})
	testza.AssertTrue(t, d.Uncertain == "Lost." && d.Dirty())
	submit()
	end(SubmitEnd{Done: &ui.Success{Toast: "Copied", Stay: true}})
	testza.AssertTrue(t, d.Result().Stay && !d.Dirty(), "nothing would be lost")
	testza.AssertEqual(t, []bool{false, false, false, true}, done)
	d.Fields()[0].Edit(Draft{Text: "z"}, false)
	testza.AssertTrue(t, d.Result() == nil && d.Dirty())
}

// What the user put in can be copied, as they wrote it, but for what is sensitive.
func TestTheTextOfAForm(t *testing.T) {
	u := typing(t, `{"inputs": [
		{"t":"input","k":"a","id":"name","type":"text","label":"Name"},
		{"t":"input","k":"b","id":"count","type":"number","label":"Count"},
		{"t":"input","k":"c","id":"token","type":"text","label":"Token","sensitive":true},
		{"t":"input","k":"d","id":"days","type":"multiSelect","label":"Days","options":[{"value":"mon"},{"value":"<tue>"}]},
		{"t":"input","k":"e","id":"spec","type":"code","label":"Spec"},
		{"t":"input","k":"f","id":"rest","type":"text","label":"Rest","value":"as it came"}]}`)
	testza.AssertEqual(t, "", u.f.Text())
	u.types("name", "a \"b\"")
	u.types("count", "12x")
	u.types("token", "hidden")
	u.f.Field("days").Choose([]string{"mon", "<tue>"})
	u.types("spec", "a: 1\nb: 2")
	testza.AssertEqual(t, "Name: a \"b\"\nCount: 12x\nToken: (not copied)\nDays: [\"mon\",\"<tue>\"]\nSpec: \na: 1\nb: 2", u.f.Text())
}
