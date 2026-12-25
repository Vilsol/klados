package panelview

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
)

// ActionHost is all that the actions of a panel need of klados. It is called on
// the UI goroutine and answers there, later and once.
type ActionHost interface {
	// Shown is a click on the state on screen, but for what was clicked: the
	// panel, its revision and target. False while there is no state.
	Shown() (services.ActionRequest, bool)
	// Off says why nothing can change this cluster, "" if something can.
	Off() string
	// Run is PluginService.RunAction, and Preview PreviewAction. An error says
	// nothing about what happened: the same request, which is the same click,
	// is sent again.
	Run(req services.ActionRequest, done func(services.ActionResult, error))
	Preview(req services.ActionRequest, done func(services.ActionResult, error))
}

// Toast is news for the user, wherever they are by now.
type Toast struct {
	Tone          string // of the model
	Text, Details string
	For           time.Duration
	// Button does Do, and closes the toast.
	Button string
	Do     func()
}

// Window is what a panel's actions need of the window.
type Window struct {
	// Host is nil where nothing can be asked of klados.
	Host ActionHost
	// Do does what a window does by itself: open, navigate, external, dialog,
	// openPanel. Nil: they are not drawn.
	Do   func(*model.Action)
	Copy func(text string)
	Tell func(Toast)
	// After runs fn on the UI goroutine after a while, unless stopped.
	After func(d time.Duration, fn func()) (stop func())
	// Changed: something here has to be drawn again.
	Changed func()
	// Close is what an action does that ends what it is in, nil for nothing.
	Close func()
}

// Refusal is why a submit was not done: Message for all of it, Fields by input.
type Refusal struct {
	Message string
	Fields  map[string]string
}

// SubmitEnd is how a submit ended. None of them: the user said no.
type SubmitEnd struct {
	Done    *ui.Success
	Refused *Refusal
	// Uncertain is what is known of one that may have taken effect.
	Uncertain string
}

const (
	stillRunning = 15 * time.Second
	shortToast   = 5 * time.Second
	longToast    = 10 * time.Second
)

// retries are the waits before an unanswered click is sent again, which runs
// nothing twice.
var retries = []time.Duration{time.Second, 3 * time.Second}

// Actions runs those of a panel: never one twice at a time, asks what klados
// asks, and tells how it ended (PLUGIN_UI.md 4.10.3, 4.10.5). What runs when
// the panel closes goes on, and its toast still comes.
type Actions struct {
	w       Window
	running map[string]bool
	asked   []*Question
	closed  bool
}

// NewActions is that of one panel.
func NewActions(w Window) *Actions { return &Actions{w: w, running: map[string]bool{}} }

// local is what the window does by itself; everything else klados does.
var local = []model.ActionKind{
	model.ActionKindOpen, model.ActionKindNavigate, model.ActionKindCopy, model.ActionKindExternal, model.ActionKindDialog, model.ActionKindOpenPanel,
}

// needsHost: the action does something there, or klados asks first, or the
// model lacks where it leads.
func needsHost(a *model.Action) bool {
	return !slices.Contains(local, a.Kind) || a.Confirm != nil ||
		a.Kind == model.ActionKindOpen && a.Ref == nil || a.Kind == model.ActionKindNavigate && a.Navigate == nil ||
		a.Kind == model.ActionKindCopy && a.Text == nil || a.Kind == model.ActionKindExternal && a.Url == nil
}

// Can says whether anything here runs the action; without it its control is
// not drawn.
func (r *Actions) Can(a *model.Action) bool {
	if needsHost(a) {
		return r.w.Host != nil
	}
	return r.w.Do != nil
}

// Off says why the action cannot be run now, "" if it can.
func (r *Actions) Off(a *model.Action) string {
	if why := whyOff(a); why != "" {
		return why
	}
	if a.Mutates || a.Kind == model.ActionKindPatch || a.Kind == model.ActionKindApply || a.Kind == model.ActionKindDelete {
		if r.w.Host != nil {
			return r.w.Host.Off()
		}
	}
	return ""
}

func whyOff(a *model.Action) string {
	why := ""
	switch state := string(Or(a.State, "")); {
	case a.Kind == model.ActionKindExternal && (!Or(a.Safe, true) || a.Url != nil && !WebURL(*a.Url)):
		return "Not a web address: " + Plain(Or(a.Url, ""))
	case Or(a.Disabled, false):
		why = Plain(Or(a.DisabledReason, ""))
	case state == Failed, state == Unavailable:
		why = Plain(string(Or(a.Error, "")))
	default:
		return ""
	}
	if why == "" {
		return "Not available now"
	}
	return why
}

// ChangesAtOnce is klados' word on an action that changes a cluster and has no
// question of its own, "" for the others. The web app has the same
// (actions/state.ts).
func ChangesAtOnce(a *model.Action) string {
	what := ""
	for step := a; step != nil; step = step.Then {
		if !step.Mutates || step.Confirm != nil || whyOff(step) != "" {
			return ""
		}
		if what != "" {
			what += " and then "
		}
		if t := step.Target; t != nil && t.Name != "" {
			gvr := Or(t.Gvr, "")
			what += strings.TrimSpace(Plain(gvr[strings.LastIndexByte(gvr, '.')+1:]) + " " + Plain(t.Name))
		} else {
			what += "the cluster"
		}
	}
	if a.Kind == model.ActionKindCommand {
		return "The plugin's program may change " + what + " at once"
	}
	return "Changes " + what + " at once"
}

// Running says whether that action of that row, which its key names, is under
// way, a question about it included.
func (r *Actions) Running(a *model.Action) bool { return r.RunningRow(a, nil) }

// RunningRow is Running for a row of a view table, whose actions have one key for
// all rows.
func (r *Actions) RunningRow(a *model.Action, row *services.ActionRow) bool {
	return r.running[clickKey(a, row)]
}

func clickKey(a *model.Action, row *services.ActionRow) string {
	if row == nil {
		return string(a.K)
	}
	return string(a.K) + " " + row.UID
}

// Busy says whether any is.
func (r *Actions) Busy() bool { return len(r.running) > 0 }

// click is one from the user, to its end.
type click struct {
	label, key string
	first      services.ActionRequest
	// done is told how a submit ended.
	done func(SubmitEnd)
}

// Run does what the user chose.
func (r *Actions) Run(a *model.Action) { r.RunRow(a, nil) }

// RunRow is Run for a row of a view table.
func (r *Actions) RunRow(a *model.Action, row *services.ActionRow) { r.run(a, row, nil) }

// RunRows is Run for the selected rows of a table.
func (r *Actions) RunRows(a *model.Action, rows []services.ActionRow) { r.run(a, nil, rows) }

func (r *Actions) run(a *model.Action, row *services.ActionRow, rows []services.ActionRow) {
	if r.Off(a) != "" || r.RunningRow(a, row) || !r.Can(a) {
		return
	}
	if !needsHost(a) {
		r.perform(a)
		return
	}
	req, ok := r.w.Host.Shown()
	if !ok {
		return
	}
	req.Invocation, req.Action, req.Row, req.Rows = rand.Text(), string(a.K), row, rows
	r.start(&click{label: Plain(Head(a.Label, 80)), key: clickKey(a, row), first: req})
}

// Submit runs the action of a form with its values. What klados refuses is the
// form's to show; the rest is told as of every action.
func (r *Actions) Submit(a *model.Action, values map[string]any, done func(SubmitEnd)) {
	if r.Running(a) {
		return
	}
	refuse := func(why string) { done(SubmitEnd{Refused: &Refusal{Message: why}}) }
	if why := r.Off(a); why != "" {
		refuse(why)
		return
	}
	var req services.ActionRequest
	ok := false
	if r.w.Host != nil {
		req, ok = r.w.Host.Shown()
	}
	if !ok {
		refuse("There is nothing here now that this could be done to. Nothing was sent.")
		return
	}
	input, err := json.Marshal(values)
	if err != nil {
		refuse(err.Error())
		return
	}
	req.Invocation, req.Action, req.Input = rand.Text(), string(a.K), input
	r.start(&click{label: Plain(Head(a.Label, 80)), key: string(a.K), first: req, done: done})
}

func (r *Actions) start(c *click) {
	r.running[c.key] = true
	r.w.Changed()
	r.send(c, c.first, nil)
}

func (r *Actions) end(c *click, how SubmitEnd) {
	delete(r.running, c.key)
	if c.done != nil {
		c.done(how)
	}
	r.w.Changed()
}

// ended is how a submit ended that klados answered.
func (c *click) ended(res *services.ActionResult) (how SubmitEnd) {
	switch res.Status {
	case services.ActionDone, services.ActionSent, services.ActionRunning:
		how.Done = &res.Success
	case services.ActionRefused, services.ActionFailed:
		how.Refused = &Refusal{Message: Plain(res.Message), Fields: map[string]string{}}
		for id, text := range res.FieldErrors {
			how.Refused.Fields[id] = Plain(text)
		}
		if res.Message == "" && len(res.FieldErrors) == 0 {
			how.Refused.Message = c.label + ": not done"
		}
	case services.ActionConfirm:
	default:
		if how.Uncertain = Plain(res.Message); how.Uncertain == "" {
			how.Uncertain = noAnswer
		}
	}
	return how
}

const noAnswer = "No answer came."

// send asks klados, for a yes to q if there is one, and goes on with what it
// says.
func (r *Actions) send(c *click, req services.ActionRequest, q *Question) {
	stop := r.w.After(stillRunning, func() {
		r.w.Tell(Toast{Tone: "info", Text: c.label + " is still running (" + c.first.Invocation + ")", For: shortToast})
	})
	r.answered(req, retries, func(res services.ActionResult, err error) {
		stop()
		switch {
		case err != nil:
			r.end(c, SubmitEnd{Uncertain: noAnswer})
			r.w.Tell(Toast{Tone: "warn", Text: c.label + " may have taken effect", Details: noAnswer, For: longToast, Button: "Ask again", Do: func() {
				if !r.running[c.key] {
					r.running[c.key] = true
					r.send(c, req, q)
					r.w.Changed()
				}
			}})
		case res.Status == services.ActionConfirm && res.Confirmation != nil:
			r.ask(&Question{ActionConfirmation: *res.Confirmation, click: c})
		case res.Status == services.ActionRefused && res.Refusal == services.RefusedTyped && q != nil:
			q.Problem = Plain(res.Message)
			r.ask(q)
		case res.Status == services.ActionDone && res.Success.Next != "":
			// The user agreed to it with the first.
			r.report(c, &res)
			next := *c
			next.first.Invocation, next.first.Action, next.first.After = rand.Text(), res.Success.Next, c.first.Invocation
			r.send(&next, next.first, nil)
		default:
			how := c.ended(&res)
			r.end(c, how)
			if c.done == nil || how.Refused == nil {
				r.report(c, &res)
			}
		}
	})
}

// answered gives the answer to a request, which is sent again while none comes.
func (r *Actions) answered(req services.ActionRequest, waits []time.Duration, done func(services.ActionResult, error)) {
	r.w.Host.Run(req, func(res services.ActionResult, err error) {
		if err == nil || len(waits) == 0 {
			done(res, err)
			return
		}
		r.w.After(waits[0], func() { r.answered(req, waits[1:], done) })
	})
}

func (r *Actions) report(c *click, res *services.ActionResult) {
	message := func(or string) string {
		if res.Message == "" {
			return or
		}
		return Plain(res.Message)
	}
	switch res.Status {
	case services.ActionDone:
		if res.Perform != nil {
			r.perform(performed(c, res.Perform))
		}
		if text := res.Success.Toast; text != "" || res.Perform == nil {
			toast := Toast{Tone: "ok", Text: Plain(text), For: shortToast}
			if text == "" {
				toast.Text = c.label + ": done"
			}
			if res.Undo != nil {
				toast.For, toast.Button, toast.Do = time.Duration(res.Undo.Seconds)*time.Second, "Undo", func() { r.undo(c) }
			}
			r.w.Tell(toast)
		}
		if res.Success.Close && c.done == nil && r.w.Close != nil {
			r.w.Close()
		}
		if res.Success.Then != nil {
			r.perform(performed(c, res.Success.Then))
		}
	case services.ActionSent:
		text := Plain(res.Success.Toast) // what klados saw it do until now
		if text == "" {
			text = c.label + ": sent. The plugin does not say how it ends."
		}
		r.w.Tell(Toast{Tone: "info", Text: text, For: shortToast})
	case services.ActionRunning: // the window shows the operation, and how it ends
	case services.ActionRefused:
		r.w.Tell(Toast{Tone: "warn", Text: c.label + ": " + message("not allowed"), For: longToast})
	case services.ActionFailed:
		r.w.Tell(Toast{Tone: "error", Text: c.label + ": " + message("failed"), For: longToast})
	case services.ActionConfirm:
		r.w.Tell(Toast{Tone: "warn", Text: c.label + ": the question about it cannot be shown. Nothing was done.", For: longToast})
	default:
		r.w.Tell(Toast{Tone: "warn", Text: c.label + " may have taken effect", Details: message(noAnswer), For: longToast})
	}
}

// undo reverts a click, as one of its own.
func (r *Actions) undo(c *click) {
	req := c.first
	req.Undoes, req.Invocation = c.first.Invocation, rand.Text()
	if key := "undo " + req.Undoes; !r.running[key] {
		r.start(&click{label: "Undo " + c.label, key: key, first: req})
	}
}

// performed is what klados tells the window to do, as an action of a model.
func performed(c *click, p any) *model.Action {
	var doc map[string]any
	if data, err := json.Marshal(p); err == nil {
		_ = json.Unmarshal(data, &doc)
	}
	a := &model.Action{Label: c.label, K: model.Key(c.key)}
	doc["label"], doc["k"] = a.Label, c.key
	fill(reflect.ValueOf(a).Elem(), doc, 0)
	return a
}

// perform is what the window does by itself.
func (r *Actions) perform(a *model.Action) {
	switch {
	case whyOff(a) != "":
	case a.Kind == model.ActionKindCopy:
		r.w.Copy(Or(a.Text, ""))
		r.w.Tell(Toast{Tone: "ok", Text: "Copied", For: shortToast})
	case r.w.Do != nil:
		r.w.Do(a)
	}
}

// Question is what klados asks before it does something. What it embeds is
// klados' word, but for PluginTexts.
type Question struct {
	services.ActionConfirmation
	// Typed is what the user typed so far, Problem why the last yes was not
	// taken.
	Typed, Problem string
	// Asking: the preview is on its way. Changes is it, and NoPreview why there
	// is none.
	Asking    bool
	Changes   *services.ActionPreview
	NoPreview string
	// Read: it has been on the screen for as long as it takes to read it. Until
	// then a yes is the second of two clicks, or a key that was still down.
	Read bool

	click *click
}

// Ready says whether what has to be typed is.
func (q *Question) Ready() bool {
	return q.PluginTexts.TypeToConfirm == "" || q.Typed == q.PluginTexts.TypeToConfirm
}

// Fact is a line of what klados knows of what it will do.
type Fact struct{ Name, Text string }

// Facts are klados' own words about it, all of which have to be shown.
func (q *Question) Facts() []Fact {
	out := []Fact{{"Change", Plain(q.Effect.Text)}}
	if len(q.Objects) > 0 {
		names := make([]string, len(q.Objects))
		for i, name := range q.Objects {
			names[i] = Plain(name)
		}
		out = append(out, Fact{"Objects", strings.Join(names, ", ")})
	} else {
		out = append(out, Fact{"Object", q.object()})
	}
	left := make([]string, len(q.LeftOut))
	for i, l := range q.LeftOut {
		left[i] = Plain(l.Row) + " (" + Plain(l.Why) + ")"
	}
	out = append(out, Fact{"Left out", strings.Join(left, "; ")})
	for _, step := range q.Then {
		out = append(out, Fact{"Then", Plain(step.Effect.Text)}, Fact{"Object", nameOf(step.Target)})
	}
	out = append(out, Fact{"Cluster", Plain(q.Cluster)})
	if !q.Own() {
		out = append(out, Fact{"Plugin", Plain(q.Plugin)})
	}
	return slices.DeleteFunc(out, func(f Fact) bool { return f.Text == "" })
}

// object is what it happens to, "" if klados does not know.
func (q *Question) object() string {
	if n := q.Effect.Count; n > 1 {
		return fmt.Sprintf("%d objects", n)
	}
	return nameOf(q.Target)
}

func nameOf(t *ui.Ref) string {
	if t == nil {
		return ""
	}
	// The words of klados are not to be moved about by what a name holds.
	return strings.TrimSpace(kindOfRef(t.Kind, t.GVR) + " " + strings.TrimPrefix(Plain(t.Namespace)+"/"+Plain(t.Name), "/"))
}

// Own: it is of a template of klados' own, which speaks for klados.
func (q *Question) Own() bool { return q.Plugin == ui.App }

// Title is the question in klados' words.
func (q *Question) Title() string {
	if q.Own() {
		return Plain(q.PluginTexts.Title)
	}
	if object := q.object(); object != "" && q.Verb() != "Run" {
		title := q.Verb() + " " + object
		for _, step := range q.Then {
			title += ", then " + strings.ToLower(verb(step.Effect)) + " " + nameOf(step.Target)
		}
		return title + "?"
	}
	return "Let the plugin " + Plain(q.Plugin) + " do this?"
}

func kindOfRef(kind, gvr string) string {
	if kind == "" {
		return Plain(gvr)
	}
	return Plain(kind)
}

// Verb is the word of klados for a yes.
func (q *Question) Verb() string {
	if q.Own() {
		return Plain(q.PluginTexts.Label)
	}
	return verb(q.Effect)
}

func verb(e services.ConfirmEffect) string {
	switch {
	case e.Kind == "delete":
		return "Delete"
	case e.Creates:
		return "Create"
	case e.Kind == "command":
		return "Run"
	case e.Kind == "patch", e.Kind == "apply":
		return "Change"
	}
	return "Continue"
}

func (r *Actions) ask(q *Question) {
	if r.closed {
		r.end(q.click, SubmitEnd{})
		return
	}
	r.asked = append(r.asked, q)
	r.w.Changed()
}

// Asking is the question to put to the user now, nil for none.
func (r *Actions) Asking() *Question {
	if len(r.asked) == 0 {
		return nil
	}
	return r.asked[0]
}

// Opened: the question is on the screen, and its preview is asked for if the
// template wants one.
func (r *Actions) Opened(q *Question) {
	if q.ActionConfirmation.Preview == "show" && q.Changes == nil {
		r.Preview(q)
	}
}

// Preview asks what would change.
func (r *Actions) Preview(q *Question) {
	if q.Asking {
		return
	}
	q.Asking, q.NoPreview = true, ""
	req := q.click.first
	req.Confirms = q.ID
	r.w.Host.Preview(req, func(res services.ActionResult, err error) {
		q.Asking, q.Changes = false, res.Preview
		if q.Changes == nil {
			if q.NoPreview = Plain(res.Message); err != nil || q.NoPreview == "" {
				q.NoPreview = noAnswer
			}
		}
		r.w.Changed()
	})
	r.w.Changed()
}

// Answer is the user's yes or no to the question they were asked.
func (r *Actions) Answer(q *Question, yes bool) {
	i := slices.Index(r.asked, q)
	if i < 0 || yes && !q.Ready() {
		return
	}
	r.asked = slices.Delete(r.asked, i, i+1)
	if !yes {
		r.end(q.click, SubmitEnd{})
		return
	}
	req := q.click.first
	req.Confirms, req.Typed = q.ID, q.Typed
	r.send(q.click, req, q)
	r.w.Changed()
}

// Close is a no to all questions: nobody can see any more what they are about.
func (r *Actions) Close() {
	r.closed = true
	for len(r.asked) > 0 {
		r.Answer(r.asked[0], false)
	}
}
