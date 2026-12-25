package ui

import (
	"fmt"
	"math"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/resource"
)

// Values (section 4.3). Each value resolves its main expression, then the
// fields every value shares: tone, tooltip, empty, copy and onClick.

// valueCtx is where a value stands.
type valueCtx struct {
	// fields: inside a fields block, where copy defaults to true.
	fields bool
	// sort: a rows table cell, which carries a typed sort key.
	sort bool
	// key places the value in the model, for the key of its onClick; in a
	// table row it is the table's key, with the row's key and the column.
	key   string
	row   string
	col   int
	inRow bool
}

func (vc valueCtx) actionKey() string {
	if vc.inRow {
		return fmt.Sprintf("%s[%s].%d", vc.key, vc.row, vc.col)
	}
	return vc.key
}

// valueKeys is the order in which a value's type key is found (a link's
// text, a bool's labels and a progress's value are fields, not types).
var valueKeys = []string{"link", "badge", "time", "duration", "since", "until", "number", "quantity", "bool", "progress", "value", "timeRange", "meter", "ref", "chips", "labels", "icon", "image", "secret", "sparkline", "text"}

func valueType(n *pnode) string {
	for _, k := range valueKeys {
		if n.has(k) {
			switch k {
			case "since", "until":
				return "duration"
			case "value", "timeRange":
				return "progress"
			}
			return k
		}
	}
	return ""
}

// value resolves a value field; nil when its when is false.
func (ev *ev) value(f *field, s *bind, vc valueCtx) *Value {
	if f == nil {
		return nil
	}
	if f.node == nil {
		// The shorthand: a bare string is {text: <it as CEL>}.
		if f.expr == nil {
			return nil
		}
		v := &Value{T: "text"}
		var e el
		r := ev.eval(f.expr, s)
		if e.take(r) {
			ev.textValue(v, r.v, vc)
		}
		ev.finish(v, &e, nil, s, vc, "")
		return v
	}
	n := f.node
	if w := n.get("when"); w != nil && w.expr != nil {
		r := ev.eval(w.expr, s)
		if r.ok() && r.v != true {
			return nil
		}
		if !r.ok() {
			v := &Value{T: valueType(n)}
			var e el
			e.take(r)
			ev.finish(v, &e, n, s, vc, "")
			return v
		}
	}
	t := valueType(n)
	v := &Value{T: t}
	var e el
	switch t {
	case "text":
		if r := ev.eval(n.get("text").expr, s); e.take(r) {
			ev.textValue(v, r.v, vc)
		}
		v.Mono = n.litBool("mono", false)
		if n.has("maxLines") {
			ml := n.litInt("maxLines", 1)
			v.MaxLines = &ml
		}
	case "badge":
		if r := ev.eval(n.get("badge").expr, s); e.take(r) && !isEmpty(r.v) {
			v.Text = ev.out(ev.textOf(r.v))
			v.Sort = v.Text
			if !n.has("tone") {
				v.Tone = toneOf(r.v)
			}
		} else if r.ok() {
			v.State = stateEmpty
		}
		v.d().Variant = n.litString("variant")
	case "time":
		ev.timeValue(v, n, s, &e)
	case "duration":
		ev.durationValue(v, n, s, &e)
	case "number":
		ev.numberValue(v, n, s, &e)
	case "quantity":
		ev.quantityValue(v, n, s, &e)
	case "bool":
		ev.boolValue(v, n, s, &e)
	case "progress":
		ev.progressValue(v, n, s, &e)
	case "meter":
		ev.meterValue(v, n, s, &e)
	case "ref":
		if r := ev.eval(n.get("ref").expr, s); e.take(r) {
			if isEmpty(r.v) {
				v.State = stateEmpty
			} else if ref, err := ev.ref(n.get("ref").expr, r.v); err != nil {
				e.take(ev.fail(n.get("ref").expr, stError, err.Error(), "type"))
			} else {
				v.Ref, v.Text = ref, ev.out(ref.Text)
				ev.wantHealth(n, ref)
				v.Sort = ref.Text
				if ref.Served != nil && !*ref.Served {
					v.Tooltip = fmt.Sprintf("Kind %s is not served by this cluster", orText(ref.Kind, ref.GVR))
				}
			}
		}
		// ref('<gvr>', …) names no kind to show.
		if v.ShowKind = n.litBool("showKind", false); v.ShowKind && v.Ref != nil && v.Ref.Kind == "" {
			v.Ref.Kind = ev.out(ev.kindOf(v.Ref.GVR))
		}
	case "link":
		ev.linkValue(v, n, s, &e)
	case "chips":
		ev.chipsValue(v, n, s, vc, &e)
	case "labels":
		ev.labelsValue(v, n, s, vc, &e)
	case "icon":
		v.d().Icon = n.litString("icon")
		if r := ev.text(n.get("label"), s); e.take(r) {
			v.d().Label = ev.out(r.str())
		}
	case "image":
		v.d().Src = ev.imageSrc(n)
		if r := ev.text(n.get("alt"), s); e.take(r) {
			v.d().Alt = ev.out(r.str())
		}
		v.d().Size = orText(n.litString("size"), "m")
	case "secret":
		ev.secretValue(v, n, s, &e)
	case "sparkline":
		ev.sparklineValue(v, n.child("sparkline"), s, &e)
		v.d().Unit = n.litString("unit")
	}
	ev.finish(v, &e, n, s, vc, t)
	return v
}

// finish applies the shared fields and the element's state.
func (ev *ev) finish(v *Value, e *el, n *pnode, s *bind, vc valueCtx, t string) {
	if n != nil && !e.failed() {
		if tone, r := ev.tone(n.get("tone"), s); e.take(r) && tone != "" {
			v.Tone = tone
		}
		if f := n.get("tooltip"); f != nil {
			if r := ev.eval(f.expr, s); e.opt(r) && !isEmpty(r.v) {
				v.Tooltip = ev.out(ev.textOf(r.v))
			}
		}
		if f := n.get("onClick"); f != nil && f.node != nil {
			v.OnClick = ev.action(f.node, s, vc.actionKey(), actionCtx{})
		}
	}
	if e.failed() {
		*v = Value{T: v.T, State: e.st.state(), Error: ev.why(e.msg)}
		return
	}
	if v.State == stateEmpty {
		v.Text, v.Sort = "", nil
		v.Empty = "—"
		if n != nil {
			if r := ev.text(n.get("empty"), s); r.ok() && n.has("empty") {
				v.Empty = ev.out(r.str())
			}
		}
		return
	}
	if e.stale {
		v.State = stateStale
	}
	if !vc.sort {
		v.Sort = nil
	} else if str, ok := v.Sort.(string); ok {
		v.Sort = ev.out(str)
	}
	ev.copy(v, n, s, vc, e)
	if e.failed() {
		*v = Value{T: v.T, State: e.st.state(), Error: ev.why(e.msg)}
	}
}

// copy resolves a value's copy button (4.2): true copies the displayed
// text, a string expression copies its value.
func (ev *ev) copy(v *Value, n *pnode, s *bind, vc valueCtx, e *el) {
	on := vc.fields
	if n != nil {
		if f := n.get("copy"); f != nil {
			switch {
			case f.expr != nil:
				if r := ev.eval(f.expr, s); e.take(r) && !isEmpty(r.v) {
					v.Copy = ev.out(ev.textOf(r.v))
				}
				return
			default:
				b, ok := f.lit.(bool)
				on = ok && b
			}
		}
	}
	if !on {
		return
	}
	switch {
	case v.T == "link":
		v.Copy = ev.out(v.d().URL)
	case v.T == "time":
		v.Copy = ev.out(v.At)
	case v.T == "chips" || v.T == "labels" || v.T == "progress" || v.T == "meter" || v.T == "icon" || v.T == "image" || v.T == "secret" || v.T == "sparkline":
	default:
		v.Copy = ev.out(v.Text)
	}
}

// tone resolves a tone field: a bare word, or CEL giving one of the words.
func (ev *ev) tone(f *field, s *bind) (string, res) {
	if f == nil {
		return "", res{}
	}
	if f.word != "" {
		return f.word, res{}
	}
	if w, ok := f.lit.(string); ok && tones[w] {
		return w, res{}
	}
	if f.expr == nil {
		return "", res{}
	}
	r := ev.eval(f.expr, s)
	if !r.ok() {
		return "", r
	}
	if isEmpty(r.v) {
		return "", r
	}
	t, _ := r.v.(string)
	if !tones[t] {
		return "", ev.fail(f.expr, stError, fmt.Sprintf("tone: %s is not one of neutral, ok, warn, error, info", describeValue(r.v)), "type")
	}
	return t, r
}

// word resolves a field that takes a bare word or CEL giving one (a time or
// number format, an intent).
func (ev *ev) word(f *field, s *bind, words []string, def string) (string, res) {
	if f == nil {
		return def, res{}
	}
	if f.word != "" {
		return f.word, res{}
	}
	if w, ok := f.lit.(string); ok {
		return w, res{}
	}
	if f.expr == nil {
		return def, res{}
	}
	r := ev.eval(f.expr, s)
	if !r.ok() || isEmpty(r.v) {
		return def, r
	}
	w, _ := r.v.(string)
	if !containsString(words, w) {
		return def, ev.fail(f.expr, stError, fmt.Sprintf("%s is not one of %s", describeValue(r.v), strings.Join(words, ", ")), "type")
	}
	return w, r
}

func (ev *ev) textValue(v *Value, x any, vc valueCtx) {
	if isEmpty(x) {
		v.State = stateEmpty
		return
	}
	v.Text = ev.out(ev.textOf(x))
	if f, ok := toFloat(x); ok {
		v.Sort = f
	} else {
		v.Sort = v.Text
	}
}

func (ev *ev) timeValue(v *Value, n *pnode, s *bind, e *el) {
	f := n.get("time")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if isEmpty(r.v) {
		v.State = stateEmpty
		return
	}
	t, err := readTime(r.v)
	if err != nil {
		e.take(ev.fail(f.expr, stError, err.Error(), "type"))
		return
	}
	v.At = t.Format(time.RFC3339)
	v.Sort = v.At
	format, fr := ev.word(n.get("format"), s, []string{"relative", "absolute", "date", "both"}, "relative")
	e.take(fr)
	v.Format = format
}

func (ev *ev) durationValue(v *Value, n *pnode, s *bind, e *el) {
	precision := n.litInt("precision", 2)
	precision = min(max(precision, 1), 3)
	for _, k := range []string{"since", "until"} {
		f := n.get(k)
		if f == nil {
			continue
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		if isEmpty(r.v) {
			v.State = stateEmpty
			return
		}
		t, err := readTime(r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return
		}
		if k == "since" {
			v.d().Since = t.Format(time.RFC3339)
			v.Sort = v.d().Since
		} else {
			v.d().Until = t.Format(time.RFC3339)
			v.Sort = v.d().Until
		}
		v.d().Precision = precision
		return
	}
	f := n.get("duration")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if isEmpty(r.v) {
		v.State = stateEmpty
		return
	}
	d, err := readDuration(r.v)
	if err != nil {
		e.take(ev.fail(f.expr, stError, err.Error(), "type"))
		return
	}
	secs := d.Seconds()
	v.Seconds = &secs
	v.Text = formatDuration(d, precision)
	v.Sort = secs
}

func (ev *ev) numberValue(v *Value, n *pnode, s *bind, e *el) {
	f := n.get("number")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if r.v == nil {
		v.State = stateEmpty
		return
	}
	num, ok := toFloat(r.v)
	if !ok {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("%s is not a number", describeValue(r.v)), "type"))
		return
	}
	_, isInt := r.v.(int64)
	def := "decimal"
	if isInt {
		def = "integer"
	}
	format, fr := ev.word(n.get("format"), s, []string{"integer", "decimal", "percent", "compact"}, def)
	if !e.take(fr) {
		return
	}
	precision := 2
	switch format {
	case "integer", "percent":
		precision = 0
	case "compact":
		precision = 1
	}
	precision = min(max(n.litInt("precision", precision), 0), 6)
	text := ev.formatNumber(r.v, format, precision)
	if format == "integer" && !isInt {
		text = ev.formatNumber(math.Round(num), "integer", 0)
	}
	if u := n.get("unit"); u != nil {
		if ur := ev.text(u, s); e.take(ur) && ur.str() != "" {
			text += " " + ur.str()
		}
	}
	v.Value, v.Text, v.Sort = num, ev.out(text), num
}

func (ev *ev) quantityValue(v *Value, n *pnode, s *bind, e *el) {
	f := n.get("quantity")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if isEmpty(r.v) {
		v.State = stateEmpty
		return
	}
	q, err := readQuantity(r.v)
	if err != nil {
		e.take(ev.fail(f.expr, stError, err.Error(), "type"))
		return
	}
	unit, ur := ev.word(n.get("unit"), s, units, "auto")
	base, br := ev.word(n.get("base"), s, []string{"binary", "decimal"}, "")
	if !e.take(ur) || !e.take(br) {
		return
	}
	val := q.AsApproximateFloat64()
	v.Value, v.d().Raw, v.Sort = val, ev.out(q.String()), val
	text := quantityText(q, unit, base)
	if of := n.get("of"); of != nil {
		or := ev.eval(of.expr, s)
		if !e.take(or) {
			return
		}
		if !isEmpty(or.v) {
			total, err := readQuantity(or.v)
			if err != nil {
				e.take(ev.fail(of.expr, stError, err.Error(), "type"))
				return
			}
			v.d().Of = total.String()
			ot := quantityText(total, unit, base)
			a, ua := splitUnit(text)
			b, ub := splitUnit(ot)
			if ua != "" && ua == ub {
				text = a + " / " + b + " " + ub
			} else {
				text = text + " / " + ot
			}
		}
	}
	v.Text = ev.out(text)
}

// units are those of a quantity.
var units = []string{"cpu", "bytes", "count", "auto"}

func (ev *ev) boolValue(v *Value, n *pnode, s *bind, e *el) {
	f := n.get("bool")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if r.v == nil {
		v.State = stateEmpty
		return
	}
	b, ok := r.v.(bool)
	if !ok {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("%s is not a bool", describeValue(r.v)), "type"))
		return
	}
	labels := []string{"Yes", "No"}
	if lf := n.get("labels"); lf != nil && len(lf.scalars) == 2 {
		for i, sf := range lf.scalars {
			if lr := ev.text(sf, s); e.take(lr) {
				labels[i] = lr.str()
			}
		}
	}
	v.Value, v.Sort = b, b
	if b {
		v.Text = ev.out(labels[0])
	} else {
		v.Text = ev.out(labels[1])
	}
}

func clamp01(f float64) float64 {
	if math.IsNaN(f) {
		return 0
	}
	return math.Max(0, math.Min(1, f))
}

func (ev *ev) progressValue(v *Value, n *pnode, s *bind, e *el) {
	switch {
	case n.has("timeRange"):
		tr := n.child("timeRange")
		var ends [2]string
		for i, k := range []string{"start", "end"} {
			f := tr.get(k)
			r := ev.eval(f.expr, s)
			if !e.take(r) {
				return
			}
			if isEmpty(r.v) {
				v.State = stateEmpty
				return
			}
			t, err := readTime(r.v)
			if err != nil {
				e.take(ev.fail(f.expr, stError, err.Error(), "type"))
				return
			}
			ends[i] = t.Format(time.RFC3339)
		}
		v.d().TimeRange = &TimeRange{Start: ends[0], End: ends[1]}
		v.Sort = ends[1]
	case n.has("progress"):
		f := n.get("progress")
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		if r.v == nil {
			v.State = stateEmpty
			return
		}
		x, ok := toFloat(r.v)
		if !ok {
			e.take(ev.fail(f.expr, stError, fmt.Sprintf("%s is not a number", describeValue(r.v)), "type"))
			return
		}
		x = clamp01(x)
		v.Fraction, v.Sort = &x, x
	default:
		var nums [2]float64
		for i, k := range []string{"value", "max"} {
			f := n.get(k)
			if f == nil {
				continue
			}
			r := ev.eval(f.expr, s)
			if !e.take(r) {
				return
			}
			if r.v == nil {
				v.State = stateEmpty
				return
			}
			x, ok := toFloat(r.v)
			if !ok {
				e.take(ev.fail(f.expr, stError, fmt.Sprintf("%s is not a number", describeValue(r.v)), "type"))
				return
			}
			nums[i] = x
		}
		x, part := share(nums[0], nums[1])
		v.Fraction, v.Sort = &x, part
	}
	if lf := n.get("label"); lf != nil {
		if r := ev.text(lf, s); e.opt(r) {
			v.d().Label = ev.out(r.str())
		}
	}
	if f := n.get("indeterminate"); f != nil && f.expr != nil {
		if r := ev.eval(f.expr, s); e.take(r) {
			v.d().Indeterminate = r.v == true
		}
	}
}

// share is a of b as a bar draws it, 0 to 1, and as a table orders it: 120%
// comes after 110%.
func share(a, b float64) (frac, order float64) {
	if b == 0 {
		return 0, 0
	}
	order = a / b
	frac = clamp01(order)
	if math.IsInf(order, 0) || math.IsNaN(order) {
		order = frac
	}
	return frac, order
}

func (ev *ev) meterValue(v *Value, n *pnode, s *bind, e *el) {
	m := n.child("meter")
	unit, ur := ev.word(n.get("unit"), s, units, "auto")
	if !e.take(ur) {
		return
	}
	read := func(f *field) (float64, bool, bool) {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return 0, false, false
		}
		if r.v == nil {
			return 0, false, true
		}
		if x, ok := toFloat(r.v); ok {
			return x, true, true
		}
		q, err := readQuantity(r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return 0, false, false
		}
		return q.AsApproximateFloat64(), true, true
	}
	val, okV, good := read(m.get("value"))
	if !good {
		return
	}
	maxV, okM, good := read(m.get("max"))
	if !good {
		return
	}
	if !okV || !okM {
		v.State = stateEmpty
		return
	}
	minV := 0.0
	if f := m.get("min"); f != nil {
		x, ok, good := read(f)
		if !good {
			return
		}
		if ok {
			minV = x
		}
	}
	frac, part := share(val-minV, maxV-minV)
	v.Value, v.d().Max, v.Fraction, v.Sort = val, &maxV, &frac, part
	if m.has("min") {
		v.d().Min = &minV
	}
	v.d().Thresholds = thresholds(n)
	for _, t := range v.d().Thresholds {
		if frac >= t.At {
			v.Tone = t.Tone
		}
	}
	for _, mk := range n.list("markers") {
		at, ok, good := read(mk.get("at"))
		if !good {
			return
		}
		if !ok {
			continue
		}
		lr := ev.text(mk.get("label"), s)
		if !e.take(lr) {
			return
		}
		f := 0.0
		if maxV > minV {
			f = clamp01((at - minV) / (maxV - minV))
		}
		v.d().Markers = append(v.d().Markers, Marker{At: f, Label: ev.out(lr.str())})
	}
	if lf := n.get("label"); lf != nil {
		if r := ev.text(lf, s); e.opt(r) {
			v.d().Label = ev.out(r.str())
		}
	} else {
		v.d().Label = ev.meterLabel(val, maxV, unit)
	}
}

func (ev *ev) meterLabel(val, maxV float64, unit string) string {
	switch unit {
	case "cpu", "bytes", "count":
		qa, _ := readQuantity(val)
		qb, _ := readQuantity(maxV)
		a, ua := splitUnit(quantityText(qa, unit, ""))
		b, ub := splitUnit(quantityText(qb, unit, ""))
		if ua == ub {
			return strings.TrimSpace(a + " / " + b + " " + ub)
		}
		return strings.TrimSpace(a+" "+ua) + " / " + b + " " + ub
	}
	return ev.textOf(val) + " / " + ev.textOf(maxV)
}

// ref reads what an expression that gives a ref gave (4.1). When the loader
// checked permissions for a kind there (Expr.Target), it is a ref to that
// kind or an error.
func (ev *ev) ref(e *Expr, x any) (*Ref, error) {
	r, err := ev.anyRef(x)
	if err != nil {
		return nil, err
	}
	if len(e.Among) > 0 {
		err = ev.oneOf(r, x, e.Among)
	} else {
		err = e.CheckTarget(r)
	}
	if err != nil {
		return nil, err
	}
	if ev.clusterScoped(r.GVR) {
		r.Namespace = ""
	}
	if err := checkNames("ref", r.GVR, r.Group, r.Kind, r.Namespace, r.Name); err != nil {
		return nil, err
	}
	for _, s := range []string{r.GVR, r.Group, r.Kind, r.Namespace, r.Name} {
		ev.ident(s)
	}
	r.Text = ev.out(r.Text)
	return r, nil
}

func (ev *ev) clusterScoped(gvr string) bool {
	return gvr != "" && ev.in.Kinds != nil && ev.in.Kinds.ClusterScoped(gvr)
}

// anyRef reads a ref map {gvr | group+kind | apiVersion+kind, namespace?,
// name, text?}, or an object, which stands for itself.
func (ev *ev) anyRef(x any) (*Ref, error) {
	m, ok := x.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("a ref is a map {gvr | group+kind, namespace?, name}, not %s", describeValue(x))
	}
	str := func(k string) string {
		s, _ := m[k].(string)
		return s
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		// An object stands for itself: self, a looked-up object, a row. It
		// does so whatever else it has: who may create a custom resource may
		// give it a gvr and a name of another object.
		r := ev.objectRef(m, meta)
		if r.Name == "" {
			return nil, fmt.Errorf("a ref needs a name")
		}
		return r, nil
	}
	r := &Ref{GVR: str("gvr"), Group: str("group"), Kind: str("kind"), Namespace: str("namespace"), Name: str("name"), Text: str("text")}
	if av := str("apiVersion"); av != "" && r.Group == "" {
		if i := strings.LastIndexByte(av, '/'); i > 0 {
			r.Group = av[:i]
		}
	}
	if r.Name == "" {
		return nil, fmt.Errorf("a ref needs a name")
	}
	if r.GVR == "" && r.Kind == "" {
		return nil, fmt.Errorf("a ref needs gvr, or kind with group or apiVersion")
	}
	if k := ev.in.Kinds; k != nil {
		if r.GVR == "" {
			if g, ok := k.Resolve(r.Group, r.Kind); ok {
				r.GVR = g
			} else {
				f := false
				r.Served = &f
			}
		}
		if r.GVR != "" && r.Served == nil {
			served := k.Served(r.GVR)
			r.Served = &served
		}
	}
	if r.Text == "" {
		r.Text = r.Name
	}
	return r, nil
}

// otherKind is a reference to an object of another kind than those that the
// template takes there.
type otherKind struct{ kind string }

func (e otherKind) Error() string { return e.kind + " is not one of the kinds that this is for" }

// oneOf makes r a reference to an object of one of gvrs, those that the loader
// checked the plugin's permissions for. One without a group, as custom resources
// often write it, is to the one that has its kind.
func (ev *ev) oneOf(r *Ref, of any, gvrs []string) error {
	if r.Kind != "" && !r.own {
		m, _ := of.(map[string]any)
		version, _ := m["apiVersion"].(string)
		core := version != "" && !strings.Contains(version, "/")
		r.GVR = ""
		for _, gvr := range gvrs {
			g, err := resource.ParseGVR(gvr)
			if err == nil && ev.isKind(gvr, r.Kind) && (g.Group == r.Group || r.Group == "" && !core) {
				r.GVR = gvr
				break
			}
		}
	}
	if !slices.Contains(gvrs, r.GVR) {
		return otherKind{orText(r.Kind, orText(r.GVR, "This"))}
	}
	r.Kind, r.Group, r.Served = "", "", nil
	if ev.in.Kinds != nil {
		served := ev.in.Kinds.Served(r.GVR)
		r.Served = &served
	}
	return nil
}

// isKind tells whether the objects of gvr call themselves kind. Of a kind that
// the cluster does not serve it goes by the usual plural.
func (ev *ev) isKind(gvr, kind string) bool {
	if ev.in.Kinds != nil {
		if k := ev.in.Kinds.Kind(gvr); k != "" {
			return k == kind
		}
	}
	plural, _ := apimeta.UnsafeGuessKindToResource(schema.GroupVersionKind{Kind: kind})
	return plural.Resource == resourceOf(gvr)
}

// CheckTarget reports whether r is of the kind the loader checked the
// plugin's permissions for at this expression, and fills in the kind of a
// ref to the panel's own object. Nothing may act on a ref that fails it; an
// action checks the verb on the object it resolved besides (RunAction).
func (e *Expr) CheckTarget(r *Ref) error {
	if e.Target == "" {
		return nil
	}
	if r.GVR == "" && r.own {
		r.GVR = e.Target
	}
	if r.GVR != e.Target || !r.own && (r.Kind != "" || r.Group != "") {
		return fmt.Errorf("the reference is to %s, but the template declared %s here", orText(r.GVR, orText(r.Kind, "no kind")), e.Target)
	}
	return nil
}

func (ev *ev) linkValue(v *Value, n *pnode, s *bind, e *el) {
	f := n.get("link")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if isEmpty(r.v) {
		v.State = stateEmpty
		return
	}
	raw := ev.textOf(r.v)
	safe, display := linkSafe(raw)
	v.d().URL, v.d().Safe = ev.out(raw), &safe
	v.Text, v.Sort = ev.out(display), raw
	if tf := n.get("text"); tf != nil {
		if tr := ev.text(tf, s); e.take(tr) && tr.str() != "" {
			v.Text = ev.out(tr.str())
		}
	}
}

// maxLink is the longest URL that is a link.
const maxLink = 8 << 10

// linkSafe reports whether raw is an http(s) URL (4.3.11), and its host
// and path for display.
func linkSafe(raw string) (bool, string) {
	if len(raw) > maxLink {
		return false, raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return false, raw
	}
	return true, strings.TrimSuffix(u.Host+u.EscapedPath(), "/")
}

func (ev *ev) chipsValue(v *Value, n *pnode, s *bind, vc valueCtx, e *el) {
	f := n.get("chips")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if r.v == nil {
		v.State = stateEmpty
		return
	}
	list, ok := r.v.([]any)
	if !ok {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("chips needs a list, not %s", describeValue(r.v)), "type"))
		return
	}
	if len(list) == 0 {
		v.State = stateEmpty
		return
	}
	sh := ev.shows(vc.actionKey(), len(list), n.litInt("max", 20))
	item := n.child("item")
	chips := make([]Chip, 0, min(len(list), sh.limit))
	texts := make([]string, 0, len(chips))
	for i, x := range list {
		if !ev.draws(sh, i) || !ev.node() {
			break
		}
		c := Chip{}
		is := s.withItem(nItem, x, i)
		if item == nil {
			c.Text = ev.out(ev.textOf(x))
		} else {
			tr := ev.eval(item.get("text").expr, is)
			if !e.take(tr) {
				return
			}
			c.Text = ev.out(ev.textOf(tr.v))
			tone, toR := ev.tone(item.get("tone"), is)
			if !e.take(toR) {
				return
			}
			c.Tone = tone
			if tf := item.get("tooltip"); tf != nil {
				if ttr := ev.eval(tf.expr, is); e.opt(ttr) {
					c.Tooltip = ev.out(ev.textOf(ttr.v))
				} else if ttr.st != stPending {
					return
				}
			}
			if rf := item.get("ref"); rf != nil {
				rr := ev.eval(rf.expr, is)
				if !e.take(rr) {
					return
				}
				if !isEmpty(rr.v) {
					ref, err := ev.ref(rf.expr, rr.v)
					if err != nil {
						e.take(ev.fail(rf.expr, stError, err.Error(), "type"))
						return
					}
					c.Ref = ref
					ev.wantHealth(item, ref)
				}
			}
			if oc := item.child("onClick"); oc != nil && c.Ref == nil {
				c.OnClick = ev.action(oc, is, childKey(vc.actionKey(), i), actionCtx{})
			}
		}
		chips = append(chips, c)
		texts = append(texts, c.Text)
	}
	v.d().Items = chips
	ev.moreOf(v, sh, len(chips))
	v.Sort = strings.Join(texts, ", ")
	if vr := n.litString("variant"); vr != "" {
		v.d().Variant = vr
	}
}

func (ev *ev) labelsValue(v *Value, n *pnode, s *bind, vc valueCtx, e *el) {
	f := n.get("labels")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return
	}
	if isEmpty(r.v) {
		v.State = stateEmpty
		return
	}
	m, ok := r.v.(map[string]any)
	if !ok {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("labels needs a map, not %s", describeValue(r.v)), "type"))
		return
	}
	ev.spend(uint64(len(m)))
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sh := ev.shows(vc.actionKey(), len(keys), n.litInt("max", 20))
	items := make([]LabelItem, 0, min(len(keys), sh.limit))
	for i, k := range keys {
		if !ev.draws(sh, i) || !ev.node() {
			break
		}
		items = append(items, LabelItem{Key: ev.out(k), Value: ev.out(ev.textOf(m[k]))})
	}
	v.d().Items = items
	ev.moreOf(v, sh, len(items))
	fl := n.litBool("filterLink", true)
	v.d().FilterLink = &fl
	if fl {
		v.d().GVR = orText(ev.t.GVR, ev.in.Host.GVR)
		if v.d().GVR == "*" {
			v.d().GVR = ""
		}
	}
}

func (ev *ev) secretValue(v *Value, n *pnode, s *bind, e *el) {
	m := n.child("secret")
	v.d().Decode = orText(n.litString("decode"), "auto")
	meta, own := s.self["metadata"].(map[string]any)
	if own = own && ev.t.GVR == "core.v1.secrets"; own {
		v.d().Name, _ = meta["name"].(string)
		v.d().Namespace, _ = meta["namespace"].(string)
	}
	for _, k := range []string{"key", "name", "namespace"} {
		f := m.get(k)
		if f == nil {
			continue
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		str := ev.out(ev.textOf(r.v))
		switch k {
		case "key":
			v.d().Key = str
		case "name":
			v.d().Name = str
		case "namespace":
			v.d().Namespace = str
		}
	}
	if v.d().Key == "" || v.d().Name == "" {
		v.State = stateEmpty
		return
	}
	if own && v.d().Name == meta["name"] && v.d().Namespace == meta["namespace"] {
		v.d().Rev, _ = meta["resourceVersion"].(string)
	}
	ev.secrets = append(ev.secrets, SecretKey{v.d().Namespace, v.d().Name, v.d().Key})
}

func (ev *ev) sparklineValue(v *Value, sp *pnode, s *bind, e *el) {
	switch {
	case sp.has("usage"):
		v.d().Usage = sp.litString("usage")
		a, r := ev.answer(MetricQuery{Minutes: 60, Refresh: 30 * time.Second}, sp, s)
		if !e.take(r) {
			return
		}
		if len(a.Series) == 0 {
			v.State = stateEmpty
			return
		}
		points := a.Series[0].Points
		for _, p := range points[len(points)-ev.points(len(points), sparkPointBytes):] {
			v.d().Points = append(v.d().Points, p.Value)
		}
	case sp.has("series"):
		f := sp.get("series")
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		pts, err := points(r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return
		}
		if len(pts) == 0 {
			v.State = stateEmpty
		}
		v.d().Points = pts[:ev.points(len(pts), sparkPointBytes)]
	case sp.has("metric"):
		name := sp.litString("metric")
		if r, bad := ev.dataSt[name]; bad {
			e.take(r)
			return
		}
		e.take(res{stale: ev.dataStale[name]})
		pts, err := onlyLine(ev.data[name])
		if err != nil {
			e.take(res{st: stError, msg: fmt.Sprintf("%s: data.%s: %v", ev.t.File, name, err)})
			return
		}
		if len(pts) == 0 {
			v.State = stateEmpty
		}
		v.d().Points = pts[:ev.points(len(pts), sparkPointBytes)]
	}
}

// sparkPointBytes and chartPointBytes are what a point of a series takes in
// JSON at most.
const (
	sparkPointBytes = 25
	chartPointBytes = 60
)

// onlyLine reads the points of what a metric source gave over time, or its values
// now.
func onlyLine(x any) ([]float64, error) {
	list, _ := x.([]any)
	if len(list) > 0 {
		if one, _ := list[0].(map[string]any); one["points"] != nil {
			if len(list) > 1 {
				return nil, fmt.Errorf("a sparkline draws one line, and the query gives %d: add them up, as sum(…) does", len(list))
			}
			x = one["points"]
		}
	}
	return points(x)
}

// points reads a series: numbers, or {v} maps (a metric's samples).
func points(x any) ([]float64, error) {
	if x == nil {
		return nil, nil
	}
	list, ok := x.([]any)
	if !ok {
		return nil, fmt.Errorf("a series is a list of numbers, not %s", describeValue(x))
	}
	if len(list) > MaxPagedRows {
		list = list[len(list)-MaxPagedRows:]
	}
	out := make([]float64, 0, len(list))
	for _, p := range list {
		if m, ok := p.(map[string]any); ok {
			p = m["v"]
		}
		f, ok := toFloat(p)
		if !ok {
			return nil, fmt.Errorf("a series is a list of numbers; it holds %s", describeValue(p))
		}
		out = append(out, f)
	}
	return out, nil
}

// selfRef is the panel's object as a ref.
func (ev *ev) selfRef(s *bind) *Ref {
	obj := s.self
	if obj == nil {
		return nil
	}
	meta, _ := obj["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if name == "" {
		return nil
	}
	ns, _ := meta["namespace"].(string)
	kind, _ := obj["kind"].(string)
	gvr := ev.t.GVR
	if gvr == "*" {
		gvr = ev.in.Host.GVR
	}
	r := &Ref{GVR: gvr, Kind: kind, Namespace: ns, Name: name, own: true}
	if gvr == "" || gvr == "*" {
		r.GVR = ""
		if av, _ := obj["apiVersion"].(string); av != "" {
			if i := strings.LastIndexByte(av, '/'); i > 0 {
				r.Group = av[:i]
			}
		}
	}
	return r
}

// objectRef is the ref of a Kubernetes object: the panel's object keeps the
// template's kind; another one names its group and kind for the host to
// resolve.
func (ev *ev) objectRef(obj, meta map[string]any) *Ref {
	name, _ := meta["name"].(string)
	ns, _ := meta["namespace"].(string)
	kind, _ := obj["kind"].(string)
	r := &Ref{Kind: kind, Namespace: ns, Name: name, Text: name}
	if av, _ := obj["apiVersion"].(string); av != "" {
		if i := strings.LastIndexByte(av, '/'); i > 0 {
			r.Group = av[:i]
		}
	}
	if ev.rowRef != nil && reflect.ValueOf(ev.rowMeta).Pointer() == reflect.ValueOf(meta).Pointer() {
		return ev.rowRef.clone()
	}
	if self := ev.self; self != nil {
		sm, _ := self["metadata"].(map[string]any)
		same := reflect.ValueOf(sm).Pointer() == reflect.ValueOf(meta).Pointer()
		if same || sm["uid"] != nil && sm["uid"] == meta["uid"] && sm["name"] == meta["name"] && sm["namespace"] == meta["namespace"] {
			if s := ev.selfRef(&bind{self: self}); s != nil {
				s.Text = s.Name
				return s
			}
		}
	}
	if r.GVR == "" && r.Kind != "" && ev.in.Kinds != nil {
		if g, ok := ev.in.Kinds.Resolve(r.Group, r.Kind); ok {
			r.GVR = g
		}
	}
	return r
}
