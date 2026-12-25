package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/celenv"
)

// ResolveAction is RunAction's half of the evaluator (section 4.10.5): one
// action of a template, found by the key it has in the model, with what it
// does. It runs the evaluation that draws the panel, so an action the model
// does not hold is not found.

// Why an action cannot be resolved.
var (
	ErrNoAction        = errors.New("the view has no such action")
	ErrAmbiguousAction = errors.New("the view has more than one action of that key")
	ErrNeedsRow        = errors.New("the action needs the row it runs on")
	ErrTakesNoRow      = errors.New("the action takes no row")
	ErrBulkAction      = errors.New("the action runs on selected rows")
	ErrRowGone         = errors.New("the row is not in the table any more")
	// ErrLoading: something it reads is still loading.
	ErrLoading = errors.New("the action is still loading")
)

// maxEffectWork bounds what one action sends or gives, in celenv's work
// units, which are at least its bytes.
const maxEffectWork = 4 << 20

type wanted struct {
	key   string
	found []foundAction
	// rows are those of a table of rows whose bulk action is wanted, by their key.
	rows  map[string]*bind
	order []string
}

type foundAction struct {
	a  *Action
	n  *pnode
	s  *bind
	k  string // its parent's key
	ac actionCtx
}

// Row is the row of a view table an action runs on.
type Row struct {
	Object map[string]any
	Output Output
	// Version is that of the view's Record the row was read from.
	Version uint64
}

// Effect is what an action does. Perform is the frontend's part; the rest
// never leaves the server.
type Effect struct {
	Perform

	Command string         `json:"command,omitzero"`
	Args    map[string]any `json:"args,omitzero"`
	// HasInput: the action submits form values.
	HasInput bool           `json:"hasInput,omitzero"`
	Input    map[string]any `json:"input,omitzero"`
	Patch    *PatchEffect   `json:"patch,omitzero"`
	Apply    *ApplyEffect   `json:"apply,omitzero"`
	Delete   *DeleteEffect  `json:"delete,omitzero"`
	Download map[string]any `json:"download,omitzero"`
}

// Perform is what a frontend does for an action, with the fields the model's
// Action has for it.
type Perform struct {
	Kind     string    `json:"kind"`
	Ref      *Ref      `json:"ref,omitzero"`
	In       string    `json:"in,omitzero"`
	Navigate *Navigate `json:"navigate,omitzero"`
	Text     string    `json:"text,omitzero"`
	URL      string    `json:"url,omitzero"`
	// Refresh names data sources; empty for every one.
	Refresh []string `json:"refresh,omitzero"`
	// Dialog is one of the template's, a panel of its own with Params.
	Dialog string         `json:"dialog,omitzero"`
	Params map[string]any `json:"params,omitzero"`
	// Panel is the app's own, opened for Target.
	Panel     string `json:"panel,omitzero"`
	Target    *Ref   `json:"target,omitzero"`
	Container string `json:"container,omitzero"`
	Port      int    `json:"port,omitzero"`
}

type PatchEffect struct {
	Body        any    `json:"body"`
	Type        string `json:"type"`
	Subresource string `json:"subresource,omitzero"`
	IfUnchanged bool   `json:"ifUnchanged,omitzero"`
	// Undo is the reverting body, nil without one.
	Undo any `json:"undo,omitzero"`
}

type ApplyEffect struct {
	Object map[string]any `json:"object"`
	Mode   string         `json:"mode"`
}

type DeleteEffect struct {
	Propagation string `json:"propagation"`
}

// ResolvedAction is one action as the inputs give it.
type ResolvedAction struct {
	// Action is as the model holds it; an action of a view table resolved
	// without its row lacks what reads the row, and has no Effect.
	*Action
	Effect Effect
	// ForRow: it runs on a row of the view table whose key is Table, and whose
	// objects are of RowGVR.
	ForRow        bool
	Table, RowGVR string
	// Step: it runs after another, and never by itself.
	Step bool
	// Form is the check of the form that the action submits, with the values it
	// is resolved with; nil for every other action. Nothing may run unless
	// Form.OK. The Effect is made of Form.Values; of those that are not in order
	// there may be none.
	Form *FormCheck
	// Secret are the places in the patch's body, or in the object to apply, that
	// hold something of a sensitive input, and SecretUndo those in the undo's body.
	// What is at and below them must be shown nowhere.
	Secret, SecretUndo [][]string

	ev *ev
	n  *pnode
	s  *bind
	// bulk: it is what all the rows have in common.
	bulk bool
}

// ResolveAction finds the action of that key in the panel t (its dialog, when
// given) draws with in. row is the row a view table's action runs on.
func ResolveAction(ctx context.Context, t *Template, dialog string, in *Bindings, key string, row *Row) (*ResolvedAction, error) {
	f, err := FindAction(ctx, t, dialog, in, key)
	switch {
	case err != nil:
		return nil, err
	case f.Bulk():
		return nil, ErrBulkAction
	}
	return f.Resolve(ctx, "", row)
}

// FoundAction is an action in a panel as some inputs draw it. It is evaluated
// once, however many rows it is resolved for, by one goroutine at a time.
type FoundAction struct {
	foundAction
	t    *Template
	ev   *ev
	rows map[string]*bind
	// Rows are the keys of those that a bulk action of a table of rows could be for.
	Rows []string
}

// Bulk: it is for selected rows.
func (f *FoundAction) Bulk() bool { return f.ac.bulk }

// Asked is a bulk action as the question about n rows has it. It has no Effect.
func (f *FoundAction) Asked(ctx context.Context, n int) (out *ResolvedAction, err error) {
	defer f.recovered(ctx, &out, &err)
	ev := f.ev
	ev.ctx = ctx
	ev.fresh()
	a, s, e := *f.a, f.s.withTotal(n), el{}
	a.Confirm = &Confirm{}
	if of := f.n.get("confirm"); !ofOneRow(of) {
		if q := ev.confirm(of, s, &e); q != nil {
			a.Confirm = q
		}
	}
	if e.failed() {
		return nil, errors.New(orText(e.msg, "the question could not be evaluated"))
	}
	return &ResolvedAction{Action: &a, ev: ev, n: f.n, s: s, bulk: true}, nil
}

// ofOneRow: a text is written for a row, as in a fragment that is a row's action,
// too. Of several it says nothing.
func ofOneRow(f *field) bool {
	return confirmReads(f, nRow) || confirmReads(f, nIndex) || confirmReads(f, nResult)
}

// DoneTo binds how many rows a bulk action was done to, for Succeeded.
func (r *ResolvedAction) DoneTo(n int) { r.s = r.s.withTotal(n) }

func (f *FoundAction) recovered(ctx context.Context, out **ResolvedAction, err *error) {
	if r := recover(); r != nil {
		caught.Log(ctx, "evaluating a template", r)
		*out, *err = nil, fmt.Errorf("%s: the evaluator failed: %w", f.t.File, caught.Err)
	}
}

// FindAction evaluates the panel and finds the action of that key in it.
func FindAction(ctx context.Context, t *Template, dialog string, in *Bindings, key string) (out *FoundAction, err error) {
	ev := newEv(ctx, t, in)
	ev.want = &wanted{key: key, rows: map[string]*bind{}}
	defer func() {
		if r := recover(); r != nil {
			caught.Log(ctx, "evaluating a template", r)
			out, err = nil, fmt.Errorf("%s: the evaluator failed: %w", t.File, caught.Err)
		}
	}()
	res := ev.template(dialog)
	switch {
	case ev.stopMsg != "":
		return nil, errors.New(ev.stopMsg)
	case res.Hidden:
		return nil, ErrNoAction
	case res.Model == nil && res.Message == "":
		return nil, ErrLoading
	case res.Model == nil:
		return nil, errors.New(res.Message)
	}
	ev.fit(res)
	quoted, err := json.Marshal(key)
	if err != nil {
		return nil, ErrNoAction
	}
	// What did not fit in the model was evaluated and never shown.
	if len(ev.want.found) == 0 || !bytes.Contains(res.JSON, append([]byte(`"k":`), quoted...)) {
		return nil, ErrNoAction
	}
	if len(ev.want.found) > 1 {
		return nil, ErrAmbiguousAction
	}
	out = &FoundAction{foundAction: ev.want.found[0], t: t, ev: ev, rows: ev.want.rows, Rows: ev.want.order}
	ev.want = nil
	return out, nil
}

// Resolve is the action with what it does. key names a row of a table of rows, for
// its bulk actions, and row is that of a view table, for all of its actions.
func (f *FoundAction) Resolve(ctx context.Context, key string, row *Row) (out *ResolvedAction, err error) {
	defer f.recovered(ctx, &out, &err)
	ev := f.ev
	ev.ctx = ctx
	if f.ac.bulk {
		// Each row has the budget of a view of its own; the caller bounds the time.
		ev.cost, ev.stopMsg = 0, ""
	}
	r := &ResolvedAction{Action: f.a, ForRow: f.ac.deferWhen, Table: f.ac.table, RowGVR: f.ac.rowGVR, Step: f.ac.step, Form: ev.check, ev: ev, n: f.n, s: f.s}
	switch {
	case key != "":
		if !f.ac.bulk || f.ac.rowGVR != "" {
			return nil, ErrTakesNoRow
		}
		ev.fresh()
		r.ForRow, r.s = false, f.rows[key]
		if r.s == nil {
			return nil, ErrRowGone
		}
		if r.Action = ev.drawAction(f.n, r.s, f.k, actionCtx{row: true, bulk: true}); r.Action == nil {
			return nil, ErrNoAction
		}
	case f.ac.bulk && f.ac.rowGVR == "":
		return nil, ErrBulkAction
	case !r.ForRow && row != nil:
		return nil, ErrTakesNoRow
	case r.ForRow && row == nil:
		return r, nil
	case r.ForRow:
		ev.fresh()
		obj := withoutPlugins(row.Object)
		meta, _ := obj["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		if name == "" {
			return nil, ErrNeedsRow
		}
		ns, _ := meta["namespace"].(string)
		kind, _ := obj["kind"].(string)
		ev.rowMeta, ev.rowRef = meta, &Ref{GVR: f.ac.rowGVR, Kind: kind, Namespace: ns, Name: name, own: true}
		ev.bindOutput(row.Output, true)
		s := *f.s
		s.row, s.has = obj, s.has|hasRow
		r.s = &s
		if r.Action = ev.action(f.n, r.s, f.k, actionCtx{viewRow: true, bulk: f.ac.bulk, step: f.ac.step}); r.Action == nil {
			return nil, ErrNoAction
		}
	}
	if r.State != "" || r.Disabled {
		return r, nil
	}
	if err := r.resolveEffect(); err != nil && r.Form.OK() {
		return nil, err
	}
	return r, nil
}

// fresh gives what is evaluated next the room of a whole model.
func (ev *ev) fresh() {
	ev.nodes, ev.bytes, ev.cut, ev.notices, ev.noticeSeen = 0, 0, false, nil, nil
}

// OwnTarget: it acts on the object the panel is about, or on its row.
func (r *ResolvedAction) OwnTarget() bool { return r.Target != nil && r.Target.own }

// ReadsRow: what it does may depend on more of its row than which object it is.
func (r *ResolvedAction) ReadsRow() bool { return r.ForRow && effectReadsRow(r.n) }

func effectReadsRow(n *pnode) bool {
	for k, f := range n.f {
		switch k {
		case "when", "disabledWhen", "disabledReason", "confirm", "onSuccess":
			// They decide whether it runs, and what is said of it.
			continue
		}
		// A table's let may read the row, and plugins is the row's.
		if textReads(f, nRow) || textReads(f, nPlugins) || textReads(f, nLet) || f.node != nil && effectReadsRow(f.node) {
			return true
		}
	}
	return false
}

var errTooLarge = errors.New("the action carries more than one action may")

func (r *ResolvedAction) resolveEffect() error {
	ev, n := r.ev, r.n
	ev.fresh()
	var e el
	raw := func(f *field) any {
		if f == nil {
			return nil
		}
		if f.expr == nil {
			return normalise(f.raw)
		}
		x := ev.eval(f.expr, r.s)
		if !e.take(x) {
			return nil
		}
		v, err := exactJSON(x.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
		}
		return v
	}
	eff := Effect{Perform: Perform{Kind: r.Kind}, HasInput: r.s.has&hasInput != 0 && len(r.s.input) > 0}
	if eff.HasInput {
		eff.Input = r.s.input
	}
	switch r.Kind {
	case "open", "navigate", "external", "refresh", "dialog", "openPanel":
		b := &Action{Kind: r.Kind}
		ev.payload(b, n, r.s, &e)
		eff.Ref, eff.In, eff.Navigate, eff.URL, eff.Refresh = b.Ref, b.In, b.Navigate, b.URL, b.Refresh
		eff.Dialog, eff.Params, eff.Panel, eff.Container, eff.Port = b.Dialog, b.Params, b.Panel, b.Container, b.Port
		if r.Kind == "openPanel" {
			eff.Target = r.Target
		}
	case "copy":
		if f := n.get("copy"); f != nil && f.expr != nil {
			if x := ev.eval(f.expr, r.s); e.take(x) {
				if eff.Text = ev.textOf(x.v); len(eff.Text) > maxEffectWork {
					return errTooLarge
				}
			}
		}
	case "command":
		eff.Command = n.litString("command")
		args := n.child("args")
		for _, k := range args.keys() {
			if eff.Args == nil {
				eff.Args = map[string]any{}
			}
			eff.Args[k] = raw(args.f[k])
		}
	case "patch":
		p := n.child("patch")
		eff.Patch = &PatchEffect{Body: raw(p.get("body")), Type: orText(p.litString("type"), "merge"), Subresource: p.litString("subresource"), IfUnchanged: p.litBool("ifUnchanged", false)}
		r.Secret = r.secretIn(p.get("body"), eff.Patch.Body)
		if u := p.child("undo"); u != nil {
			eff.Patch.Undo = raw(u.get("body"))
			r.SecretUndo = r.secretIn(u.get("body"), eff.Patch.Undo)
		}
	case "apply":
		f := n.child("apply").get("object")
		obj, ok := raw(f).(map[string]any)
		switch {
		case e.failed():
		case !ok:
			return errors.New("apply.object is not an object")
		default:
			if err := f.expr.CheckObject(obj); err != nil {
				return err
			}
			r.Secret = r.secretIn(f, obj)
			for _, at := range r.Secret {
				if len(at) == 0 || at[0] == "metadata" && (len(at) == 1 || at[1] == "name" || at[1] == "namespace") {
					return errors.New("the name of the object to apply may not come from a sensitive field")
				}
			}
			meta, _ := obj["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			if name == "" {
				return errors.New("the object to apply has no name")
			}
			if err := checkNames("apply", ns, name); err != nil {
				return err
			}
			kind, _ := obj["kind"].(string)
			r.Target = &Ref{GVR: f.expr.Target, Kind: kind, Namespace: ns, Name: name}
			eff.Apply = &ApplyEffect{Object: obj, Mode: orText(n.child("apply").litString("mode"), "create")}
		}
	case "delete":
		eff.Delete = &DeleteEffect{Propagation: orText(n.child("delete").litString("propagation"), "background")}
	case "download":
		d := n.child("download")
		eff.Download = map[string]any{"content": raw(d.get("content")), "data": d.litString("data"), "filename": r.Filename, "mime": r.Mime}
	}
	switch {
	case e.st == stPending:
		return ErrLoading
	case e.failed():
		return errors.New(orText(e.msg, "the action could not be evaluated"))
	case ev.stopMsg != "":
		return errors.New(ev.stopMsg)
	case ev.cut || len(ev.notices) > 0:
		return errTooLarge
	}
	r.Effect = eff
	return nil
}

// secretIn finds where v, the value of f, depends on a sensitive input: where it
// is another one when that reads as templates show it.
func (r *ResolvedAction) secretIn(f *field, v any) [][]string {
	if f == nil || f.expr == nil || !f.expr.Secret {
		return nil
	}
	x := r.ev.eval(f.expr, r.s.blind())
	if !x.ok() {
		return [][]string{{}}
	}
	return unequal(v, x.v, nil)
}

func unequal(a, b any, at []string) (out [][]string) {
	switch x := a.(type) {
	case map[string]any:
		if y, ok := b.(map[string]any); ok && maps.EqualFunc(x, y, func(any, any) bool { return true }) {
			for _, k := range slices.Sorted(maps.Keys(x)) {
				out = append(out, unequal(x[k], y[k], append(slices.Clone(at), k))...)
			}
			return out
		}
	case []any:
		if y, ok := b.([]any); ok && len(x) == len(y) {
			for i := range x {
				out = append(out, unequal(x[i], y[i], append(slices.Clone(at), strconv.Itoa(i)))...)
			}
			return out
		}
	}
	if !reflect.DeepEqual(a, b) {
		out = [][]string{append([]string{}, at...)}
	}
	return out
}

func (n *pnode) keys() []string {
	if n == nil {
		return nil
	}
	out := make([]string, 0, len(n.f))
	for k := range n.f {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// exactJSON is a value an action sends, as JSON: whatever cannot be sent as
// it is, is an error, never something close to it.
func exactJSON(v any) (any, error) {
	if celenv.SizeOf(v, maxEffectWork) > maxEffectWork {
		return nil, errTooLarge
	}
	return exactValue(v, 0)
}

func exactValue(v any, depth int) (any, error) {
	if depth > 200 {
		return nil, errors.New("the value nests deeper than 200 levels")
	}
	switch t := v.(type) {
	case nil, bool, string, int64, uint64, int, json.Number:
		return v, nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, errors.New("the value holds a number that is not finite")
		}
		return v, nil
	case time.Time:
		return t.UTC().Format(time.RFC3339), nil
	case time.Duration:
		return t.String(), nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			y, err := exactValue(x, depth+1)
			if err != nil {
				return nil, err
			}
			out[k] = y
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			y, err := exactValue(x, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = y
		}
		return out, nil
	}
	return nil, fmt.Errorf("the value holds %s, which is no JSON", describeValue(v))
}

func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		// Unequal to every other.
		return "unreadable: " + err.Error()
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type drawnAction struct {
	ID, Label, Kind string
	Mutates         bool
	Target, Ref     *Ref
	In, Origin      string
	To, GVR         string
	Page, Tab       string
	Dialog, Panel   string
	Container       string
	Port            int
}

// Drawn stands for what the user could read off the action: its words, its
// object, and for a link the site. It must not change by itself while time
// passes. A view table's row is not in the model, so what reads it is left
// out: the row's UID stands for it. Nor is the object of an apply, which may be
// named after the time; the confirmation shows it.
func (r *ResolvedAction) Drawn() string {
	d := drawnAction{ID: r.ID, Label: r.Label, Kind: r.Kind, Mutates: r.Mutates, Dialog: r.Dialog, Panel: r.Panel}
	if r.ForRow {
		return digest(d)
	}
	d.Ref, d.In, d.Container, d.Port = r.Ref, r.In, r.Container, r.Port
	if r.Effect.Apply == nil {
		d.Target = r.Target
	}
	if u, err := url.Parse(r.URL); err == nil && r.URL != "" {
		d.Origin = u.Scheme + "://" + u.Host
	}
	if n := r.Navigate; n != nil {
		d.To, d.GVR, d.Page, d.Tab = n.To, n.GVR, n.Page, n.Tab
	}
	return digest(d)
}

// Does stands for everything the action would do, and to what.
func (r *ResolvedAction) Does() string {
	return digest(struct {
		ID, Label, Kind string
		Mutates         bool
		Target          *Ref
		Effect          Effect
	}{r.ID, r.Label, r.Kind, r.Mutates, r.Target, r.Effect})
}

// Success is what an action's onSuccess asks for.
type Success struct {
	Toast string `json:"toast,omitzero"`
	// Refresh names data sources to run again.
	Refresh []string `json:"refresh,omitzero"`
	// Then is a navigation.
	Then  *Perform `json:"then,omitzero"`
	Close bool     `json:"close,omitzero"`
	Stay  bool     `json:"stay,omitzero"`
	// Next is the key of the action that onSuccess runs: the click goes on with it,
	// as a request After this one.
	Next string `json:"next,omitzero"`
}

// Succeeded evaluates onSuccess with result bound. What fails in it is left
// out: the action was done.
func (r *ResolvedAction) Succeeded(ctx context.Context, result map[string]any) (out Success) {
	defer func() {
		if r := recover(); r != nil {
			caught.Log(ctx, "evaluating a template", r)
			out = Success{}
		}
	}()
	os := r.n.child("onSuccess")
	if os == nil {
		return Success{}
	}
	if result == nil {
		result = map[string]any{}
	}
	ev := r.ev
	// It has a time budget of its own.
	ev.ctx = ctx
	ev.fresh()
	s := *r.s
	s.items = append(append([]binding(nil), s.items...), binding{nResult, result})
	out = Success{Refresh: os.get("refresh").strsOrNil(), Close: os.litBool("close", false), Stay: os.litBool("stay", false)}
	if f := os.get("toast"); f != nil && !(r.bulk && ofOneRow(f)) {
		if x := ev.text(f, &s); x.ok() {
			out.Toast = ev.out(x.str())
		}
	}
	if n := os.child("navigate"); n != nil && !r.bulk {
		a := ev.drawAction(n, &s, "then", actionCtx{viewRow: ev.rowRef != nil})
		if a != nil && a.State == "" && !a.Disabled && slices.Contains(navigateKinds, a.Kind) {
			out.Then = &Perform{Kind: a.Kind, Ref: a.Ref, In: a.In, Navigate: a.Navigate}
		}
	}
	return out
}
