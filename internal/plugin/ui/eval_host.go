package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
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
		if spec.has("kinds") {
			ev.eventsOfMany(b, spec, s, &e)
			break
		}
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
		b.ReadOnly = ev.locked("exec", b.Pod)
	case "related", "metadata":
		b.For = ev.selfRef(s)
		if b.For == nil {
			e.take(res{st: stUnavailable, msg: "this place shows no object"})
		}
	case "overview":
		if b.For = ev.selfRef(s); b.For == nil {
			e.take(res{st: stUnavailable, msg: "this place shows no object"})
		} else {
			ev.overview(b, s)
		}
	case "yaml":
		b.For = refOf("for", true)
		b.Editable = spec.litBool("editable", false)
		if b.Editable {
			b.ReadOnly = ev.locked("edit", b.For)
		}
	}
	return ev.failed(b, &e)
}

const (
	eventsGVR = "core.v1.events"
	// The events of many objects that a block shows, the newest.
	eventsShown, maxEventsShown = 200, 500
	// The cells of an event by which the engine selects it: its type, the uid of the
	// object that it is about, and the kind of that, as eventKind writes it.
	eventType = "self.?type.orValue('')"
	eventUID  = "self.?involvedObject.?uid.orValue('')"
	eventOf   = "self.?involvedObject.?kind.orValue('') + '.' + (self.?involvedObject.?apiVersion.orValue('').contains('/') ? self.involvedObject.apiVersion.split('/')[0] : '')"
)

// eventsOfMany resolves events with kinds to a query of the engine. The plugin
// chooses only by what the loader checked its permissions for: constants of the
// template, and with ownedBy the objects that a walk over those kinds finds.
func (ev *ev) eventsOfMany(b *Block, spec *pnode, s *bind, e *el) {
	kinds := spec.get("kinds").strs
	q := map[string]any{}
	var uids, names []string
	owned := spec.has("ownedBy")
	if owned {
		source := &pnode{f: map[string]*field{"ownership": {node: &pnode{f: map[string]*field{"root": spec.get("ownedBy"), "kinds": spec.get("kinds")}}}}}
		w, r := ev.walkFrom(source, s, MaxCompared)
		if !e.take(r) {
			return
		}
		if len(w.nodes) == 0 {
			e.take(res{st: stUnavailable, msg: fmt.Sprintf("%s: ownedBy is empty", ev.t.File)})
			return
		}
		root := w.nodes[0].ref
		q["context"], q["gvr"], names = ev.in.Host.ClusterID, eventsGVR, []string{root.Name + " and what it owns"}
		if root.Namespace != "" {
			q["namespaces"] = []string{root.Namespace}
		}
		// A template can make up an object with any uid: the kinds hold it to those
		// that the loader checked.
		kinds = append([]string{root.GVR}, kinds...)
		for _, n := range w.nodes {
			meta, _ := n.obj["metadata"].(map[string]any)
			if uid, _ := meta["uid"].(string); uid != "" {
				uids = append(uids, ev.ident(uid))
			}
		}
	} else {
		var ok bool
		if q, ok = ev.viewQuery(spec, s, e); !ok {
			return
		}
		q["gvr"] = eventsGVR
	}
	var of, called []string
	known := false
	for _, gvr := range kinds {
		g, _ := resource.ParseGVR(gvr)
		if kind := ev.kindOf(gvr); kind != "" {
			of, called = append(of, kind+"."+g.Group), append(called, kind)
		} else {
			known = known || ev.in.Kinds != nil && !ev.in.Kinds.Served(gvr)
		}
	}
	if len(of) == 0 {
		// Until it is known what the cluster serves, there is nothing to ask for.
		if e.take(res{st: stPending}); known {
			e.take(res{st: stUnavailable, msg: "The cluster does not serve " + strings.Join(kinds, ", ")})
		}
		return
	}
	if !owned {
		if names = called; len(names) > 3 {
			names = []string{strconv.Itoa(len(names)) + " kinds"}
		}
	}
	term := func(cell string, values []string) map[string]any {
		return map[string]any{"field": "FIELD_CELL", "key": realtime.CELCellID(cell), "values": values}
	}
	terms := []any{term(eventOf, of)}
	if owned {
		terms = append(terms, term(eventUID, uids))
	}
	if types := spec.get("types").strsOrNil(); len(types) == 1 {
		b.Types, terms = types, append(terms, term(eventType, types))
	}
	q["filter"], q["sort"] = map[string]any{"terms": terms}, map[string]any{"columnId": "Last seen", "descending": true}
	b.Query, b.About = q, ev.out(strings.Join(names, ", "))
	b.Compact = spec.litBool("compact", false)
	b.Limit = min(spec.litInt("limit", eventsShown), maxEventsShown)
	if b.Compact {
		b.Limit = min(spec.litInt("limit", 5), maxEventsShown)
	}
}

// kindOf is what the objects of gvr call themselves, "" while that is not known.
func (ev *ev) kindOf(gvr string) string {
	if ev.in.Kinds == nil {
		return ""
	}
	return ev.in.Kinds.Kind(gvr)
}

func (f *field) strsOrNil() []string {
	if f == nil {
		return nil
	}
	return f.strs
}

// chart resolves a chart. The range that the window chose is for all charts to
// which the template gives the same one.
func (ev *ev) chart(b *Block, spec *pnode, s *bind, e *el) {
	b.Kind = orText(spec.litString("kind"), "line")
	b.Unit = orText(spec.litString("unit"), "auto")
	given := orText(spec.litString("range"), "1h")
	key := "range:" + given
	if b.Range = ev.in.Tabs[key]; Ranges[b.Range] == 0 {
		b.Range = given
	}
	b.Min = orText(spec.litString("min"), "zero")
	b.Height = orText(spec.litString("height"), "m")
	b.Series = []*Series{}
	series := spec.list("series")
	measures := ev.measures(series, b.K, Ranges[b.Range], s)
	for i, sn := range series {
		ser := &Series{Unit: sn.litString("unit")}
		if r := ev.text(sn.get("label"), s); e.take(r) {
			ser.Label = ev.out(r.str())
		}
		switch {
		case measures[i] != nil:
			if b.Series = append(b.Series, ev.measured(sn, *ser, measures[i])...); slices.Contains(ev.in.Host.Capabilities, "prometheus") {
				b.RangeKey = key
			}
			continue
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
	steps := d.list("steps")
	r := ev.runForm(ownInputs(d), steps, "", k+":submit", s)
	is := r.s
	if len(r.fields) > 0 {
		out.InputRev = &r.rev
	}
	if submit == nil {
		submit = d.get("submit")
	}
	if submit == nil {
		out.CancelLabel = "Close"
	}
	readOnly := false
	if submit != nil && submit.node != nil {
		out.Submit = ev.action(submit.node, is, k+":submit", actionCtx{})
		if out.Submit != nil && out.Submit.ReadOnly {
			out.ReadOnly, readOnly = ev.readOnly(), true
		}
		if out.Submit != nil && out.Submit.Label != "" {
			out.SubmitLabel = out.Submit.Label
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
		out.Layout = f.litString("layout")
		out.Inputs = r.inputs(f.list("inputs"), k, readOnly)
		out.Errors = r.rules(f.list("validate"), out.Inputs)
	}
	errs := out.Errors
	for i, st := range steps {
		if x := r.shows(st); x.ok() && x.v != true {
			continue
		}
		ds := &DialogStep{ID: st.litString("id")}
		if r := ev.text(st.get("title"), is); r.ok() {
			ds.Title = ev.out(r.str())
		}
		sk := fmt.Sprintf("%s.s%d", k, i)
		ds.Inputs = r.inputs(st.list("inputs"), sk, readOnly)
		ds.Errors = r.rules(st.list("validate"), ds.Inputs)
		ds.Blocks = ev.blocks(st.list("blocks"), is, sk)
		out.Steps = append(out.Steps, ds)
		errs = append(errs, ds.Errors...)
	}
	r.finish(errs)
	if submit != nil {
		ev.made = ev.draft(submit.node, r)
	}
	return out
}
