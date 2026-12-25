package panelview

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
)

// typingPause is how long the user pauses before what they typed is sent.
const typingPause = 300 * time.Millisecond

// FormHost is what a form needs of its window.
type FormHost struct {
	// Send gives klados the values of the form, by input: its answer is a model
	// with rev as inputRev. No values: the form was closed. Nil: nobody answers,
	// and the form goes on with the checks that the window does.
	Send func(rev int, values map[string]any)
	// After runs fn on the UI goroutine after a while, unless stopped.
	After func(d time.Duration, fn func()) (stop func())
	// Zone is the user's, time.Local if nil.
	Zone *time.Location
}

func (h FormHost) zone() *time.Location { return cmp.Or(h.Zone, time.Local) }

// FormModel is what a form reads of a model: of a form, a dialog or all steps of
// one.
type FormModel struct {
	Inputs   []*model.Input
	Rev      *int
	Errors   []string
	ReadOnly *model.ReadOnly
}

// Form is what the user has put into a form (PLUGIN_UI.md 4.8.4): their drafts,
// what klados says about them, and the one way to it. A new model changes what a
// field looks like and what is wrong with it, never what is in it.
//
// On a read-only cluster everything can be filled in, and nothing submitted.
type Form struct {
	// Fields are those shown now, in order.
	Fields []*Field
	// ReadOnly is why nothing can be submitted here, "" if it can.
	ReadOnly string
	// Attempted: the user tried to submit, so all that is wrong shows.
	Attempted bool
	// Settled: klados has answered the newest values.
	Settled bool
	// Edits counts the changes of the user.
	Edits int

	host       FormHost
	all        map[string]*Field
	order      []string // of all
	rev, rows  int
	unsent     map[*Field]bool
	waiting    []func(answered bool)
	stop       func()
	closed     bool
	hostErrors []string
	refusal    []string
}

// NewForm shows a model. One that is drawn anew goes on with klados' count.
func NewForm(m FormModel, host FormHost) *Form {
	f := &Form{host: host, all: map[string]*Field{}, unsent: map[*Field]bool{}, rev: Or(m.Rev, 0), stop: func() {}}
	f.Apply(m)
	return f
}

// Field is an input of a form.
type Field struct {
	ID string
	// Input is as it was resolved last.
	Input *model.Input
	Draft Draft
	// Pending: klados works on it, for the first time or again. Broken is why it
	// could not.
	Pending bool
	Broken  string
	Edited  bool

	form  *Form
	check ui.FormInput
	// What the window finds wrong with the draft, and in which row; gone: the
	// choice was taken away.
	problem   string
	row       int
	gone      bool
	hostError string
	refused   bool // that is what a submit said
	left      bool
	seeded    bool
	initial   any
	// own is what the user had put in, while klados has the field disabled.
	own *Draft
}

// Resolved: it had a value once, so it can be drawn.
func (f *Field) Resolved() bool { return f.seeded }

// Disabled: klados takes nothing for it now.
func (f *Field) Disabled() bool { return f.Pending || f.Broken != "" || f.off() }

// off tells whether the template disables it. On a read-only cluster every
// input is, but only one that the template disables has its own reason.
func (f *Field) off() bool {
	return Or(f.Input.Disabled, false) && (f.form.ReadOnly == "" || Or(f.Input.DisabledReason, "") != f.form.ReadOnly)
}

// Reason is why it is disabled, if the template says so.
func (f *Field) Reason() string {
	if !f.off() {
		return ""
	}
	return Or(f.Input.DisabledReason, "")
}

// Problem is what is wrong with it now, shown or not.
func (f *Field) Problem() string {
	switch {
	case f.Pending && f.seeded:
		return ""
	case f.Pending:
		return "Still loading."
	case f.Disabled():
		return f.hostError
	}
	return cmp.Or(f.problem, f.hostError)
}

// Shown is the problem to draw, and the row it is about, 0 for none: once the
// user has left the field or tried to go on, or at once if a choice was taken
// away.
func (f *Field) Shown() (string, int) {
	p := f.Problem()
	if !f.left && !f.form.Attempted && !f.gone {
		return "", 0
	}
	if p != f.problem {
		return p, 0
	}
	return p, f.row
}

// Value is what klados gets: what came, as it came, until the user changes it.
func (f *Field) Value() any {
	if !f.Edited {
		return f.initial
	}
	d := f.Draft
	if f.own != nil {
		d = *f.own
	}
	v, _ := f.form.value(f.Input, d)
	return v
}

// Edit is a change by the user; typed ones are sent after a pause.
func (f *Field) Edit(d Draft, typed bool) {
	if f.Disabled() {
		return
	}
	f.Draft, f.Edited, f.hostError, f.refused = d, true, "", false
	f.left = f.left || !typed
	f.judge()
	f.form.changed(f, typed)
}

// Left: the keyboard went elsewhere. A field that was not touched does not
// complain.
func (f *Field) Left() {
	if f.Edited {
		f.left = true
		f.SettleUnit()
	}
}

// SettleUnit moves a unit that was typed with the number of a quantity to its
// own place, once the keyboard left the number.
func (f *Field) SettleUnit() {
	if f.Input.Type != model.InputTypeQuantity {
		return
	}
	if n, unit := SplitQuantity(JoinQuantity(f.Draft.Text, f.Draft.Part)); n != "" && unit != f.Draft.Part && slices.Contains(Units(Or(f.Input.Unit, "")), unit) {
		d := f.Draft
		d.Text, d.Part = n, unit
		f.Edit(d, true)
	}
}

func (f *Field) judge() {
	f.problem, f.row, f.gone = "", 0, false
	if f.Broken != "" || f.off() || !f.seeded {
		return
	}
	f.problem, f.row = f.wrong()
	f.gone = len(f.Missing()) > 0
}

// Missing are the chosen values that the options do not have any more.
func (f *Field) Missing() (out []string) {
	in := f.Input
	if in.Type != model.InputTypeSelect && in.Type != model.InputTypeMultiSelect || Or(in.AllowCustom, false) {
		return nil
	}
	for _, v := range f.Chosen() {
		if !slices.ContainsFunc(in.Options, func(o model.InputOptionsElem) bool { return o.Value == v }) {
			out = append(out, v)
		}
	}
	return out
}

// Chosen are the values of a field to choose in, or the keys of its objects.
func (f *Field) Chosen() []string {
	switch {
	case f.Input.Type == model.InputTypeResourcePicker:
		out := make([]string, len(f.Draft.Refs))
		for i, o := range f.Draft.Refs {
			out[i] = o.Key()
		}
		return out
	case isMulti(f.Input):
		return f.Draft.List
	case f.Draft.Text == "" && !slices.ContainsFunc(f.Input.Options, func(o model.InputOptionsElem) bool { return o.Value == "" }):
		return nil
	}
	return []string{f.Draft.Text}
}

// Many: more than one can be chosen.
func (f *Field) Many() bool {
	return isMulti(f.Input) || f.Input.Type == model.InputTypeResourcePicker && Or(f.Input.Multi, false)
}

// Choose is a change of Chosen.
func (f *Field) Choose(keys []string) {
	d := Draft{}
	switch {
	case f.Input.Type == model.InputTypeResourcePicker:
		for _, k := range keys {
			d.Refs = append(d.Refs, objectOf(k))
		}
	case isMulti(f.Input):
		d.List = keys
	case len(keys) > 0:
		d.Text = keys[0]
	}
	f.Edit(d, false)
}

func (f *Field) apply(in *model.Input, judged bool) {
	f.Pending, f.Broken = false, ""
	switch state := string(Or(in.State, "")); state {
	case Pending:
		f.Pending = true
	case "", Stale:
	default:
		f.Broken = cmp.Or(string(Or(in.Error, "")), "This field could not be loaded.")
	}
	unresolved := f.Pending || f.Broken != ""
	if unresolved && f.seeded {
		return
	}
	f.Input, f.check = in, checkOf(in)
	if unresolved {
		return
	}
	if !f.seeded {
		f.seeded = true
		f.Draft = f.form.draftOf(in, in.Value)
		if f.initial = in.Value; f.initial == nil {
			f.initial, _ = f.form.value(in, f.Draft)
		}
	}
	// A disabled field counts as its default, so that is what the user sees.
	if f.off() {
		if f.own == nil {
			own := f.Draft
			f.own = &own
		}
		f.Draft = f.form.draftOf(in, in.Value)
	} else if f.own != nil {
		f.Draft, f.own = *f.own, nil
	}
	if judged {
		f.refused = false
		f.hostError = string(Or(in.Error, ""))
	}
	f.judge()
}

// Errors belong to no field.
func (f *Form) Errors() []string { return append(slices.Clone(f.refusal), f.hostErrors...) }

// Dirty: the user has put something in, which may be hidden now.
func (f *Form) Dirty() bool {
	for _, field := range f.all {
		if field.Edited {
			return true
		}
	}
	return false
}

// Text is what the user has put in, to copy it: a line for each field, and more for a
// text of several. What is sensitive is only named, so that no clipboard has it.
func (f *Form) Text() string {
	var out []string
	for _, id := range f.order {
		field := f.all[id]
		if !field.Edited {
			continue
		}
		text := "(not copied)"
		if !Or(field.Input.Sensitive, false) {
			switch v := field.Value().(type) {
			case nil:
				text = strings.TrimSpace(field.Draft.Text + " " + field.Draft.Part)
			case string:
				text = v
			default:
				var b strings.Builder
				enc := json.NewEncoder(&b)
				enc.SetEscapeHTML(false)
				_ = enc.Encode(v)
				text = strings.TrimSpace(b.String())
			}
		}
		if strings.Contains(text, "\n") {
			text = "\n" + text
		}
		out = append(out, strings.TrimSpace(Plain(cmp.Or(field.Input.Label, id))+": "+text))
	}
	return strings.Join(out, "\n")
}

// Field is the one shown with that ID, nil for none.
func (f *Form) Field(id string) *Field {
	if i := slices.IndexFunc(f.Fields, func(field *Field) bool { return field.ID == id }); i >= 0 {
		return f.Fields[i]
	}
	return nil
}

// NewEntry is one for a Draft.
func (f *Form) NewEntry(key, value string) Entry {
	f.rows++
	return Entry{N: f.rows, Key: key, Value: value}
}

// Apply takes a new model. It is false for one that answers older values than
// the last ones sent, of which only whether the cluster is read-only counts.
func (f *Form) Apply(m FormModel) bool {
	was := f.ReadOnly
	if f.ReadOnly = ""; m.ReadOnly != nil {
		f.ReadOnly = cmp.Or(m.ReadOnly.Reason, "This cluster is read-only")
	}
	if f.closed || m.Rev != nil && *m.Rev < f.rev {
		if was != f.ReadOnly {
			for _, field := range f.all {
				field.judge()
			}
		}
		return false
	}
	f.Settled, f.hostErrors, f.Fields = len(f.unsent) == 0, m.Errors, nil
	for _, in := range m.Inputs {
		field := f.all[in.Id]
		if field == nil || field.Input.Type != in.Type {
			if field == nil {
				f.order = append(f.order, in.Id)
			}
			field = &Field{ID: in.Id, form: f, Input: in}
			f.all[in.Id] = field
		}
		if slices.Contains(f.Fields, field) {
			continue
		}
		field.apply(in, !f.unsent[field])
		f.Fields = append(f.Fields, field)
	}
	if f.Settled {
		f.answered(true)
	}
	return true
}

func (f *Form) answered(yes bool) {
	waiting := f.waiting
	f.waiting = nil
	for _, then := range waiting {
		then(yes)
	}
}

// Answer runs then once klados has judged the newest values, with false if it
// will not.
func (f *Form) Answer(then func(answered bool)) {
	if f.Flush(); f.Settled || f.closed || len(f.unsent) > 0 {
		then(f.Settled)
		return
	}
	f.waiting = append(f.waiting, then)
}

func (f *Form) changed(field *Field, typed bool) {
	f.unsent[field], f.Settled = true, false
	f.Edits++
	if f.stop(); typed {
		f.stop = f.host.After(typingPause, f.Flush)
	} else {
		f.Flush()
	}
}

// Flush sends what the user changed, without waiting for a pause.
func (f *Form) Flush() {
	f.stop()
	if f.closed || len(f.unsent) == 0 {
		return
	}
	if f.host.Send == nil {
		f.Settled = true
	} else {
		values := f.Values()
		if sizeOf(values) > realtime.MaxPanelInputBytes*7/8 {
			return // the submit checks it
		}
		f.rev++
		f.host.Send(f.rev, values)
	}
	clear(f.unsent)
}

func sizeOf(v any) (n int) {
	switch t := v.(type) {
	case string:
		return len(t)
	case map[string]any:
		for k, x := range t {
			n += len(k) + sizeOf(x)
		}
	case []any:
		for _, x := range t {
			n += sizeOf(x)
		}
	}
	return n + 8
}

// Resend sends the values to a panel that was opened again.
func (f *Form) Resend() {
	for _, field := range f.all {
		if field.Edited || f.rev > 0 {
			f.unsent[field] = true
		}
	}
	f.Settled = len(f.unsent) == 0
	f.Flush()
}

// Values are those of every field that was shown: klados decides which count.
func (f *Form) Values() map[string]any {
	fields := make([]*Field, len(f.order))
	for i, id := range f.order {
		fields[i] = f.all[id]
	}
	return valuesOf(fields)
}

// ShownValues are those to submit.
func (f *Form) ShownValues() map[string]any { return valuesOf(f.Fields) }

func valuesOf(fields []*Field) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		if f.seeded {
			out[f.ID] = f.Value()
		}
	}
	return out
}

// Invalid are those of fields that the window knows to be wrong. What klados
// said stops nobody: it is asked again.
func Invalid(fields []*Field) (out []*Field) {
	for _, f := range fields {
		if f.Pending && !f.seeded || !f.Disabled() && f.problem != "" {
			out = append(out, f)
		}
	}
	return out
}

// Attempt shows all that is wrong, and says whether nothing stops a submit.
func (f *Form) Attempt() bool {
	f.Attempted, f.refusal = true, nil
	for _, field := range f.Fields {
		if field.refused {
			field.hostError, field.refused = "", false
		}
	}
	return len(Invalid(f.Fields)) == 0
}

// Refuse shows why a submit was refused: what is wrong with fields at those,
// until they change.
func (f *Form) Refuse(r Refusal) {
	f.Attempted, f.refusal = true, nil
	if r.Message != "" {
		f.refusal = []string{r.Message}
	}
	for _, id := range slices.Sorted(maps.Keys(r.Fields)) {
		if field := f.Field(id); field != nil {
			field.hostError, field.refused = r.Fields[id], true
		} else {
			f.refusal = append(f.refusal, r.Fields[id])
		}
	}
}

// Wrong is all that is wrong and shown, for a screen reader.
func Wrong(errors []string, fields []*Field) string {
	texts := slices.Clone(errors)
	for _, field := range fields {
		if p, _ := field.Shown(); p != "" {
			texts = append(texts, Plain(field.Input.Label)+": "+p)
		}
	}
	return strings.Join(texts, " ")
}

// Close sends nothing more, and keeps no value.
func (f *Form) Close() {
	if f.closed {
		return
	}
	f.stop()
	f.closed = true
	f.answered(false)
	if f.host.Send != nil && f.rev > 0 {
		f.host.Send(f.rev+1, nil)
	}
	for _, field := range f.all {
		field.Draft, field.own, field.initial = Draft{}, nil, nil
	}
}

func objectOf(key string) Object {
	if ns, name, ok := strings.Cut(key, "/"); ok {
		return Object{Namespace: ns, Name: name}
	}
	return Object{Name: key}
}
