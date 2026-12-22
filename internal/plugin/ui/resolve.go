package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"time"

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
	// ErrLoading: something it reads is still loading.
	ErrLoading = errors.New("the action is still loading")
)

// maxEffectWork bounds what one action sends or gives, in celenv's work
// units, which are at least its bytes.
const maxEffectWork = 4 << 20

type wanted struct {
	key   string
	found []foundAction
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
	Dialog    string         `json:"dialog,omitzero"`
	Params    map[string]any `json:"params,omitzero"`
	Panel     string         `json:"panel,omitzero"`
	Container string         `json:"container,omitzero"`

	Command string         `json:"command,omitzero"`
	Args    map[string]any `json:"args,omitzero"`
	// HasInput: the action submits form values.
	HasInput bool           `json:"hasInput,omitzero"`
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
	// Form is the check of the form that the action submits, with the values it
	// is resolved with; nil for every other action. Nothing may run unless
	// Form.OK. The Effect is made of Form.Values.
	Form *FormCheck

	ev *ev
	n  *pnode
	s  *bind
}

// ResolveAction finds the action of that key in the panel t (its dialog, when
// given) draws with in. row is the row a view table's action runs on.
func ResolveAction(ctx context.Context, t *Template, dialog string, in *Bindings, key string, row *Row) (out *ResolvedAction, err error) {
	ev := newEv(ctx, t, in)
	ev.want = &wanted{key: key}
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("%s: the evaluator failed: %v", t.File, r)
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
	f := ev.want.found[0]
	ev.want = nil
	r := &ResolvedAction{Action: f.a, ForRow: f.ac.deferWhen, Table: f.ac.table, RowGVR: f.ac.rowGVR, Form: ev.check, ev: ev, n: f.n, s: f.s}
	switch {
	case f.ac.noConfirm:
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
		if r.Action = ev.drawAction(f.n, r.s, f.k, actionCtx{viewRow: true}); r.Action == nil {
			return nil, ErrNoAction
		}
	}
	if r.State != "" || r.Disabled {
		return r, nil
	}
	if err := r.resolveEffect(); err != nil {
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
	switch r.Kind {
	case "open", "navigate", "external", "refresh", "dialog", "openPanel":
		b := &Action{Kind: r.Kind}
		ev.payload(b, n, r.s, &e)
		eff.Ref, eff.In, eff.Navigate, eff.URL, eff.Refresh = b.Ref, b.In, b.Navigate, b.URL, b.Refresh
		eff.Dialog, eff.Params, eff.Panel, eff.Container = b.Dialog, b.Params, b.Panel, b.Container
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
		if u := p.child("undo"); u != nil {
			eff.Patch.Undo = raw(u.get("body"))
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
			meta, _ := obj["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			if name == "" {
				return errors.New("the object to apply has no name")
			}
			if err := checkNames("apply", ns, name); err != nil {
				return err
			}
			r.Target = &Ref{GVR: f.expr.Target, Namespace: ns, Name: name}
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
	d.Ref, d.In, d.Container = r.Ref, r.In, r.Container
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
}

// Succeeded evaluates onSuccess with result bound. What fails in it is left
// out: the action was done.
func (r *ResolvedAction) Succeeded(ctx context.Context, result map[string]any) (out Success) {
	defer func() {
		if recover() != nil {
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
	if f := os.get("toast"); f != nil {
		if x := ev.text(f, &s); x.ok() {
			out.Toast = ev.out(x.str())
		}
	}
	if n := os.child("navigate"); n != nil {
		a := ev.drawAction(n, &s, "then", actionCtx{viewRow: ev.rowRef != nil})
		if a != nil && a.State == "" && !a.Disabled && slices.Contains(navigateKinds, a.Kind) {
			out.Then = &Perform{Kind: a.Kind, Ref: a.Ref, In: a.In, Navigate: a.Navigate}
		}
	}
	return out
}
