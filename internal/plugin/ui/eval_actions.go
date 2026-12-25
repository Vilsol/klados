package ui

import (
	"errors"
	"slices"
	"sort"

	"github.com/Vilsol/klados/internal/realtime"
)

// Actions (section 4.10). The model carries what a renderer draws and, for
// the kinds it performs itself (open, navigate, copy, external, refresh,
// dialog, openPanel), what it needs; the effects of the others (patch
// bodies, apply objects, command arguments, download content) stay on the
// server, where RunAction resolves them again (T15).

var actionKinds = []string{"open", "navigate", "copy", "external", "download", "refresh", "dialog", "openPanel", "command", "patch", "apply", "delete", "saveSettings"}

type actionCtx struct {
	// row: in a rows table, per row.
	row bool
	// noTarget: the target is a view table's row, which RunAction reads.
	noTarget bool
	// deferWhen: when, disabledWhen, the effect and the confirmation read a
	// row the model does not have (a view table's row and bulk actions and
	// its onRowClick): RunAction resolves them.
	deferWhen bool
	// bulk: it is for the selected rows, so its confirmation reads total, known only
	// at invocation.
	bulk bool
	// step: another action runs it when it was done.
	step bool
	// table is the key of the view table, rowGVR the kind of its rows.
	table, rowGVR string
	// viewRow: the action is resolved for one row of a view table (ev.rowRef).
	viewRow bool
}

// ActionKinds lists every kind of action a template can offer.
func ActionKinds() []string { return slices.Clone(actionKinds) }

func actionKindOf(n *pnode) string {
	for _, k := range actionKinds {
		if n.has(k) {
			return k
		}
	}
	return ""
}

func (ev *ev) actions(list []*pnode, s *bind, k string, ac actionCtx) []*Action {
	if len(list) == 0 {
		return nil
	}
	out := make([]*Action, 0, len(list))
	for _, n := range list {
		if ev.cut {
			break
		}
		if a := ev.action(n, s, k, ac); a != nil {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// action resolves one action; nil when its when is false. k is its
// parent's key: the action's key is k:<id>.
func (ev *ev) action(n *pnode, s *bind, k string, ac actionCtx) *Action {
	a := ev.drawAction(n, s, k, ac)
	if a == nil {
		return nil
	}
	if run := n.child("onSuccess").child("run"); run != nil && !ac.bulk && a.State == "" {
		next := ac
		next.step = true
		// It comes with the click, so what is in its way is in the way of that.
		if a.Then = ev.action(run, s, a.K+":then", next); a.Then != nil && !a.Disabled && (a.Then.Disabled || a.Then.State != "") {
			a.Disabled, a.DisabledReason = true, ev.out(orText(a.Then.Label, a.Then.Kind)+": "+orText(a.Then.DisabledReason, "not ready yet"))
		}
	}
	if ev.want != nil && a.K == ev.want.key {
		ev.want.found = append(ev.want.found, foundAction{a: a, n: n, s: s, k: k, ac: ac})
	}
	return a
}

// actionID is what an action is called among those beside it.
func actionID(n *pnode) string {
	if id := n.litString("id"); id != "" {
		return id
	}
	raw, _ := n.get("label").raw.(string)
	return slug(raw)
}

func (ev *ev) drawAction(n *pnode, s *bind, k string, ac actionCtx) *Action {
	if n == nil {
		return nil
	}
	kind, id := actionKindOf(n), actionID(n)
	key := id
	if k != "" {
		key = k + ":" + id
	}
	a := &Action{T: "action", K: ev.out(key), ID: id, Kind: kind}
	switch kind {
	case "patch", "apply", "delete":
		a.Mutates = true
	case "command":
		a.Mutates = n.litBool("mutates", false)
	}
	var e el
	if r := ev.text(n.get("label"), s); e.take(r) {
		a.Label = ev.out(r.str())
	}
	if !ac.deferWhen {
		if f := n.get("when"); f != nil && f.expr != nil {
			r := ev.eval(f.expr, s)
			if r.ok() && r.v != true {
				return nil
			}
			e.take(r)
		}
	}
	if !ev.node() {
		return nil
	}
	def := "default"
	if kind == "delete" {
		def = "danger"
	}
	intent, r := ev.word(n.get("intent"), s, []string{"default", "primary", "danger"}, def)
	e.take(r)
	a.Intent = intent
	a.Icon = n.litString("icon")
	if e.failed() {
		return ev.failedAction(a, &e)
	}
	if a.Mutates && ev.in.Host.ReadOnly {
		a.Disabled, a.ReadOnly = true, true
		a.DisabledReason = ev.readOnly().Reason
	} else if f := n.get("disabledWhen"); f != nil && f.expr != nil && !ac.deferWhen {
		r := ev.eval(f.expr, s)
		if e.take(r) && r.v == true {
			a.Disabled = true
			if dr := ev.text(n.get("disabledReason"), s); e.take(dr) {
				a.DisabledReason = ev.out(dr.str())
			}
		}
	}
	if !ac.noTarget {
		if f := n.get("target"); f != nil && f.expr != nil {
			if r := ev.eval(f.expr, s); e.take(r) && !isEmpty(r.v) {
				if ref, err := ev.ref(f.expr, r.v); err != nil {
					if errors.As(err, new(otherKind)) {
						a.Disabled, a.DisabledReason = true, ev.out(err.Error())
					} else {
						e.take(ev.fail(f.expr, stError, err.Error(), "type"))
					}
				} else {
					// The text a template gives a ref is not what an action is
					// done to.
					ref.Text = ""
					a.Target = ref
				}
			}
		} else if kind == "patch" || kind == "delete" || kind == "command" || kind == "openPanel" {
			if a.Target = ev.selfRef(s); ac.viewRow {
				a.Target = ev.rowRef.clone()
			}
		}
	}
	if ac.bulk {
		// klados asks before every one.
		a.Confirm = &Confirm{Title: a.Label}
	} else {
		if f := n.get("confirm"); !ac.deferWhen || !confirmReads(f, nRow) {
			a.Confirm = ev.confirm(f, s, &e)
		}
		if a.Confirm == nil && kind == "delete" {
			name := ""
			if a.Target != nil {
				name = " " + a.Target.Name
			}
			a.Confirm = &Confirm{Title: ev.out("Delete" + name + "?")}
		}
	}
	a.Asks = a.Mutates && a.Confirm == nil && ev.asks(a, n, s, ac)
	if p := n.child("patch"); p != nil && p.has("undo") {
		a.Undo = true
	}
	if ac.deferWhen {
		deferredPayload(a, n)
	} else {
		ev.payload(a, n, s, &e)
	}
	if !a.Disabled {
		if why := ev.refused(ev.does(a, n, s)); why != "" {
			a.Disabled, a.DisabledReason = true, ev.out(why)
		}
	}
	if e.failed() {
		if a.Disabled && !a.ReadOnly {
			// Why it is off says more than what it could not have read to run.
			a.Confirm = nil
			return a
		}
		return ev.failedAction(a, &e)
	}
	return a
}

// asks: klados asks before a, which has no question of its own (runAction in
// internal/services).
func (ev *ev) asks(a *Action, n *pnode, s *bind, ac actionCtx) bool {
	switch {
	case a.Kind == "command":
		return ev.in.Host.Plugin != App
	case a.Kind == "apply": // its object is known at the click
		return true
	case ac.noTarget:
		return n.has("target")
	case a.Target == nil || a.Target.own:
		return false
	}
	seen, to := ev.selfRef(s), a.Target
	if ac.viewRow {
		seen = ev.rowRef
	}
	return seen == nil || to.Namespace != seen.Namespace || to.Name != seen.Name || to.GVR != seen.GVR && (to.GVR != "" || to.Kind != seen.Kind)
}

// does is what an action does to what, in the words of Rights. Of a plugin's
// command nobody knows it, and what an apply takes depends on what is there.
func (ev *ev) does(a *Action, n *pnode, s *bind) (action string, to *Ref) {
	patch := func(n *pnode) string {
		if sub := n.child("patch").litString("subresource"); sub != "" {
			return "patch:" + sub
		}
		return "patch"
	}
	switch a.Kind {
	case "patch":
		return patch(n), a.Target
	case "delete":
		return a.Kind, a.Target
	case "command":
		if ev.in.Host.Plugin == App {
			return n.litString("command"), a.Target
		}
	case "dialog":
		// There is no use in filling in a form that cannot be submitted.
		submit := ev.p.root.child("dialogs").child(a.Dialog).child("submit")
		if submit.has("patch") && !submit.has("target") {
			return patch(submit), ev.selfRef(s)
		}
	}
	return "", nil
}

// confirmReads reports whether a confirmation's texts read name.
func confirmReads(f *field, name string) bool {
	if f == nil {
		return false
	}
	if f.node == nil {
		return textReads(f, name)
	}
	for _, sub := range f.node.f {
		if textReads(sub, name) {
			return true
		}
	}
	return false
}

func (ev *ev) failedAction(a *Action, e *el) *Action {
	why := ev.why(e.msg)
	return &Action{T: "action", K: a.K, State: e.st.state(), Error: why, ID: a.ID, Label: a.Label, Kind: a.Kind, Mutates: a.Mutates, Disabled: true, DisabledReason: why}
}

func (ev *ev) confirm(f *field, s *bind, e *el) *Confirm {
	if f == nil {
		return nil
	}
	if f.node == nil {
		r := ev.text(f, s)
		if !e.take(r) || r.str() == "" {
			return nil
		}
		return &Confirm{Title: ev.out(r.str())}
	}
	n := f.node
	c := &Confirm{Preview: n.litBool("preview", false)}
	for _, key := range []string{"title", "body", "confirmLabel"} {
		tf := n.get(key)
		if tf == nil {
			continue
		}
		r := ev.text(tf, s)
		if !e.take(r) {
			return nil
		}
		switch key {
		case "title":
			c.Title = ev.out(r.str())
		case "body":
			c.Body = ev.out(r.str())
		case "confirmLabel":
			c.ConfirmLabel = ev.out(r.str())
		}
	}
	if tf := n.get("typeToConfirm"); tf != nil && tf.expr != nil {
		r := ev.eval(tf.expr, s)
		if !e.take(r) {
			return nil
		}
		c.TypeToConfirm = ev.out(ev.textOf(r.v))
	}
	return c
}

// deferredPayload is payload for an action of a view table's rows: what
// reads the row is resolved when the action runs, for the row it runs on.
func deferredPayload(a *Action, n *pnode) {
	switch a.Kind {
	case "open":
		a.In = orText(n.litString("in"), "drawer")
	case "refresh":
		a.Refresh = append([]string{}, n.get("refresh").strsOrNil()...)
	case "dialog":
		a.Dialog = n.litString("dialog")
	case "openPanel":
		a.Panel = n.litString("openPanel")
	}
}

// payload resolves what a renderer needs for the kinds it performs.
func (ev *ev) payload(a *Action, n *pnode, s *bind, e *el) {
	str := func(key string) string {
		f := n.get(key)
		if f == nil || f.expr == nil {
			return ""
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return ""
		}
		return ev.out(ev.textOf(r.v))
	}
	switch a.Kind {
	case "open":
		f := n.get("open")
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return
		}
		if isEmpty(r.v) {
			a.Disabled, a.DisabledReason = true, "Nothing to open"
			return
		}
		ref, err := ev.ref(f.expr, r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return
		}
		a.Ref, a.In = ref, orText(n.litString("in"), "drawer")
	case "copy":
		a.Text = str("copy")
	case "external":
		a.URL = str("external")
		safe, _ := linkSafe(a.URL)
		a.Safe = &safe
		if !safe {
			a.Disabled, a.DisabledReason = true, "Only http and https links open"
		}
	case "navigate":
		nv := n.child("navigate")
		out := &Navigate{To: nv.litString("to"), Page: nv.litString("page"), Tab: nv.litString("tab"), Types: nv.get("types").strsOrNil()}
		if f := nv.get("gvr"); f != nil && f.expr == nil {
			out.GVR = nv.litString("gvr")
		} else if f != nil {
			r := ev.eval(f.expr, s)
			if !e.take(r) {
				return
			}
			if isEmpty(r.v) {
				a.Disabled, a.DisabledReason = true, "Nothing to open"
				return
			}
			gvr, _ := r.v.(string)
			if _, err := realtime.ParseGVR(gvr); err != nil {
				e.take(ev.fail(f.expr, stError, describeValue(r.v)+" is no GVR", "type"))
				return
			}
			out.GVR = ev.ident(gvr)
		}
		if f := nv.get("namespaces"); f != nil && f.expr != nil && !ev.clusterScoped(out.GVR) {
			if r := ev.eval(f.expr, s); e.take(r) {
				if list, ok := r.v.([]any); ok {
					for _, x := range list {
						if ev.cut {
							break
						}
						out.Namespaces = append(out.Namespaces, ev.ident(ev.textOf(x)))
					}
					if err := checkNames("namespaces", out.Namespaces...); err != nil {
						e.take(ev.fail(f.expr, stError, err.Error(), "type"))
					}
				}
			}
		}
		if f := nv.get("labelSelector"); f != nil && f.expr != nil {
			if r := ev.eval(f.expr, s); e.take(r) {
				out.LabelSelector = ev.out(ev.textOf(r.v))
			}
		}
		if f := nv.get("search"); f != nil {
			if r := ev.text(f, s); e.take(r) {
				out.Search = ev.out(r.str())
			}
		}
		out.Params = ev.args(nv.child("params"), s, e)
		a.Navigate = out
	case "download":
		d := n.child("download")
		if r := ev.text(d.get("filename"), s); e.take(r) {
			a.Filename = ev.out(r.str())
		}
		a.Mime = d.litString("mime")
	case "refresh":
		f := n.get("refresh")
		a.Refresh = []string{}
		if f != nil {
			a.Refresh = append(a.Refresh, f.strs...)
		}
	case "dialog":
		a.Dialog = n.litString("dialog")
		a.Params = ev.args(n.child("params"), s, e)
	case "openPanel":
		a.Panel = n.litString("openPanel")
		a.Container = str("container")
		if f := n.get("port"); f != nil && f.expr != nil {
			if r := ev.eval(f.expr, s); e.take(r) {
				port, ok := toFloat(r.v)
				if ok = ok && port >= 1 && port <= 65535 && port == float64(int(port)); !ok {
					e.take(ev.fail(f.expr, stError, describeValue(r.v)+" is no port", "type"))
					return
				}
				a.Port = int(port)
			}
		}
	}
}

// args evaluates a map of CEL arguments, in key order.
func (ev *ev) args(n *pnode, s *bind, e *el) map[string]any {
	if n == nil || len(n.f) == 0 {
		return nil
	}
	keys := make([]string, 0, len(n.f))
	for k := range n.f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		f := n.f[k]
		if f.expr == nil {
			continue
		}
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil
		}
		v, ok := ev.jsonValue(r.v)
		if !ok {
			e.take(ev.fail(f.expr, stError, "the value does not fit in the view", "limit"))
			return nil
		}
		out[k] = v
	}
	return out
}

// entry resolves a sidebar entry (4.11).
func (ev *ev) entry(n *pnode, s *bind) *Entry {
	out := &Entry{Icon: n.litString("icon")}
	if r := ev.text(n.get("category"), s); r.ok() {
		out.Category = ev.out(r.str())
	}
	if r := ev.text(n.get("label"), s); r.ok() {
		out.Label = ev.out(r.str())
	}
	to := n.child("to")
	out.To = EntryTo{GVR: to.litString("gvr"), Page: to.litString("page")}
	out.Badge = ev.value(n.get("badge"), s, valueCtx{key: "entry"})
	return out
}
