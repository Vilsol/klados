package panelview

import (
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// Dialog is an open dialog of a template (PLUGIN_UI.md 4.9): what was typed, the
// step shown, and how its submit ended. All steps are one form, and which one is
// shown is known only here. The model may come and go; this stays.
type Dialog struct {
	Form *Form
	// Model is the newest that answers what was typed.
	Model *model.Dialog
	// Checking: Next waits for klados' word on the step. Running: the submit was
	// sent.
	Checking, Running bool
	// Uncertain is what is known of a submit that may have taken effect.
	Uncertain string

	result *ui.Success
	at     string
	was    int // where the step stands, for one that is not there any more
	tried  map[string]bool
	sent   int // the edits that the last submit had
	wait   int
}

// NewDialog has nothing until Apply.
func NewDialog(host FormHost) *Dialog {
	return &Dialog{Form: NewForm(FormModel{}, host), tried: map[string]bool{}}
}

// Pointers to the inputs of a model.
func Pointers(inputs []model.Input) []*model.Input {
	out := make([]*model.Input, len(inputs))
	for i := range inputs {
		out[i] = &inputs[i]
	}
	return out
}

// Apply takes a new model.
func (d *Dialog) Apply(m *model.Dialog) {
	inputs := Pointers(m.Inputs)
	for i := range m.Steps {
		inputs = append(inputs, Pointers(m.Steps[i].Inputs)...)
	}
	before := d.Model
	if d.Model = m; !d.Form.Apply(FormModel{Inputs: inputs, Rev: m.InputRev, Errors: m.Errors, ReadOnly: m.ReadOnly}) && before != nil {
		d.Model = before
	}
}

// Index is where the step stands that is shown.
func (d *Dialog) Index() int {
	if i := slices.IndexFunc(d.Model.Steps, func(s model.DialogStepsElem) bool { return s.Id == d.at }); i >= 0 {
		return i
	}
	return max(min(d.was, len(d.Model.Steps)-1), 0)
}

// Step is the one shown, nil in a dialog without.
func (d *Dialog) Step() *model.DialogStepsElem {
	if d.Model == nil || len(d.Model.Steps) == 0 {
		return nil
	}
	return &d.Model.Steps[d.Index()]
}

// Last says whether the submit comes next.
func (d *Dialog) Last() bool { return d.Model == nil || d.Index() >= len(d.Model.Steps)-1 }

// Dirty: something would be lost with the dialog.
func (d *Dialog) Dirty() bool { return d.Form.Dirty() && d.Form.Edits != d.sent }

// Result is what a submit came to that keeps the dialog open, until something
// is changed.
func (d *Dialog) Result() *ui.Success {
	if d.Dirty() {
		return nil
	}
	return d.result
}

// Fields are those of the step that is shown.
func (d *Dialog) Fields() []*Field {
	if step := d.Step(); step != nil {
		return d.fieldsOf(step)
	}
	return d.Form.Fields
}

func (d *Dialog) fieldsOf(step *model.DialogStepsElem) (out []*Field) {
	for _, in := range step.Inputs {
		if f := d.Form.Field(in.Id); f != nil {
			out = append(out, f)
		}
	}
	return out
}

// Errors are what is wrong with the step as a whole, or with the dialog.
func (d *Dialog) Errors() []string {
	out := d.Form.Errors()
	if step := d.Step(); step != nil && (d.tried[step.Id] || d.Form.Attempted) {
		out = append(out, step.Errors...)
	}
	return out
}

func (d *Dialog) show(i int) {
	d.was, d.at = i, ""
	if i < len(d.Model.Steps) {
		d.at = d.Model.Steps[i].Id
	}
}

// Back is to the step before. What Next waits for does not count any more.
func (d *Dialog) Back() {
	d.Stop()
	d.show(max(d.Index()-1, 0))
}

// Stop: Next does not wait any more.
func (d *Dialog) Stop() { d.wait, d.Checking = d.wait+1, false }

// Next is to the next step, once klados has nothing against this one. then runs
// when that is known, with whether it went on.
func (d *Dialog) Next(then func(went bool)) {
	step := d.Step()
	if step == nil || d.Checking {
		return
	}
	fields := d.fieldsOf(step)
	for _, f := range fields {
		f.left = true
	}
	d.tried[step.Id] = true
	if len(Invalid(fields)) > 0 {
		then(false)
		return
	}
	d.wait++
	wait, id := d.wait, step.Id
	d.Checking = true
	d.Form.Answer(func(answered bool) {
		if wait != d.wait {
			return
		}
		d.Checking = false
		at := slices.IndexFunc(d.Model.Steps, func(s model.DialogStepsElem) bool { return s.Id == id })
		if at < 0 { // the step is gone: the one in its place
			d.show(d.Index())
			then(true)
			return
		}
		// Without an answer the submit checks it.
		now := &d.Model.Steps[at]
		if answered && (len(now.Errors) > 0 || slices.ContainsFunc(d.fieldsOf(now), func(f *Field) bool { return f.Problem() != "" })) {
			then(false)
			return
		}
		d.show(at + 1)
		then(true)
	})
}

// Submit sends all steps through run. then runs at the end: true when it was
// done, else what is wrong shows, at the step that has it.
func (d *Dialog) Submit(run func(values map[string]any, end func(SubmitEnd)), then func(done bool)) {
	if d.Running {
		return
	}
	d.Uncertain, d.result = "", nil
	if !d.Form.Attempt() {
		d.toProblem()
		then(false)
		return
	}
	d.Running = true
	edits := d.Form.Edits
	run(d.Form.ShownValues(), func(end SubmitEnd) {
		d.Running, d.Uncertain = false, end.Uncertain
		if end.Refused != nil {
			d.Form.Refuse(*end.Refused)
			d.toProblem()
		} else {
			d.Form.Attempted = false
		}
		if end.Done != nil {
			d.sent, d.result = edits, end.Done
		}
		then(end.Done != nil)
	})
}

func (d *Dialog) toProblem() {
	for i := range d.Model.Steps {
		step := &d.Model.Steps[i]
		wrong := slices.ContainsFunc(d.fieldsOf(step), func(f *Field) bool { p, _ := f.Shown(); return p != "" })
		if wrong || len(step.Errors) > 0 {
			d.show(i)
			return
		}
	}
}

// Close keeps nothing of what was typed.
func (d *Dialog) Close() {
	d.Stop()
	d.Form.Close()
}
