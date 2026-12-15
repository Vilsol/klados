package tmpl

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/cel-go/common/types"
)

// Host is what the host knows besides the object.
type Host struct {
	Cluster    string
	ReadOnly   bool
	Now        time.Time
	Namespaces []string
	Plugin     string
	Version    string
}

func (h Host) binding() map[string]any {
	ns := make([]any, len(h.Namespaces))
	for i, n := range h.Namespaces {
		ns[i] = n
	}
	return map[string]any{
		"cluster":    h.Cluster,
		"readOnly":   h.ReadOnly,
		"now":        h.Now,
		"namespaces": ns,
		"plugin":     map[string]any{"name": h.Plugin, "version": h.Version},
	}
}

// ViewQuery is a view table's source, its expressions already compiled.
type ViewQuery struct {
	GVR        string
	Namespaces []string
	// Filter and Sort are evaluated per row object by the source: in the
	// product they are `cel:` cells of a realtime View.
	Filter *Expr
	Sort   *Expr
	Desc   bool
	Limit  int
}

// ViewSource answers view tables: a realtime View in the product, fixture
// objects in the gallery.
type ViewSource interface {
	Query(q ViewQuery) (rows []map[string]any, total int, err error)
}

// Expr is a compiled expression a ViewSource evaluates over one row object.
type Expr struct{ p *prog }

// Eval returns the expression's plain value for obj; a missing field is nil.
func (e *Expr) Eval(obj map[string]any) (any, error) {
	val, _, err := e.p.prg.Eval(&act{obj: obj})
	if err != nil {
		if missing(err) {
			return nil, nil
		}
		return nil, err
	}
	if er, ok := val.(*types.Err); ok {
		if missing(er) {
			return nil, nil
		}
		return nil, er
	}
	return unwrap(val)
}

// Env is one evaluation's input.
type Env struct {
	// The object of a per-object slot, as the Projector sees it: its
	// top-level fields, plus `plugins` with the enricher outputs.
	Object map[string]any
	Host   Host
	// The data function's result; nil while it is pending.
	Result    any
	ResultErr error
	Views     ViewSource
	// Cells, when set, holds values already computed elsewhere (the
	// Projector's `cel:` cells), by expression text; such expressions are
	// not evaluated again.
	Cells map[string]any
}

// Diag is an expression that failed during evaluation (not a missing field).
type Diag struct {
	Expr string
	Err  string
}

type evaluator struct {
	c     *Compiled
	env   *Env
	host  any
	diags []Diag
}

// Evaluate resolves c against env. The view model is always complete;
// failed expressions show as error states and are listed in the diagnostics.
func (c *Compiled) Evaluate(env *Env) (View, []Diag) {
	ev := &evaluator{c: c, env: env, host: env.Host.binding()}
	t := c.T
	v := View{Plugin: c.Plugin, Slot: t.Slot, ID: t.ID}
	base := ev.act(nil)
	v.Label = ev.text(&t.Label, base)
	if t.Data != nil && env.Result == nil {
		if env.ResultErr != nil {
			v.Error = fmt.Sprintf("plugin %s: data function %s failed: %v", c.Plugin, t.Data.Fn, env.ResultErr)
		} else {
			v.Error = "pending"
		}
		return v, ev.diags
	}
	v.Blocks = ev.blocks(t.Blocks, base)
	if t.Value != nil {
		val := ev.value(t.Value, base)
		v.Value = &val
	}
	if t.Action != nil {
		if a, ok := ev.action(t.Action, 0, base); ok {
			v.Action = &a
		}
	}
	return v, ev.diags
}

func (ev *evaluator) act(obj map[string]any) *act {
	if obj == nil {
		obj = ev.env.Object
	}
	return &act{obj: obj, host: ev.host, result: ev.env.Result, base: true}
}

// eval runs the expression at src. ok is false when it failed (an error
// state); a missing field is (nil, true).
func (ev *evaluator) eval(src *string, a *act) (any, bool, string) {
	p := ev.c.exprs[src]
	if p == nil {
		return nil, true, ""
	}
	if ev.env.Cells != nil && a.base && !a.hasRow && !a.hasItem && !a.hasTotal {
		if v, ok := ev.env.Cells[p.src]; ok {
			return v, true, ""
		}
	}
	return ev.run(p, a)
}

func (ev *evaluator) run(p *prog, a *act) (any, bool, string) {
	val, _, err := p.prg.Eval(a)
	if err == nil {
		if e, isErr := val.(*types.Err); isErr {
			err = e
		}
	}
	if err != nil {
		if missing(err) {
			return nil, true, ""
		}
		ev.diags = append(ev.diags, Diag{Expr: p.src, Err: err.Error()})
		return nil, false, err.Error()
	}
	out, err := unwrap(val)
	if err != nil {
		ev.diags = append(ev.diags, Diag{Expr: p.src, Err: err.Error()})
		return nil, false, err.Error()
	}
	return out, true, ""
}

func (ev *evaluator) truthy(src *string, a *act) bool {
	if *src == "" {
		return true
	}
	v, _, _ := ev.eval(src, a)
	return v == true
}

func (ev *evaluator) text(src *string, a *act) string {
	in := ev.c.texts[src]
	if in == nil {
		return *src
	}
	var b strings.Builder
	for i, p := range in.progs {
		b.WriteString(in.lits[i])
		v, ok, _ := ev.run(p, a)
		if !ok {
			b.WriteString("!")
			continue
		}
		b.WriteString(textOf(v))
	}
	b.WriteString(in.lits[len(in.lits)-1])
	return b.String()
}

func (ev *evaluator) blocks(bs []Block, a *act) []VBlock {
	out := make([]VBlock, 0, len(bs))
	for i := range bs {
		bl := &bs[i]
		if !ev.truthy(&bl.When, a) {
			continue
		}
		switch {
		case bl.Section != nil:
			out = append(out, VBlock{Type: "section", Title: ev.text(&bl.Section.Title, a), Blocks: ev.blocks(bl.Section.Blocks, a)})
		case bl.Fields != nil:
			vb := VBlock{Type: "fields", Inline: bl.Fields.Inline}
			for j := range bl.Fields.Items {
				f := &bl.Fields.Items[j]
				if !ev.truthy(&f.When, a) {
					continue
				}
				vb.Fields = append(vb.Fields, VField{Label: ev.text(&f.Label, a), Value: ev.value(&f.Value, a)})
			}
			if len(vb.Fields) > 0 {
				out = append(out, vb)
			}
		case bl.Table != nil:
			out = append(out, VBlock{Type: "table", Table: ev.table(bl.Table, a)})
		case bl.Text != nil:
			v := VValue{Kind: KindText, Text: ev.text(bl.Text, a), Tone: ev.tone(&bl.Tone, a)}
			out = append(out, VBlock{Type: "text", Text: &v})
		case bl.Actions != nil:
			vb := VBlock{Type: "actions"}
			for j, act := range bl.Actions {
				if va, ok := ev.action(act, j, a); ok {
					vb.Actions = append(vb.Actions, va)
				}
			}
			if len(vb.Actions) > 0 {
				out = append(out, vb)
			}
		}
	}
	return out
}

func (ev *evaluator) table(t *Table, a *act) *VTable {
	vt := &VTable{Columns: make([]VColumn, len(t.Columns))}
	for i, c := range t.Columns {
		vt.Columns[i] = VColumn{Label: c.Label, Align: c.Align}
	}
	if t.View != nil {
		vt.Source, vt.GVR = "view", t.View.GVR
		q := ViewQuery{GVR: t.View.GVR, Desc: t.View.Desc, Limit: ViewWindow}
		if t.View.Namespaces != "" {
			v, _, _ := ev.eval(&t.View.Namespaces, a)
			list, _ := v.([]any)
			for _, n := range list {
				q.Namespaces = append(q.Namespaces, textOf(n))
			}
		}
		if p := ev.c.exprs[&t.View.Filter]; p != nil {
			q.Filter = &Expr{p}
		}
		if p := ev.c.exprs[&t.View.Sort]; p != nil {
			q.Sort = &Expr{p}
		}
		if ev.env.Views == nil {
			vt.Empty = "no view source"
		} else {
			rows, total, err := ev.env.Views.Query(q)
			if err != nil {
				ev.diags = append(ev.diags, Diag{Expr: "view " + q.GVR, Err: err.Error()})
			}
			vt.Total, vt.Truncated = total, total > len(rows)
			vt.Rows = make([]VRow, len(rows))
			for i, obj := range rows {
				ra := &act{obj: obj}
				vr := VRow{Key: rowKey(obj, i), Cells: make([]VValue, len(t.Columns))}
				for j := range t.Columns {
					vr.Cells[j] = ev.value(&t.Columns[j].Value, ra)
				}
				vt.Rows[i] = vr
			}
		}
	} else {
		vt.Source = "rows"
		v, ok, msg := ev.eval(&t.Rows, a)
		list, isList := v.([]any)
		switch {
		case !ok:
			vt.Empty = "error: " + msg
		case v != nil && !isList:
			ev.diags = append(ev.diags, Diag{Expr: t.Rows, Err: "rows is not a list"})
		}
		vt.Total = len(list)
		if len(list) > MaxRows {
			list, vt.Truncated = list[:MaxRows], true
		}
		vt.Rows = make([]VRow, len(list))
		ra := *a
		ra.hasRow = true
		for i, row := range list {
			ra.row = row
			vr := VRow{Key: rowKey(row, i), Cells: make([]VValue, len(t.Columns))}
			for j := range t.Columns {
				vr.Cells[j] = ev.value(&t.Columns[j].Value, &ra)
			}
			vt.Rows[i] = vr
		}
	}
	vt.Empty = firstNonEmpty(vt.Empty, ev.text(&t.Empty, a))
	fa := *a
	fa.total, fa.hasTotal = int64(vt.Total), true
	vt.Footer = ev.text(&t.Footer, &fa)
	vt.Title = ev.text(&t.Title, &fa)
	return vt
}

func rowKey(row any, i int) string {
	if m, ok := row.(map[string]any); ok {
		if meta, ok := m["metadata"].(map[string]any); ok {
			if uid, ok := meta["uid"].(string); ok && uid != "" {
				return uid
			}
			if name, ok := meta["name"].(string); ok {
				ns, _ := meta["namespace"].(string)
				return ns + "/" + name
			}
		}
	}
	return strconv.Itoa(i)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (ev *evaluator) tone(src *string, a *act) Tone {
	if *src == "" {
		return ""
	}
	v, _, _ := ev.eval(src, a)
	s, _ := v.(string)
	switch Tone(s) {
	case ToneNeutral, ToneOK, ToneWarn, ToneError, ToneInfo:
		return Tone(s)
	case "":
		return ""
	}
	ev.diags = append(ev.diags, Diag{Expr: *src, Err: fmt.Sprintf("unknown tone %q (neutral, ok, warn, error, info)", s)})
	return ToneNeutral
}

func (ev *evaluator) value(v *Value, a *act) VValue {
	k, _ := v.kindExpr()
	out := VValue{Kind: k, Tone: ev.tone(&v.Tone, a)}
	if v.Tooltip != "" {
		t, _, _ := ev.eval(&v.Tooltip, a)
		out.Tooltip = textOf(t)
	}
	var src *string
	switch k {
	case KindText:
		src = &v.Text
	case KindBadge:
		src = &v.Badge
	case KindAge:
		src = &v.Age
	case KindProgress:
		src = &v.Progress
	case KindRef:
		src = &v.Ref
	case KindChips:
		src = &v.Chips
	}
	val, ok, msg := ev.eval(src, a)
	if !ok {
		out.State, out.Error = StateError, msg
		return out
	}
	switch k {
	case KindText, KindBadge:
		out.Text = textOf(val)
	case KindAge:
		switch t := val.(type) {
		case time.Time:
			out.Time = t.UTC().Format(time.RFC3339)
		case string:
			if _, err := time.Parse(time.RFC3339, t); err == nil {
				out.Time = t
			} else {
				out.Text = t
			}
		}
	case KindProgress:
		var f float64
		switch n := val.(type) {
		case float64:
			f = n
		case int64:
			f = float64(n)
		case nil:
			return out
		default:
			out.State, out.Error = StateError, fmt.Sprintf("progress needs a number, got %T", val)
			return out
		}
		if math.IsNaN(f) {
			return out
		}
		f = math.Max(0, math.Min(1, f))
		out.Fraction = &f
		out.Text = ev.text(&v.Label, a)
	case KindRef:
		if val == nil {
			return out
		}
		m, isMap := val.(map[string]any)
		if !isMap {
			out.State, out.Error = StateError, "ref needs a map {gvr | group+kind, namespace?, name}"
			return out
		}
		r := &VRef{GVR: str(m["gvr"]), Group: str(m["group"]), Kind: str(m["kind"]), Namespace: str(m["namespace"]), Name: str(m["name"])}
		if r.Name == "" || (r.GVR == "" && r.Kind == "") {
			out.State, out.Error = StateError, "ref needs name and gvr (or kind)"
			return out
		}
		out.Ref = r
		out.Text = firstNonEmpty(str(m["text"]), r.Name)
	case KindChips:
		list, _ := val.([]any)
		if len(list) > MaxRows {
			list = list[:MaxRows]
		}
		ia := *a
		ia.hasItem = true
		for _, item := range list {
			ia.item = item
			c := VValue{Kind: KindBadge, Text: textOf(item)}
			if v.Item != nil {
				if v.Item.Text != "" {
					t, ok, msg := ev.eval(&v.Item.Text, &ia)
					if !ok {
						c.State, c.Error = StateError, msg
					}
					c.Text = textOf(t)
				}
				c.Tone = ev.tone(&v.Item.Tone, &ia)
				if v.Item.Tooltip != "" {
					t, _, _ := ev.eval(&v.Item.Tooltip, &ia)
					c.Tooltip = textOf(t)
				}
			}
			out.Chips = append(out.Chips, c)
		}
	}
	return out
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return textOf(v)
}

// ReadOnlyReason is what a mutating action says while the cluster is
// read-only.
const ReadOnlyReason = "Read-only mode is on for this cluster"

func (ev *evaluator) action(ac *Action, i int, a *act) (VAction, bool) {
	if !ev.truthy(&ac.When, a) {
		return VAction{}, false
	}
	out := VAction{ID: ac.ID, Label: ev.text(&ac.Label, a)}
	switch {
	case ac.Open != "":
		out.Kind = "open"
		v, ok, msg := ev.eval(&ac.Open, a)
		m, _ := v.(map[string]any)
		if !ok || m == nil {
			out.Disabled, out.DisabledReason = true, firstNonEmpty(msg, "nothing to open")
		} else {
			out.Ref = &VRef{GVR: str(m["gvr"]), Group: str(m["group"]), Kind: str(m["kind"]), Namespace: str(m["namespace"]), Name: str(m["name"])}
		}
	case ac.Copy != "":
		out.Kind = "copy"
		v, ok, msg := ev.eval(&ac.Copy, a)
		if !ok {
			out.Disabled, out.DisabledReason = true, msg
		}
		out.Copy = textOf(v)
	default:
		out.Kind, out.Command = "command", ac.Command
		out.Mutates = ac.Mutates != nil && *ac.Mutates
		out.Confirm = ev.text(&ac.Confirm, a)
	}
	if out.ID == "" {
		out.ID = fmt.Sprintf("%s-%d", out.Kind, i)
	}
	switch {
	case out.Mutates && ev.env.Host.ReadOnly:
		out.Disabled, out.DisabledReason = true, ReadOnlyReason
	case ac.DisabledWhen != "" && func() bool { v, _, _ := ev.eval(&ac.DisabledWhen, a); return v == true }():
		out.Disabled, out.DisabledReason = true, ev.text(&ac.DisabledReason, a)
	}
	return out, true
}
