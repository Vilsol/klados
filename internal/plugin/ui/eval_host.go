package ui

import (
	"fmt"
	"strings"
	"time"
)

// Host blocks (4.7), forms and inputs (4.8) and dialogs (4.9): resolved as
// far as a renderer needs to draw them. The host streams their data (T24),
// queries Prometheus (T25), evaluates validate and returns field errors
// (T27) and runs multi-step flows (T29).

func (ev *ev) hostBlock(t string, n *pnode, s *bind, k string) *Block {
	b := &Block{T: t, K: k}
	var e el
	spec := n.child(t)
	refOf := func(key string, self bool) *Ref {
		f := spec.get(key)
		if f == nil || f.expr == nil {
			if !self {
				return nil
			}
			r := ev.selfRef(s)
			if r == nil {
				e.take(res{st: stUnavailable, msg: "this place shows no object"})
			}
			return r
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil
		}
		if isEmpty(r.v) {
			e.take(res{st: stUnavailable, msg: fmt.Sprintf("%s: %s is empty", ev.t.File, key)})
			return nil
		}
		ref, err := ev.ref(f.expr, r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return nil
		}
		return ref
	}
	str := func(key string) string {
		f := spec.get(key)
		if f == nil || f.expr == nil {
			return ""
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return ""
		}
		return ev.out(ev.textOf(r.v))
	}
	switch t {
	case "events":
		b.For = refOf("for", true)
		b.Types = append(b.Types, spec.get("types").strsOrNil()...)
		b.Compact = spec.litBool("compact", false)
		if b.Compact {
			b.Limit = spec.litInt("limit", 5)
		} else {
			b.Limit = spec.litInt("limit", 0)
		}
	case "logs":
		if spec.has("pod") {
			b.Pod = refOf("pod", false)
		} else if sel := spec.child("selector"); sel != nil {
			sl := &Selector{Labels: map[string]string{}}
			if r := ev.eval(sel.get("namespace").expr, s); e.take(r) {
				sl.Namespace = ev.out(ev.textOf(r.v))
			}
			if r := ev.eval(sel.get("labels").expr, s); e.take(r) {
				m, _ := r.v.(map[string]any)
				labels, err := labelTerms(m)
				if err == nil {
					err = checkNames("labels", labels...)
				}
				if err != nil {
					e.take(ev.fail(sel.get("labels").expr, stError, err.Error(), "type"))
				}
				for _, l := range labels {
					key, v, _ := strings.Cut(ev.ident(l), "=")
					sl.Labels[key] = v
				}
			}
			b.Selector = sl
		}
		b.Container = str("container")
		follow := spec.litBool("follow", true)
		b.Follow = &follow
		b.Previous = spec.litBool("previous", false)
		b.Timestamps = spec.litBool("timestamps", false)
		b.Tail = spec.litInt("tail", 500)
	case "chart":
		ev.chart(b, spec, s, &e)
	case "terminal":
		b.Pod = refOf("pod", false)
		b.Container = str("container")
		b.Command = append(b.Command, spec.get("command").strsOrNil()...)
		if ev.in.Host.ReadOnly {
			b.ReadOnly = ev.readOnly()
		}
	case "related", "metadata":
		b.For = ev.selfRef(s)
		if b.For == nil {
			e.take(res{st: stUnavailable, msg: "this place shows no object"})
		}
	case "yaml":
		b.For = refOf("for", true)
		b.Editable = spec.litBool("editable", false)
		if b.Editable && ev.in.Host.ReadOnly {
			b.ReadOnly = ev.readOnly()
		}
	}
	return ev.failed(b, &e)
}

func (f *field) strsOrNil() []string {
	if f == nil {
		return nil
	}
	return f.strs
}

// chart resolves a chart's series: data points now; usage for the
// renderer's own sparkline source; PromQL queries are T25's.
func (ev *ev) chart(b *Block, spec *pnode, s *bind, e *el) {
	b.Kind = orText(spec.litString("kind"), "line")
	b.Unit = orText(spec.litString("unit"), "auto")
	b.Range = orText(spec.litString("range"), "1h")
	b.Min = orText(spec.litString("min"), "zero")
	b.Height = orText(spec.litString("height"), "m")
	b.Series = []*Series{}
	for _, sn := range spec.list("series") {
		ser := &Series{Unit: sn.litString("unit")}
		if r := ev.text(sn.get("label"), s); e.take(r) {
			ser.Label = ev.out(r.str())
		}
		switch {
		case sn.has("usage"):
			ser.Usage, ser.Ref = sn.litString("usage"), ev.selfRef(s)
		case sn.has("data"):
			f := sn.get("data")
			r := ev.eval(f.expr, s)
			if !r.ok() {
				ser.State, ser.Error = r.st.state(), r.msg
				break
			}
			list, _ := r.v.([]any)
			if len(list) > MaxPagedRows {
				list = list[len(list)-MaxPagedRows:]
			}
			for _, p := range list[:ev.points(len(list), chartPointBytes)] {
				m, _ := p.(map[string]any)
				at, err := readTime(m["t"])
				v, ok := toFloat(m["v"])
				if err != nil || !ok {
					r := ev.fail(f.expr, stError, "a chart point is {t: time, v: number}", "type")
					ser.State, ser.Error, ser.Points = r.st.state(), r.msg, nil
					break
				}
				ser.Points = append(ser.Points, Point{T: at.Format(time.RFC3339), V: v})
			}
		case sn.has("query"):
			ser.State, ser.Error = stateUnavailable, "Prometheus queries are not available yet"
		}
		b.Series = append(b.Series, ser)
	}
	for _, mn := range spec.list("markers") {
		f := mn.get("value")
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		v, ok := toFloat(r.v)
		if !ok {
			if q, err := readQuantity(r.v); err == nil {
				v, ok = q.AsApproximateFloat64(), true
			}
		}
		if !ok {
			continue
		}
		cm := ChartMarker{Value: v}
		if lr := ev.text(mn.get("label"), s); e.take(lr) {
			cm.Label = ev.out(lr.str())
		}
		if tone, tr := ev.tone(mn.get("tone"), s); e.take(tr) {
			cm.Tone = tone
		}
		b.Markers = append(b.Markers, cm)
	}
}

// form resolves a form (4.8.1): its inputs with their current values, and
// its submit. A form whose submit mutates is read-only on a read-only
// cluster.
func (ev *ev) form(f *pnode, s *bind, k string) *Block {
	b := &Block{T: "form", K: k, ID: f.litString("id"), Layout: orText(f.litString("layout"), "stack"), Live: f.litBool("live", false)}
	is := ev.withInputs(f.list("inputs"), s)
	if sub := f.child("submit"); sub != nil {
		b.Submit = ev.action(sub, is, k+":submit", actionCtx{})
		if b.Submit != nil {
			if sl := f.get("submitLabel"); sl != nil {
				if r := ev.text(sl, is); r.ok() {
					b.Submit.Label = ev.out(r.str())
				}
			}
			if b.Submit.ReadOnly {
				b.ReadOnly = ev.readOnly()
			}
		}
	}
	b.Inputs = ev.inputs(f.list("inputs"), is, k, b.ReadOnly != nil)
	return b
}

// withInputs binds input: the values the renderer sent, and for the inputs
// it did not send, their defaults (evaluated when the form opens).
func (ev *ev) withInputs(list []*pnode, s *bind) *bind {
	vals := map[string]any{}
	for k, v := range ev.in.Input {
		vals[k] = v
	}
	c := *s
	c.input, c.has = vals, s.has|hasInput
	for _, n := range list {
		id := n.litString("id")
		if _, given := vals[id]; given {
			continue
		}
		if d := n.get("default"); d != nil && d.expr != nil {
			if r := ev.eval(d.expr, &c); r.ok() {
				vals[id] = r.v
			}
		}
	}
	return &c
}

var inputDefaults = map[string]map[string]int{
	"text":       {"maxLength": 1024},
	"textarea":   {"maxLength": 65536, "rows": 4},
	"keyValue":   {"maxEntries": 64},
	"stringList": {"maxItems": 64},
	"code":       {"maxLength": 1 << 20},
	"file":       {"maxSize": 1 << 20},
}

func (ev *ev) inputs(list []*pnode, s *bind, k string, readOnly bool) []*FormInput {
	out := []*FormInput{}
	for _, n := range list {
		if ev.cut || !ev.node() {
			break
		}
		if w := n.get("when"); w != nil && w.expr != nil {
			if r := ev.eval(w.expr, s); r.ok() && r.v != true {
				continue
			}
		}
		out = append(out, ev.input(n, s, k, readOnly))
	}
	return out
}

func (ev *ev) input(n *pnode, s *bind, k string, readOnly bool) *FormInput {
	id := n.litString("id")
	typ := n.litString("type")
	in := &FormInput{T: "input", K: ev.out(k + ":" + id), ID: id, Type: typ, Sensitive: n.litBool("sensitive", false)}
	var e el
	text := func(key string) string {
		f := n.get(key)
		if f == nil {
			return ""
		}
		r := ev.text(f, s)
		if !e.take(r) {
			return ""
		}
		return ev.out(r.str())
	}
	in.Label, in.Help, in.Placeholder = text("label"), text("help"), text("placeholder")
	if v, ok := s.input[id]; ok && !in.Sensitive {
		in.Value, _ = ev.jsonValue(v)
	}
	if rf := n.get("required"); rf != nil {
		if b, ok := rf.lit.(bool); ok {
			in.Required = b
		} else if rf.expr != nil {
			if r := ev.eval(rf.expr, s); e.take(r) {
				in.Required = r.v == true
			}
		}
	}
	if readOnly {
		in.Disabled, in.DisabledReason = true, ev.readOnly().Reason
	} else if f := n.get("disabledWhen"); f != nil && f.expr != nil {
		if r := ev.eval(f.expr, s); e.take(r) && r.v == true {
			in.Disabled = true
			in.DisabledReason = text("disabledReason")
		}
	}
	intp := func(key string) *int {
		if n.has(key) {
			v := n.litInt(key, 0)
			return &v
		}
		if d, ok := inputDefaults[typ][key]; ok {
			return &d
		}
		return nil
	}
	in.MinLength, in.MaxLength, in.Rows = intp("minLength"), intp("maxLength"), intp("rows")
	in.MaxEntries, in.MaxSize, in.MinItems = intp("maxEntries"), intp("maxSize"), intp("minItems")
	in.MaxItems = intp("maxItems")
	in.Pattern, in.Format, in.Unit = n.litString("pattern"), n.litString("format"), n.litString("unit")
	in.Style, in.GVR = n.litString("style"), n.litString("gvr")
	in.KeyFormat, in.ValueFormat, in.ItemFormat = n.litString("keyFormat"), n.litString("valueFormat"), n.litString("itemFormat")
	in.Language, in.As = n.litString("language"), n.litString("as")
	in.DateOnly, in.AllowCustom, in.Multi = n.litBool("dateOnly", false), n.litBool("allowCustom", false), n.litBool("multi", false)
	if f := n.get("accept"); f != nil {
		in.Accept = f.strs
	}
	if f := n.get("schema"); f != nil {
		in.Schema, _ = ev.jsonValue(normalise(f.raw))
	}
	if typ == "number" {
		step, _ := n.litFloat("step")
		if !n.has("step") {
			step = 1
		}
		integer := n.litBool("integer", true)
		in.Step, in.Integer = &step, &integer
	}
	for _, key := range []string{"min", "max"} {
		f := n.get(key)
		if f == nil {
			continue
		}
		var v any
		if f.expr != nil {
			r := ev.eval(f.expr, s)
			if !e.take(r) {
				continue
			}
			v, _ = ev.jsonValue(r.v)
		} else {
			v = normalise(f.lit)
		}
		if key == "min" {
			in.Min = v
		} else {
			in.Max = v
		}
	}
	if f := n.get("options"); f != nil {
		in.Options = ev.options(f, s, &e)
	}
	if typ == "resourcePicker" {
		if q, ok := ev.viewQuery(n, s, &e); ok {
			in.View = q
		}
	}
	if e.failed() {
		return &FormInput{T: "input", K: in.K, ID: id, Type: typ, Label: orText(in.Label, id), State: e.st.state(), Error: ev.out(e.msg), Disabled: true}
	}
	return in
}

// options resolves a select's options: a list as written, or CEL giving
// strings or {value, label, description}; at most 1,000.
func (ev *ev) options(f *field, s *bind, e *el) []Option {
	var items []any
	switch {
	case f.expr != nil:
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil
		}
		items, _ = r.v.([]any)
	default:
		if l, ok := normalise(f.raw).([]any); ok {
			items = l
		}
	}
	out := []Option{}
	for i, it := range items {
		if i >= 1000 || ev.cut {
			break
		}
		ev.bytes += 16
		switch x := it.(type) {
		case map[string]any:
			o := Option{Value: ev.textOf(x["value"])}
			if l, ok := x["label"].(string); ok {
				o.Label = l
			}
			if d, ok := x["description"].(string); ok {
				o.Description = d
			}
			out = append(out, Option{Value: ev.out(o.Value), Label: ev.out(o.Label), Description: ev.out(o.Description)})
		default:
			out = append(out, Option{Value: ev.out(ev.textOf(x))})
		}
	}
	return out
}

// dialog resolves a dialog (4.9) or a createForm flow.
func (ev *ev) dialog(d *pnode, s *bind, k string, submit *field) *Dialog {
	out := &Dialog{T: "dialog", K: k, Size: orText(d.litString("size"), "m"), SubmitLabel: "Apply", CancelLabel: "Cancel"}
	if r := ev.text(d.get("title"), s); r.ok() {
		out.Title = ev.out(r.str())
	}
	var inputs []*pnode
	if f := d.child("form"); f != nil {
		inputs = f.list("inputs")
	}
	for _, st := range d.list("steps") {
		inputs = append(inputs, st.list("inputs")...)
	}
	is := ev.withInputs(inputs, s)
	if submit == nil {
		submit = d.get("submit")
	}
	readOnly := false
	if submit != nil && submit.node != nil {
		out.Submit = ev.action(submit.node, is, k+":submit", actionCtx{})
		if out.Submit != nil && out.Submit.ReadOnly {
			out.ReadOnly, readOnly = ev.readOnly(), true
		}
	}
	for _, key := range []string{"submitLabel", "cancelLabel"} {
		if f := d.get(key); f != nil {
			if r := ev.text(f, is); r.ok() {
				if key == "submitLabel" {
					out.SubmitLabel = ev.out(r.str())
				} else {
					out.CancelLabel = ev.out(r.str())
				}
			}
		}
	}
	out.Blocks = ev.blocks(d.list("blocks"), is, k)
	if f := d.child("form"); f != nil {
		out.Inputs = ev.inputs(f.list("inputs"), is, k, readOnly)
	}
	if steps := d.list("steps"); len(steps) > 0 {
		step := 0
		out.Step = &step
		for i, st := range steps {
			if w := st.get("when"); w != nil && w.expr != nil {
				if r := ev.eval(w.expr, is); r.ok() && r.v != true {
					continue
				}
			}
			ds := &DialogStep{ID: st.litString("id")}
			if r := ev.text(st.get("title"), is); r.ok() {
				ds.Title = ev.out(r.str())
			}
			sk := fmt.Sprintf("%s.s%d", k, i)
			ds.Inputs = ev.inputs(st.list("inputs"), is, sk, readOnly)
			ds.Blocks = ev.blocks(st.list("blocks"), is, sk)
			out.Steps = append(out.Steps, ds)
		}
	}
	return out
}
