package panelview

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
)

// bench is an Actions with a klados that answers when the test says so, and a
// clock that only the test turns.
type bench struct {
	*Actions
	off      string
	none     bool // no state is on screen
	runs     []services.ActionRequest
	previews []services.ActionRequest
	answers  []func(services.ActionResult, error)
	shown    []func(services.ActionResult, error)
	timers   map[time.Duration][]func()
	did      []string
	toasts   []Toast
}

func newBench() *bench {
	b := &bench{timers: map[time.Duration][]func(){}}
	b.Actions = NewActions(Window{
		Host: b, Do: func(a *model.Action) {
			b.did = append(b.did, string(a.Kind)+" "+Or(a.Url, "")+Or(a.Ref, model.Ref{}).Name)
		},
		Copy: func(s string) { b.did = append(b.did, "copy "+s) },
		Tell: func(t Toast) { b.toasts = append(b.toasts, t) },
		After: func(d time.Duration, fn func()) func() {
			on := true
			b.timers[d] = append(b.timers[d], func() {
				if on {
					fn()
				}
			})
			return func() { on = false }
		},
		Changed: func() {},
	})
	return b
}

func (b *bench) Shown() (services.ActionRequest, bool) {
	return services.ActionRequest{Plugin: "flux", Context: "k1", Revision: 7, TargetUID: "u"}, !b.none
}
func (b *bench) Off() string { return b.off }
func (b *bench) Run(req services.ActionRequest, done func(services.ActionResult, error)) {
	b.runs, b.answers = append(b.runs, req), append(b.answers, done)
}
func (b *bench) Preview(req services.ActionRequest, done func(services.ActionResult, error)) {
	b.previews, b.shown = append(b.previews, req), append(b.shown, done)
}

func (b *bench) turn(d time.Duration) {
	due := b.timers[d]
	b.timers[d] = nil
	for _, fn := range due {
		fn()
	}
}

func (b *bench) answer(res services.ActionResult, err error) { b.answers[len(b.answers)-1](res, err) }

// toast is the last one.
func (b *bench) toast(t *testing.T) Toast {
	t.Helper()
	if len(b.toasts) == 0 {
		t.Fatal("nothing was told")
	}
	return b.toasts[len(b.toasts)-1]
}

var patch = &model.Action{K: "0:suspend", Label: "Suspend", Kind: model.ActionKindPatch, Mutates: true}

func question(danger bool) services.ActionResult {
	return services.ActionResult{Status: services.ActionConfirm, Confirmation: &services.ActionConfirmation{
		ID: "q1", Plugin: "flux", Cluster: "prod", Danger: danger, Target: &ui.Ref{Kind: "Kustomization", Namespace: "flux-system", Name: "apps"},
		Effect: services.ConfirmEffect{Kind: "patch", Text: "Changes spec.suspend.", Count: 1}, PluginTexts: services.PluginTexts{Label: "Suspend", Title: "Sure?"},
	}}
}

// The actions of a view table have one key for all of its rows.
func TestActions_OfARow(t *testing.T) {
	b := newBench()
	one, two := &services.ActionRow{Name: "a", UID: "u1", Version: 3}, &services.ActionRow{Name: "b", UID: "u2", Version: 4}
	b.RunRow(patch, one)
	b.RunRow(patch, one)
	b.RunRow(patch, two)
	testza.AssertLen(t, b.runs, 2)
	testza.AssertEqual(t, *one, *b.runs[0].Row)
	testza.AssertTrue(t, b.RunningRow(patch, one))
	testza.AssertFalse(t, b.Running(patch))
	b.answer(services.ActionResult{Status: services.ActionDone}, nil) // of the last
	testza.AssertFalse(t, b.RunningRow(patch, two))
	testza.AssertTrue(t, b.RunningRow(patch, one))
}

func TestActions_OneClickRunsOnce(t *testing.T) {
	b := newBench()
	b.Actions.Run(patch)
	b.Actions.Run(patch)
	testza.AssertLen(t, b.runs, 1, "a double click is one")
	testza.AssertTrue(t, b.Running(patch))
	testza.AssertEqual(t, "0:suspend", b.runs[0].Action)
	testza.AssertEqual(t, uint64(7), b.runs[0].Revision)
	testza.AssertRegexp(t, `^[A-Za-z0-9_-]{16,64}$`, b.runs[0].Invocation)
	other := *patch
	other.K = "0[u2]:suspend"
	testza.AssertFalse(t, b.Running(&other), "that of another row can run")
	b.answer(services.ActionResult{Status: services.ActionDone, Success: ui.Success{Toast: "Changed apps"}}, nil)
	testza.AssertFalse(t, b.Running(patch))
	testza.AssertEqual(t, "Changed apps", b.toast(t).Text)
	b.Actions.Run(patch)
	testza.AssertNotEqual(t, b.runs[0].Invocation, b.runs[1].Invocation)
}

func TestActions_Off(t *testing.T) {
	b := newBench()
	b.off = "cluster prod is read-only"
	testza.AssertEqual(t, b.off, b.why(patch))
	b.Actions.Run(patch)
	testza.AssertLen(t, b.runs, 0)
	reads := &model.Action{K: "1", Label: "Test", Kind: model.ActionKindCommand}
	testza.AssertEqual(t, "", b.why(reads))
	lying := *patch
	lying.Mutates = false
	testza.AssertEqual(t, b.off, b.why(&lying))
	why := model.ErrorText("no such key")
	state := model.State(Failed)
	testza.AssertEqual(t, "no such key", b.why(&model.Action{Kind: model.ActionKindPatch, State: &state, Error: &why}))
}

// why is that of the Actions, not of the host.
func (b *bench) why(a *model.Action) string { return b.Actions.Off(a) }

func TestActions_WhatNeedsNoServer(t *testing.T) {
	b := newBench()
	ref := &model.Ref{Name: "web"}
	b.Actions.Run(&model.Action{Kind: model.ActionKindOpen, Ref: ref})
	b.Actions.Run(&model.Action{Kind: model.ActionKindExternal, Url: new("https://example.com")})
	b.Actions.Run(&model.Action{Kind: model.ActionKindExternal, Url: new("javascript:alert(1)")})
	b.Actions.Run(&model.Action{Kind: model.ActionKindCopy, Text: new("x")})
	testza.AssertEqual(t, []string{"open web", "external https://example.com", "copy x"}, b.did)
	testza.AssertEqual(t, "Copied", b.toast(t).Text)
	b.Actions.Run(&model.Action{K: "a", Kind: model.ActionKindOpen})
	b.Actions.Run(&model.Action{K: "b", Kind: model.ActionKindOpen, Ref: ref, Confirm: &model.Confirm{}})
	testza.AssertLen(t, b.runs, 2, "without where it leads, or with a question, klados is asked")
	b.none = true
	b.Actions.Run(patch)
	testza.AssertLen(t, b.runs, 2)
}

func TestActions_Question(t *testing.T) {
	b := newBench()
	b.Actions.Run(patch)
	res := question(false)
	res.Confirmation.PluginTexts.TypeToConfirm = "apps"
	b.answer(res, nil)
	q := b.Asking()
	testza.AssertEqual(t, []Fact{{"Change", "Changes spec.suspend."}, {"Object", "Kustomization flux-system/apps"}, {"Cluster", "prod"}, {"Plugin", "flux"}}, q.Facts())
	testza.AssertFalse(t, q.Ready())
	b.Answer(q, true)
	testza.AssertEqual(t, q, b.Asking(), "a yes that is not ready is none")
	q.Typed = "apps"
	b.Answer(q, true)
	testza.AssertNil(t, b.Asking())
	testza.AssertTrue(t, b.Running(patch))
	yes := b.runs[1]
	testza.AssertEqual(t, "q1", yes.Confirms)
	testza.AssertEqual(t, "apps", yes.Typed)
	testza.AssertEqual(t, b.runs[0].Invocation, yes.Invocation, "it is the same click")

	b.answer(services.ActionResult{Status: services.ActionRefused, Refusal: services.RefusedTyped, Message: "type the name"}, nil)
	testza.AssertEqual(t, "type the name", b.Asking().Problem)
	b.Answer(b.Asking(), true)
	another := question(false)
	another.Confirmation.ID = "q2"
	b.answer(another, nil)
	testza.AssertEqual(t, "q2", b.Asking().ID, "a yes is good for its question only")
	b.Answer(b.Asking(), false)
	testza.AssertFalse(t, b.Running(patch))
	testza.AssertLen(t, b.runs, 3)
	testza.AssertLen(t, b.toasts, 0)
}

func TestActions_PreviewOnlyOfAnOpenQuestion(t *testing.T) {
	b := newBench()
	b.Actions.Run(patch)
	res := question(false)
	res.Confirmation.Preview = "show"
	b.answer(res, nil)
	testza.AssertLen(t, b.previews, 0)
	q := b.Asking()
	b.Opened(q)
	b.Actions.Preview(q)
	testza.AssertLen(t, b.previews, 1)
	testza.AssertEqual(t, "q1", b.previews[0].Confirms)
	testza.AssertTrue(t, q.Asking)
	b.shown[0](services.ActionResult{Status: services.ActionRefused, Refusal: services.RefusedBusy, Message: "other previews are still being made"}, nil)
	testza.AssertEqual(t, "other previews are still being made", q.NoPreview)
	b.Actions.Preview(q)
	b.shown[1](services.ActionResult{Status: services.ActionDone, Preview: &services.ActionPreview{Outcome: services.PreviewChecked}}, nil)
	testza.AssertEqual(t, services.PreviewChecked, q.Changes.Outcome)
	testza.AssertEqual(t, "", q.NoPreview)
}

func TestActions_NoAnswerIsSentAgain(t *testing.T) {
	b := newBench()
	lost := errors.New("lost")
	b.Actions.Run(patch)
	b.answer(services.ActionResult{}, lost)
	b.turn(time.Second)
	b.answer(services.ActionResult{}, lost)
	b.turn(3 * time.Second)
	b.turn(stillRunning)
	testza.AssertContains(t, b.toast(t).Text, "is still running")
	b.answer(services.ActionResult{}, lost)
	testza.AssertLen(t, b.runs, 3)
	testza.AssertEqual(t, b.runs[0], b.runs[2])
	told := b.toast(t)
	testza.AssertEqual(t, "Suspend may have taken effect", told.Text)
	testza.AssertEqual(t, "Ask again", told.Button)
	testza.AssertFalse(t, b.Running(patch))
	told.Do()
	testza.AssertEqual(t, b.runs[0], b.runs[3])
	b.answer(services.ActionResult{Status: services.ActionDone}, nil)
	testza.AssertEqual(t, "Suspend: done", b.toast(t).Text)
}

func TestActions_Outcomes(t *testing.T) {
	for _, o := range []struct {
		res           services.ActionResult
		tone, text    string
		details, does string
	}{
		{services.ActionResult{Status: services.ActionSent}, "info", "Suspend: sent. The plugin does not say how it ends.", "", ""},
		{services.ActionResult{Status: services.ActionSent, Success: ui.Success{Toast: "Deleted db (pods). The plugin does not say how it went"}}, "info", "Deleted db (pods). The plugin does not say how it went", "", ""},
		{services.ActionResult{Status: services.ActionRefused, Message: "Read-only mode is on for prod"}, "warn", "Suspend: Read-only mode is on for prod", "", ""},
		{services.ActionResult{Status: services.ActionFailed, Message: "denied\u202e by policy"}, "error", "Suspend: denied by policy", "", ""},
		{services.ActionResult{Status: services.ActionUncertain, Message: "the answer was lost"}, "warn", "Suspend may have taken effect", "the answer was lost", ""},
		{services.ActionResult{Status: "new"}, "warn", "Suspend may have taken effect", "No answer came.", ""},
		{services.ActionResult{Status: services.ActionConfirm}, "warn", "Suspend: the question about it cannot be shown. Nothing was done.", "", ""},
		{services.ActionResult{Status: services.ActionDone, Perform: &ui.Perform{Kind: "external", URL: "https://a.example"}, Success: ui.Success{Then: &ui.Perform{Kind: "open", Ref: &ui.Ref{Name: "job"}}}}, "", "", "", "external https://a.example,open job"},
	} {
		b := newBench()
		b.Actions.Run(patch)
		b.answer(o.res, nil)
		if o.text == "" {
			testza.AssertLen(t, b.toasts, 0)
		} else {
			told := b.toast(t)
			testza.AssertEqual(t, []string{o.tone, o.text, o.details}, []string{told.Tone, told.Text, told.Details})
		}
		testza.AssertEqual(t, o.does, strings.Join(b.did, ","))
	}
}

func TestActions_Undo(t *testing.T) {
	b := newBench()
	b.Actions.Run(patch)
	b.answer(services.ActionResult{Status: services.ActionDone, Undo: &services.ActionUndo{Seconds: 10}}, nil)
	told := b.toast(t)
	testza.AssertEqual(t, "Undo", told.Button)
	testza.AssertEqual(t, 10*time.Second, told.For)
	told.Do()
	told.Do()
	testza.AssertLen(t, b.runs, 2)
	testza.AssertEqual(t, b.runs[0].Invocation, b.runs[1].Undoes)
	testza.AssertNotEqual(t, b.runs[0].Invocation, b.runs[1].Invocation)
	b.answer(question(false), nil)
	testza.AssertNotNil(t, b.Asking(), "what does not bring back what was there is asked about")
	b.Answer(b.Asking(), true)
	b.answer(services.ActionResult{Status: services.ActionDone}, nil)
	testza.AssertEqual(t, "Undo Suspend: done", b.toast(t).Text)
}

func TestActions_ClosingSaysNo(t *testing.T) {
	b := newBench()
	other := *patch
	other.K = "other"
	b.Actions.Run(patch)
	b.answer(question(true), nil)
	b.Actions.Run(&other)
	b.Close()
	testza.AssertNil(t, b.Asking())
	b.answer(question(true), nil)
	testza.AssertNil(t, b.Asking())
	testza.AssertFalse(t, b.Running(&other))
	testza.AssertLen(t, b.runs, 2)
}

func TestToasts(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	var ts Toasts
	for range 6 {
		ts.Tell(now, Toast{Text: "a", For: 10 * time.Second})
	}
	ts.Tell(now, Toast{Text: "b", For: time.Second})
	shown, until := ts.At(now)
	testza.AssertLen(t, shown, maxToasts)
	testza.AssertEqual(t, now.Add(time.Second), until)
	ts.Hold(shown[3], now.Add(900*time.Millisecond))
	ts.Close(shown[0])
	shown, _ = ts.At(now.Add(2 * time.Second))
	testza.AssertLen(t, shown, 3)
	shown, until = ts.At(now.Add(20 * time.Second))
	testza.AssertLen(t, shown, 0)
	testza.AssertTrue(t, until.IsZero())
}

func TestSubmit(t *testing.T) {
	b := newBench()
	a := &model.Action{Id: "scale", K: "0:submit:scale", Label: "Scale", Kind: model.ActionKindPatch, Mutates: true}
	var ends []SubmitEnd
	submit := func() { b.Submit(a, map[string]any{"n": 3}, func(end SubmitEnd) { ends = append(ends, end) }) }
	last := func() SubmitEnd { return ends[len(ends)-1] }

	submit()
	submit() // it runs
	testza.AssertLen(t, b.runs, 1)
	testza.AssertEqual(t, `{"n":3}`, string(b.runs[0].Input))
	b.answer(services.ActionResult{Status: services.ActionRefused, Refusal: services.RefusedInput, FieldErrors: map[string]string{"n": "Too many\u202e."}}, nil)
	testza.AssertEqual(t, Refusal{Fields: map[string]string{"n": "Too many."}}, *last().Refused)
	testza.AssertLen(t, b.toasts, 0, "the form shows it")

	submit()
	b.answer(services.ActionResult{Status: services.ActionConfirm, Confirmation: &services.ActionConfirmation{ID: "q"}}, nil)
	b.Answer(b.Asking(), false)
	testza.AssertEqual(t, SubmitEnd{}, last())
	submit()
	b.answer(services.ActionResult{Status: services.ActionConfirm, Confirmation: &services.ActionConfirmation{ID: "q"}}, nil)
	b.Answer(b.Asking(), true)
	testza.AssertEqual(t, `{"n":3}`, string(b.runs[len(b.runs)-1].Input), "a yes has the values too")
	b.answer(services.ActionResult{Status: services.ActionDone, Success: ui.Success{Toast: "Scaled", Stay: true}}, nil)
	testza.AssertTrue(t, last().Done.Stay)
	testza.AssertEqual(t, "Scaled", b.toast(t).Text)
	submit()
	b.answer(services.ActionResult{Status: services.ActionUncertain, Message: "the answer was lost"}, nil)
	testza.AssertEqual(t, "the answer was lost", last().Uncertain)

	n := len(b.runs)
	b.off = "read-only"
	submit()
	testza.AssertEqual(t, "read-only", last().Refused.Message)
	b.off, b.none = "", true
	submit()
	testza.AssertContains(t, last().Refused.Message, "Nothing was sent")
	testza.AssertLen(t, b.runs, n)
}

// What follows an action goes with the click: the user is asked for both at once, and
// told of each.
func TestActions_WhatFollows(t *testing.T) {
	b := newBench()
	both := *patch
	both.Target = &model.Ref{Name: "infra", Gvr: new("source.toolkit.fluxcd.io.v1.gitrepositories")}
	both.Then = &model.Action{K: "0:suspend:then:own", Label: "Own", Kind: model.ActionKindPatch, Mutates: true, Target: &model.Ref{Name: "apps", Gvr: new("x.v1.kustomizations")}}
	testza.AssertEqual(t, "Changes gitrepositories infra and then kustomizations apps at once", ChangesAtOnce(&both))
	both.Then.Asks = new(true)
	testza.AssertEqual(t, "", ChangesAtOnce(&both))
	both.Then.Asks, both.Then.Confirm = nil, &model.Confirm{Title: "Sure?"}
	testza.AssertEqual(t, "", ChangesAtOnce(&both))

	b.Actions.Run(&both)
	asks := question(false)
	asks.Confirmation.Then = []services.ConfirmStep{{Target: &ui.Ref{Kind: "Pod", Name: "web"}, Effect: services.ConfirmEffect{Kind: "delete", Text: "Deletes it."}}}
	b.answer(asks, nil)
	q := b.Asking()
	testza.AssertEqual(t, "Change Kustomization flux-system/apps, then delete Pod web?", q.Title())
	testza.AssertEqual(t, []Fact{{"Change", "Changes spec.suspend."}, {"Object", "Kustomization flux-system/apps"}, {"Then", "Deletes it."}, {"Object", "Pod web"}, {"Cluster", "prod"}, {"Plugin", "flux"}}, q.Facts())
	b.Answer(q, true)
	first := b.runs[1]
	b.answer(services.ActionResult{Status: services.ActionDone, Undo: &services.ActionUndo{Seconds: 10}, Success: ui.Success{Toast: "Changed apps", Next: "0:suspend:then:own"}}, nil)
	testza.AssertEqual(t, "Changed apps", b.toast(t).Text)
	undo := b.toast(t).Do
	next := b.runs[2]
	testza.AssertEqual(t, []string{first.Invocation, "0:suspend:then:own", ""}, []string{next.After, next.Action, next.Confirms})
	testza.AssertNotEqual(t, first.Invocation, next.Invocation)
	testza.AssertTrue(t, b.Running(&both), "the click is under way until all is done")
	b.answer(services.ActionResult{Status: services.ActionRefused, Message: "Changed apps. What was to follow was not done: no"}, nil)
	testza.AssertFalse(t, b.Running(&both))
	testza.AssertEqual(t, "Suspend: Changed apps. What was to follow was not done: no", b.toast(t).Text)
	undo()
	testza.AssertEqual(t, first.Invocation, b.runs[3].Undoes, "each has an undo of its own")
}

func TestActions_ForManyRows(t *testing.T) {
	b := newBench()
	rows := []services.ActionRow{{Key: "a"}, {Key: "b"}}
	b.RunRows(patch, rows)
	testza.AssertEqual(t, rows, b.runs[0].Rows)
	asks := question(false)
	asks.Confirmation.Effect.Count, asks.Confirmation.Objects = 2, []string{"Pod a", "Pod b"}
	asks.Confirmation.LeftOut = []services.ConfirmLeave{{Row: "Pod c", Why: "It is off"}}
	b.answer(asks, nil)
	q := b.Asking()
	testza.AssertEqual(t, "Change 2 objects?", q.Title())
	testza.AssertEqual(t, []Fact{{"Change", "Changes spec.suspend."}, {"Objects", "Pod a, Pod b"}, {"Left out", "Pod c (It is off)"}}, q.Facts()[:3])
	b.Answer(q, true)
	testza.AssertEqual(t, rows, b.runs[1].Rows)
}
