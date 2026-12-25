package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/celenv"
)

// Forms (4.8): which of the values that a window sent count, the inputs as they
// are with them, and what is wrong with them. A form is the same function of its
// values while the user types and at the submit (ResolveAction), so what is
// checked is what is sent.

// FormValues is what a window has put into one form.
type FormValues struct {
	// Rev is the window's count of its updates; the form's inputRev.
	Rev uint32
	// Values by input id, as UpdateForm gives them. An input that is not here has
	// its default; null is a value.
	Values map[string]any
}

// FormCheck is what the submit of a form comes to.
type FormCheck struct {
	// Values are those that count, by input id: of the types the inputs declare,
	// null for a hidden input, the default for a disabled one. They may be
	// sensitive.
	Values map[string]any
	// Fields and Errors say what is wrong, by input id and with the form as a
	// whole. The form may be submitted when both are empty.
	Fields map[string]string
	Errors []string
}

// OK: it may be submitted, as what is no form's submit may.
func (c *FormCheck) OK() bool { return c == nil || len(c.Fields) == 0 && len(c.Errors) == 0 }

// UpdateForm is what a window has in form id of the panel (a dialog's, when
// given) after values were added to was. A value of no input, or of another type
// than its input's, is left out. No values, not even an empty map, say that the
// window has closed the form: what the model does not give back to one that is
// drawn anew is forgotten. false: there is no such form.
func (t *Template) UpdateForm(dialog, id string, was FormValues, rev uint32, values map[string]any) (FormValues, bool) {
	inputs := t.getPlan().formInputs(dialog, id)
	if inputs == nil {
		return FormValues{}, false
	}
	out := FormValues{Rev: rev, Values: map[string]any{}}
	maps.Copy(out.Values, was.Values)
	for _, n := range inputs {
		id := n.litString("id")
		if v, given := values[id]; given {
			if v, ok := typedValue(n, v); ok {
				out.Values[id] = v
			}
		}
		if values == nil && (n.litBool("sensitive", false) || !echoes(out.Values[id])) {
			delete(out.Values, id)
		}
	}
	return out, true
}

// WithoutSecrets is values without those of the form's sensitive inputs.
func (t *Template) WithoutSecrets(dialog, id string, values map[string]any) map[string]any {
	out := maps.Clone(values)
	for _, n := range t.getPlan().formInputs(dialog, id) {
		if n.litBool("sensitive", false) {
			delete(out, n.litString("id"))
		}
	}
	return out
}

// formInputs are the inputs of a form by its id; those of a dialog's own form or
// of a flow for "". Of forms with one id only the first is drawn.
func (p *plan) formInputs(dialog, id string) []*pnode {
	root := p.root
	if dialog != "" {
		root = root.child("dialogs").child(dialog)
	}
	if id == "" {
		return ownInputs(root)
	}
	var find func(f *field) []*pnode
	find = func(f *field) []*pnode {
		if f == nil {
			return nil
		}
		nodes := f.list
		if f.node != nil {
			nodes = []*pnode{f.node}
		}
		for _, n := range nodes {
			if form := n.child("form"); form.litString("id") == id {
				return form.list("inputs")
			}
			for _, k := range n.keys() {
				if got := find(n.f[k]); got != nil {
					return got
				}
			}
			if got := find(&field{list: n.frag}); got != nil {
				return got
			}
		}
		return nil
	}
	return find(root.get("blocks"))
}

// ownInputs are the inputs of a dialog's form, or of all steps of a flow.
func ownInputs(d *pnode) []*pnode {
	inputs := slices.Clone(d.child("form").list("inputs"))
	for _, st := range d.list("steps") {
		inputs = append(inputs, st.list("inputs")...)
	}
	return inputs
}

// formRun is a form with the values it is evaluated with.
type formRun struct {
	ev     *ev
	rev    int
	fields map[string]*fieldRun
	// steps are those of a flow whose when is known.
	steps map[*pnode]res
	// s binds input to the values that count.
	s *bind
	// submitted: the values are those of the submit that is resolved.
	submitted bool
	check     *FormCheck
	// Some input could not be drawn, for want of room or time.
	cut bool
	// settings: it begins with the plugin's settings, and saves them.
	settings bool
}

type fieldRun struct {
	n    *pnode
	id   string
	step *pnode // of a flow
	sent bool   // the window sent a value for it
	// wrong: it sent one of another type.
	wrong bool
	value any // that value
	// Its default, when and disabledWhen as they came out; the last two are
	// true and false when there are none.
	def, when, off res
	hidden         bool
	done           bool
	set            bool // def is the setting
}

// keep notes whether the input n is sensitive.
func (s *bind) keep(n *pnode) {
	id := n.litString("id")
	delete(s.secrets, id)
	if n.litBool("sensitive", false) {
		if s.secrets == nil {
			s.secrets = map[string]bool{}
		}
		s.secrets[id] = true
	}
}

// wants tells whether ResolveAction looks for the submit below that key.
func (ev *ev) wants(submit string) bool {
	return ev.want != nil && submit != "" && strings.HasPrefix(ev.want.key, submit+":")
}

// runForm finds out which values of the form's inputs count: a hidden input is
// null, as one of a hidden step is, a disabled one has its default, one the window
// has not sent too. submit is the key its submit is below, "" for a live form.
func (ev *ev) runForm(inputs, steps []*pnode, id, submit string, s *bind) *formRun {
	sent, known := ev.in.Forms[id]
	values := sent.Values
	if ev.in.Input != nil && (!known || ev.wants(submit)) {
		values = ev.in.Input
	}
	if ev.untouched {
		values = nil
	}
	c := *s
	c.input, c.has = maps.Clone(s.input), s.has|hasInput
	if c.input == nil {
		c.input = map[string]any{}
	}
	r := &formRun{ev: ev, rev: int(sent.Rev), fields: map[string]*fieldRun{}, steps: map[*pnode]res{}, s: &c, settings: ev.t.Slot == "settings" && submit != ""}
	if ev.wants(submit) {
		r.submitted = ev.in.Input != nil
		r.check = &FormCheck{Fields: map[string]string{}}
		ev.check = r.check
	}
	c.secrets = maps.Clone(s.secrets)
	for _, n := range inputs {
		f := &fieldRun{n: n, id: n.litString("id")}
		c.keep(n)
		if v, given := values[f.id]; given {
			f.value, f.sent = typedValue(n, v)
			f.wrong = !f.sent
		}
		r.fields[f.id] = f
		if c.input[f.id] = f.value; !f.sent {
			c.input[f.id] = zeroValue(n)
		}
	}
	for _, st := range steps {
		for _, n := range st.list("inputs") {
			r.fields[n.litString("id")].step = st
		}
	}
	for _, n := range inputs {
		r.settle(r.fields[n.litString("id")])
	}
	return r
}

// settle decides whether f is shown and enabled, and with that its value, after
// it did so for the inputs that decide it. In a circle the first one written
// sees the others' values as they were sent, whatever becomes of them.
func (r *formRun) settle(f *fieldRun) {
	if f == nil || f.done {
		return
	}
	f.done = true
	ev := r.ev
	if f.step != nil {
		if f.when = r.shows(f.step); f.when.ok() && f.when.v != true {
			f.hidden = true
			r.s.input[f.id] = nil
			return
		}
	}
	for _, key := range []string{"when", "disabledWhen", "default"} {
		r.settleRead(f.n.get(key))
	}
	f.def = r.defaultOf(f)
	if !f.sent {
		r.s.input[f.id] = f.def.v
	}
	flag := func(key string, absent bool) res {
		if x := f.n.get(key); x != nil && x.expr != nil {
			return ev.eval(x.expr, r.s)
		}
		return res{v: absent}
	}
	if f.when.ok() {
		f.when = flag("when", true)
	}
	if f.when.ok() && f.when.v != true {
		f.hidden = true
		r.s.input[f.id] = nil
		return
	}
	if f.off = flag("disabledWhen", false); f.off.ok() && f.off.v == true {
		r.s.input[f.id] = f.def.v
	}
}

// settleRead settles the inputs that x reads.
func (r *formRun) settleRead(x *field) {
	if x == nil || x.expr == nil {
		return
	}
	for _, id := range x.expr.Inputs {
		if id == "" {
			for _, other := range slices.Sorted(maps.Keys(r.fields)) {
				r.settle(r.fields[other])
			}
		}
		r.settle(r.fields[id])
	}
}

// shows tells whether a step of the flow is shown.
func (r *formRun) shows(st *pnode) res {
	x, known := r.steps[st]
	if known {
		return x
	}
	x = res{v: true}
	r.steps[st] = x // for its own inputs, when they decide it
	if w := st.get("when"); w != nil && w.expr != nil {
		r.settleRead(w)
		x = r.ev.eval(w.expr, r.s)
	}
	r.steps[st] = x
	return x
}

func (r *formRun) defaultOf(f *fieldRun) res {
	d := f.n.get("default")
	if r.settings && !f.n.litBool("sensitive", false) {
		if v, ok := r.setting(f); ok {
			f.set = true
			return res{v: v}
		}
	}
	if d == nil || d.expr == nil || f.n.litBool("sensitive", false) {
		return res{v: zeroValue(f.n)}
	}
	x := r.ev.eval(d.expr, r.s)
	if !x.ok() {
		x.v = zeroValue(f.n)
		return x
	}
	v, ok := typedValue(f.n, defaultValue(f.n, x.v))
	if !ok {
		x = r.ev.fail(d.expr, stError, fmt.Sprintf("the default is %s, which is no value of a %s input", describeValue(x.v), f.n.litString("type")), "type")
	}
	x.v = v
	return x
}

// bindLive evaluates the panel's let and binds input to the values of its live
// forms. Each may read the other: a form sees what let makes of its values as
// they were sent.
func (ev *ev) bindLive(forms []*pnode, let *pnode, s *bind) *bind {
	if len(forms) == 0 {
		return ev.lets(let, s)
	}
	c := *s
	c.input, c.has = maps.Clone(s.input), s.has|hasInput
	if c.input == nil {
		c.input = map[string]any{}
	}
	for _, f := range forms {
		for _, n := range f.list("inputs") {
			id := n.litString("id")
			c.keep(n)
			c.input[id] = zeroValue(n)
			if v, ok := typedValue(n, ev.in.Forms[f.litString("id")].Values[id]); ok && !ev.untouched {
				c.input[id] = v
			}
		}
	}
	sc := ev.lets(let, &c)
	out := *sc
	out.input = maps.Clone(c.input)
	ev.live = map[*pnode]*formRun{}
	for _, f := range forms {
		r := ev.runForm(f.list("inputs"), nil, f.litString("id"), "", sc)
		ev.live[f] = r
		for id := range r.fields {
			out.input[id] = r.s.input[id]
		}
	}
	if let != nil && slices.ContainsFunc(let.lets, func(name string) bool { return len(let.f[name].expr.Inputs) > 0 }) {
		c.input = out.input
		return ev.lets(let, &c)
	}
	return &out
}

// bindDialog is bindLive for a dialog. The template's let may read the live forms of
// the panel, too: it finds them as they are at first, and nothing else sees them.
func (ev *ev) bindDialog(dialog string, let *pnode, s *bind) *bind {
	panel, own := ev.p.live[""], ev.p.live[dialog]
	if len(panel) == 0 {
		return ev.bindLive(own, let, s)
	}
	ev.untouched = true
	s = ev.bindLive(panel, let, s)
	ev.untouched, ev.live = false, nil
	if len(own) > 0 {
		s = ev.bindLive(own, let, s)
	}
	s.input = maps.Clone(s.input)
	for _, n := range inputsOfForms(panel) {
		if id := n.litString("id"); !slices.ContainsFunc(inputsOfForms(own), func(n *pnode) bool { return n.litString("id") == id }) {
			delete(s.input, id)
		}
	}
	return s
}

func inputsOfForms(forms []*pnode) (out []*pnode) {
	for _, f := range forms {
		out = append(out, f.list("inputs")...)
	}
	return out
}

// form resolves a form (4.8.1): its inputs with their current values and what
// is wrong with them, and its submit. A form whose submit mutates is read-only
// on a read-only cluster.
func (ev *ev) form(f *pnode, s *bind, k string) *Block {
	b := &Block{T: "form", K: k, ID: f.litString("id"), Layout: orText(f.litString("layout"), "stack"), Live: f.litBool("live", false)}
	if slices.Contains(ev.drawn, b.ID) {
		// In a repeat, or a fragment included twice.
		return &Block{T: "form", K: k, State: stateError, Error: ev.out(fmt.Sprintf("%s: the view has more than one form %s, so nobody could tell whose values are whose", ev.t.File, b.ID))}
	}
	ev.drawn = append(ev.drawn, b.ID)
	r := ev.live[f]
	if r == nil {
		r = ev.runForm(f.list("inputs"), nil, b.ID, k+":submit", s)
	}
	b.InputRev = &r.rev
	if sub := f.child("submit"); sub != nil {
		b.Submit = ev.action(sub, r.s, k+":submit", actionCtx{})
		if b.Submit != nil {
			if sl := f.get("submitLabel"); sl != nil {
				if t := ev.text(sl, r.s); t.ok() {
					b.Submit.Label = ev.out(t.str())
				}
			}
			if b.Submit.ReadOnly {
				b.ReadOnly = ev.readOnly()
			}
		}
	}
	b.Inputs = r.inputs(f.list("inputs"), k, b.ReadOnly != nil)
	b.Errors = r.rules(f.list("validate"), b.Inputs)
	r.finish(b.Errors)
	if d := ev.draft(f.child("submit"), r); d != nil {
		ev.made = d
	}
	return b
}

// inputs draws those of the inputs that are shown.
func (r *formRun) inputs(list []*pnode, k string, readOnly bool) []*FormInput {
	ev, out := r.ev, []*FormInput{}
	for _, n := range list {
		f := r.fields[n.litString("id")]
		if f.hidden {
			continue
		}
		if ev.cut || !ev.node() {
			r.cut = true
			break
		}
		in := r.input(f, k, readOnly)
		out = append(out, in)
		if r.check == nil {
			continue
		}
		switch {
		case in.State == statePending:
			r.check.Fields[f.id] = "Still loading."
		case in.Error != "":
			r.check.Fields[f.id] = in.Error
		case r.submitted && f.wrong:
			r.check.Fields[f.id] = "This is no value for this field."
		case r.submitted && !f.sent && !in.Disabled:
			r.check.Fields[f.id] = "This field was not there when you submitted. Check it."
		}
	}
	return out
}

// rules are the messages of the form's rules that do not hold. They are asked
// once every input is in order, so that they need not check it again.
func (r *formRun) rules(rules []*pnode, inputs []*FormInput) []string {
	if r.cut || slices.ContainsFunc(inputs, func(in *FormInput) bool { return in.State != "" || in.Error != "" }) {
		return nil
	}
	var out []string
	for _, n := range rules {
		if msg := r.rule(n); msg != "" {
			out = append(out, r.ev.out(msg))
		}
	}
	return out
}

// rule is the message of a rule that does not hold.
func (r *formRun) rule(n *pnode) string {
	x := r.ev.eval(n.get("rule").expr, r.s)
	switch {
	case x.st == stPending:
		if r.check != nil {
			return "Something this check needs is still loading."
		}
		return ""
	case !x.ok():
		return "This could not be checked: " + x.msg
	case x.v == true:
		return ""
	}
	if m := r.ev.text(n.get("message"), r.s); m.ok() && m.str() != "" {
		return m.str()
	}
	return "This is not valid."
}

// finish completes the check of a submit.
func (r *formRun) finish(errs []string) {
	if r.check == nil {
		return
	}
	r.check.Errors = errs
	if r.cut || r.ev.cut {
		r.check.Errors = append(r.check.Errors, "The form is too large to be checked.")
	}
	r.check.Values = map[string]any{}
	for id := range r.fields {
		r.check.Values[id] = r.s.input[id]
	}
}

// patternExpr is asked of every pattern, so that a pattern is metered as any
// other expression is.
var patternExpr = sync.OnceValue(func() *Expr {
	c := (&exprCache{}).compile("input.value.matches(input.pattern)", celenv.PagedRowsCostLimit)
	return &Expr{Program: c.prg, CostLimit: celenv.PagedRowsCostLimit}
})

func (ev *ev) matches(value, pattern string) (bool, bool) {
	x := ev.eval(patternExpr(), &bind{ev: ev, input: map[string]any{"value": value, "pattern": pattern}, has: hasInput})
	return x.v == true, x.ok()
}
