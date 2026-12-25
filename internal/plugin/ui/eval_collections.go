package ui

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/view"
)

// Collections (section 4.6).

var endAligned = map[string]bool{"number": true, "quantity": true, "duration": true, "time": true}

// table resolves a table (4.6.1). A rows table is drawn from the model;
// a paged one carries the window the panel manager asked for (eval_paged.go);
// a view table carries the ViewQuery its renderer opens, with each column's
// main expression as a cel: cell id.
func (ev *ev) table(t *pnode, s *bind, k string) *Block {
	b := &Block{T: "table", K: k, Select: orText(t.litString("select"), "none")}
	var e el
	cols := t.list("columns")
	columns := make([]TableColumn, 0, len(cols))
	for _, c := range cols {
		col := TableColumn{ID: c.litString("id"), Width: orText(c.litString("width"), "auto"), Hidden: c.litBool("hidden", false)}
		if col.ID == "" {
			raw, _ := c.get("label").raw.(string)
			col.ID = slug(raw)
		}
		if r := ev.text(c.get("label"), s); e.take(r) {
			col.Label = ev.out(r.str())
		}
		col.Align = c.litString("align")
		if col.Align == "" {
			col.Align = "start"
			if endAligned[valueTypeOf(c.get("value"))] {
				col.Align = "end"
			}
		}
		columns = append(columns, col)
	}
	if e.failed() {
		return ev.failed(b, &e)
	}
	b.Columns = columns
	isView := t.has("view")
	if ds := t.child("defaultSort"); ds != nil {
		b.DefaultSort = &DefaultSort{Column: ds.litString("column"), Desc: ds.litBool("desc", false)}
	} else if isView && len(columns) > 0 {
		b.DefaultSort = &DefaultSort{Column: columns[0].ID}
	}
	paged := t.litBool("paged", false)
	var total int
	totalKnown := true
	rowGVR := ""
	switch {
	case isView:
		b.Source = "view"
		ev.viewTable(b, t, columns, s, &e)
		if b.View != nil {
			rowGVR, _ = b.View.Query["gvr"].(string)
			if ev.tables == nil {
				ev.tables = map[string]ViewTable{}
			}
			ev.tables[k] = ViewTable{Query: b.View.Query, Total: textReads(t.get("title"), nTotal) || textReads(t.get("footer"), nTotal)}
		}
		if ts, ok := ev.in.Tables[k]; ok && ts.Total != nil {
			total = *ts.Total
		} else {
			totalKnown = false
		}
		if oc := t.child("onRowClick"); oc != nil {
			b.OnRowClick = ev.action(oc, s, k+":onRowClick", actionCtx{noTarget: true, deferWhen: true, table: k, rowGVR: rowGVR})
		} else {
			b.OnRowClick = &Action{T: "action", K: k + ":onRowClick", ID: "open", Label: "Open", Kind: "open"}
		}
		b.RowActions = ev.actions(t.list("rowActions"), s, k+":row", actionCtx{noTarget: true, deferWhen: true, table: k, rowGVR: rowGVR})
	default:
		b.Source = "rows"
		if paged {
			b.Source = "paged"
		}
		total = ev.rowsTable(b, t, columns, s, k, paged, &e)
	}
	search := t.litBool("search", isView || paged && total > searchFrom)
	b.Search = &search
	if e.failed() {
		return ev.failed(b, &e)
	}
	ts := s
	if totalKnown {
		ts = s.withTotal(total)
		b.Total = &total
	}
	for _, key := range []string{"title", "footer"} {
		f := t.get(key)
		if f == nil || (!totalKnown && textReads(f, nTotal)) {
			continue
		}
		if r := ev.text(f, ts); e.opt(r) {
			if key == "title" {
				b.Title = ev.out(r.str())
			} else {
				b.Footer = ev.out(r.str())
			}
		}
	}
	if e.failed() {
		return ev.failed(b, &e)
	}
	b.Empty = ev.empty(t.get("empty"), s, k, "Nothing to show")
	b.BulkActions = ev.actions(t.list("bulkActions"), s, k+":bulk", actionCtx{noTarget: true, deferWhen: true, bulk: true, table: k, rowGVR: rowGVR})
	return b
}

// textReads reports whether a text field's expressions read name.
func textReads(f *field, name string) bool {
	if f == nil {
		return false
	}
	if f.expr != nil {
		return reads(f.expr, name)
	}
	if f.text != nil {
		for _, p := range f.text.Parts {
			if p.Expr != nil && reads(p.Expr, name) {
				return true
			}
		}
	}
	return false
}

func (ev *ev) rowsTable(b *Block, t *pnode, columns []TableColumn, s *bind, k string, paged bool, e *el) int {
	var list []any
	var order []int32
	var sh shows
	total, from, to := 0, 0, 0
	st := ev.in.Tables[k]
	if paged {
		p, sorted, at := ev.paged(t, s, k, columns, e)
		if p == nil || ev.stopMsg != "" {
			return 0
		}
		list, order, from, total = p.rows, sorted, at, len(p.rows)
		found := total
		if order != nil {
			found = len(order)
		}
		to = min(from+st.window(), found)
		b.Window = &Window{Offset: from, Count: to - from, Found: found}
		for i, c := range t.list("columns") {
			sortable := !unsorted[valueTypeOf(c.get("value"))] || c.has("sortBy")
			columns[i].Sortable = &sortable
		}
	} else {
		var ok bool
		if list, ok = ev.rowList(t, s, e); !ok {
			return 0
		}
		total = len(list)
		sh = ev.shows(k, total, t.litInt("max", MaxRows))
		to = min(total, sh.limit)
	}
	expanded := map[string]bool{}
	for _, x := range st.Expanded {
		expanded[x] = true
	}
	cols := t.list("columns")
	letN := t.child("let")
	rows := make([]TableRow, 0, to-from)
	keys := make([]string, 0, to-from)
	seen := map[string]bool{}
	for at := from; at < to; at++ {
		i := at
		if order != nil {
			i = int(order[at])
		}
		if ev.cut || ev.stopMsg != "" || !paged && !ev.draws(sh, i) || !ev.node() {
			break
		}
		rs := ev.lets(letN, s.withRow(list[i], i))
		key := strconv.Itoa(i)
		if kf := t.get("rowKey"); kf != nil && kf.expr != nil {
			kr := ev.eval(kf.expr, rs)
			if !e.take(kr) {
				return 0
			}
			if !isEmpty(kr.v) {
				key = ev.textOf(kr.v)
			}
		}
		keys = append(keys, key)
		key = uniqueKey(seen, key)
		row := TableRow{K: ev.out(key), Cells: make([]*Value, 0, len(cols))}
		if ev.want != nil && strings.HasPrefix(ev.want.key, k+":bulk:") {
			ev.want.rows[row.K] = rs
			ev.want.order = append(ev.want.order, row.K)
		}
		for ci, c := range cols {
			v := ev.value(c.get("value"), rs, valueCtx{sort: true, key: k, row: key, col: ci, inRow: true})
			if v == nil {
				v = &Value{T: valueTypeOf(c.get("value")), State: stateEmpty, Empty: "—"}
			}
			v.Sort = ev.sortOf(c, v, rs)
			row.Cells = append(row.Cells, v)
		}
		row.Actions = ev.actions(t.list("rowActions"), rs, k+"["+row.K+"]", actionCtx{row: true})
		if oc := t.child("onRowClick"); oc != nil {
			row.OnClick = ev.action(oc, rs, k+"["+row.K+"]:onRowClick", actionCtx{row: true})
		}
		if ex := t.child("expand"); ex != nil {
			row.Expandable = true
			if expanded[row.K] {
				row.Expanded = ev.blocks(ex.list("blocks"), rs, k+"["+row.K+"]")
			}
		}
		rows = append(rows, row)
	}
	b.Rows = rows
	if paged {
		b.Window.Count = len(rows) // fewer when the model is full
		if ev.windows == nil {
			ev.windows = map[string]TableState{}
		}
		drawn := st
		drawn.Offset, drawn.Keys = from, keys
		ev.windows[k] = drawn
	} else {
		b.More, b.Next = ev.rest(sh, len(rows))
	}
	return total
}

// sortKey is a typed sort key: a number, a string, a bool or null.
func (ev *ev) sortKey(v any) any {
	switch t := v.(type) {
	case nil, bool:
		return t
	case string:
		return ev.out(cutString(t, maxSortKey))
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	}
	if f, ok := toFloat(v); ok {
		return f
	}
	return ev.out(cutString(ev.textOf(v), maxSortKey))
}

// maxSortKey is how much of a text sorts a row.
const maxSortKey = 256

// viewTable builds the ViewQuery of a view table: its scope terms are
// evaluated here to constants (4.6.1); its filter and columns are cells.
func (ev *ev) viewTable(b *Block, t *pnode, columns []TableColumn, s *bind, e *el) {
	vf := t.get("view")
	vn := vf.node
	if name, ok := vf.lit.(string); ok {
		vn = ev.p.root.child("views").child(name)
	}
	if vn == nil {
		e.take(res{st: stError, msg: fmt.Sprintf("%s: the table's view is not declared", ev.t.File)})
		return
	}
	q, ok := ev.viewQuery(vn, s, e)
	if !ok {
		return
	}
	var ids cellIDs
	for i, c := range t.list("columns") {
		col := &columns[i]
		col.Cell = ev.columnCell(c.get("value"), vn.litString("gvr"), &ids)
		col.Sort = ev.sortCell(c, col.Cell, &ids)
		sortable := col.Sort != ""
		col.Sortable = &sortable
	}
	q["columnIds"] = ids.list
	b.View = &ViewRef{Query: q, ColumnIDs: ids.list}
}

// viewQuery evaluates a view's scope (namespaces, labelSelector, ownerUid, args)
// to a realtime ViewQuery in protobuf JSON.
func (ev *ev) viewQuery(vn *pnode, s *bind, e *el) (map[string]any, bool) {
	q := map[string]any{"context": ev.in.Host.ClusterID, "gvr": vn.litString("gvr")}
	ns := ev.in.Host.Namespaces
	if f := vn.get("namespaces"); f != nil && f.expr != nil {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil, false
		}
		list, ok := r.v.([]any)
		if !ok && r.v != nil {
			e.take(ev.fail(f.expr, stError, fmt.Sprintf("namespaces needs a list, not %s", describeValue(r.v)), "type"))
			return nil, false
		}
		ns = nil
		for _, x := range list {
			if ev.cut {
				break
			}
			ns = append(ns, ev.ident(ev.textOf(x)))
		}
		if err := checkNames("namespaces", ns...); err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return nil, false
		}
	}
	if len(ns) > 0 {
		q["namespaces"] = append([]string(nil), ns...)
	}
	var terms []any
	if f := vn.get("labelSelector"); f != nil && f.expr != nil {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil, false
		}
		labels, err := selectorTerms(r.v)
		if err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return nil, false
		}
		for _, l := range labels {
			if err := checkNames("labelSelector", append([]string{l.Value, l.Key}, l.Values...)...); err != nil {
				e.take(ev.fail(f.expr, stError, err.Error(), "type"))
				return nil, false
			}
			term := map[string]any{"field": "FIELD_LABEL"}
			if len(l.Values) > 0 {
				term["key"] = ev.ident(l.Key)
				for _, v := range l.Values {
					ev.ident(v)
				}
				term["values"] = l.Values
			} else {
				term["value"] = ev.ident(l.Value)
			}
			if l.Negated {
				term["negated"] = true
			}
			terms = append(terms, term)
		}
	}
	if f := vn.get("ownerUid"); f != nil && f.expr != nil {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return nil, false
		}
		uid := ev.ident(ev.textOf(r.v))
		if err := checkNames("ownerUid", uid); err != nil {
			e.take(ev.fail(f.expr, stError, err.Error(), "type"))
			return nil, false
		}
		terms = append(terms, map[string]any{"field": "FIELD_OWNER_UID", "value": uid})
	}
	if vn.has("names") {
		e.take(res{st: stUnavailable, msg: "a view filtered by names needs the engine's exact-name term, which is not there yet"})
		return nil, false
	}
	filter := map[string]any{}
	if f := vn.get("filter"); f != nil && f.expr != nil {
		cel := f.expr.Source
		if len(f.expr.Compared) > 0 {
			more, ok := ev.comparedTerms(vn.child("args"), f.expr, s, e)
			if !ok {
				return nil, false
			}
			terms, cel = append(terms, more...), f.expr.Rest
		}
		if cel != "" {
			filter["cel"] = ev.ident(cel)
		}
	}
	if len(terms) > 0 {
		filter["terms"] = terms
	}
	if len(filter) > 0 {
		q["filter"] = filter
	}
	if fs := vn.litString("fieldSelector"); fs != "" {
		q["fieldSelector"] = fs
	}
	return q, true
}

// selectorTerms turns the label selector of a view, a map or kubectl's text, into
// FIELD_LABEL terms.
func selectorTerms(v any) ([]realtime.FilterTerm, error) {
	if text, ok := v.(string); ok {
		return view.ScopeTerms(view.TemplateScope{LabelSelector: text})
	}
	labels, err := labelTerms(v)
	terms := make([]realtime.FilterTerm, len(labels))
	for i, l := range labels {
		terms[i] = realtime.FilterTerm{Field: realtime.FilterLabel, Value: l}
	}
	return terms, err
}

// labelTerms are the labels of a map, as key=value.
func labelTerms(v any) ([]string, error) {
	switch t := v.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		keys := make([]string, 0, len(t))
		for key := range t {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make([]string, 0, len(keys))
		for _, key := range keys {
			v, err := labelValue(key, t[key])
			if err != nil {
				return nil, err
			}
			out = append(out, key+"="+v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("a label selector is a map or a string, not %s", describeValue(v))
}

// labelValue is the value of a label in a selector.
func labelValue(key string, v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case bool, int64, uint64, float64:
		return fmt.Sprint(v), nil
	}
	return "", fmt.Errorf("the label %s is %s, not a string", describeValue(key), describeValue(v))
}

// list resolves a list (4.6.2): items with item bound, at most max (50).
func (ev *ev) list(l *pnode, s *bind, k string) *Block {
	b := &Block{T: "list", K: k}
	var e el
	if l.has("view") {
		e.take(res{st: stUnavailable, msg: "a list of a view is not drawn yet; use a view table"})
		return ev.failed(b, &e)
	}
	f := l.get("items")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	list, ok := r.v.([]any)
	if !ok && r.v != nil {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("items needs a list, not %s", describeValue(r.v)), "type"))
		return ev.failed(b, &e)
	}
	total := len(list)
	b.Total = &total
	sh := ev.shows(k, total, l.litInt("max", 50))
	it := l.child("item")
	items := make([]ListItem, 0, min(total, sh.limit))
	for i, x := range list {
		if ev.cut || !ev.draws(sh, i) || !ev.node() {
			break
		}
		is := s.withItem(nItem, x, i)
		li := ListItem{K: strconv.Itoa(i), Icon: it.litString("icon")}
		if r := ev.text(it.get("title"), is); e.take(r) {
			li.Title = ev.out(r.str())
		}
		if f := it.get("subtitle"); f != nil {
			if r := ev.text(f, is); e.opt(r) {
				li.Subtitle = ev.out(r.str())
			}
		}
		if f := it.get("ref"); f != nil {
			if r := ev.eval(f.expr, is); e.take(r) && !isEmpty(r.v) {
				ref, err := ev.ref(f.expr, r.v)
				if err != nil {
					e.take(ev.fail(f.expr, stError, err.Error(), "type"))
				} else {
					li.Ref = ref
				}
			}
		}
		if e.failed() {
			return ev.failed(b, &e)
		}
		for ai, a := range it.get("accessories").listOrNil() {
			if v := ev.value(a, is, valueCtx{key: fmt.Sprintf("%s[%s].%d", k, li.K, ai)}); v != nil {
				li.Accessories = append(li.Accessories, v)
			}
		}
		if oc := it.child("onClick"); oc != nil {
			li.OnClick = ev.action(oc, is, k+"["+li.K+"]:onClick", actionCtx{})
		}
		li.Actions = ev.actions(it.list("actions"), is, k+"["+li.K+"]", actionCtx{})
		items = append(items, li)
	}
	b.Items = items
	b.More, b.Next = ev.rest(sh, len(items))
	if total == 0 {
		b.Empty = ev.empty(l.get("empty"), s, k, "")
	}
	return b
}

// listOrNil gives a list field's elements as value fields: maps and the
// bare-string shorthand alike.
func (f *field) listOrNil() []*field {
	if f == nil {
		return nil
	}
	out := make([]*field, 0, len(f.list))
	for _, n := range f.list {
		out = append(out, &field{node: n})
	}
	return out
}

// tree resolves a tree (4.6.3): roots, then children with item bound, at
// most maxNodes nodes (500, at most 2,000) and 32 levels.
func (ev *ev) tree(t *pnode, s *bind, k string) *Block {
	b := &Block{T: "tree", K: k}
	var e el
	expand := max(t.litInt("expandDepth", 1), 0)
	b.ExpandDepth = &expand
	budget := min(max(t.litInt("maxNodes", 500), 1), 2000)
	if src := t.child("source"); src != nil {
		if src.has("schema") {
			b = ev.schemaTree(b, src, s, budget)
		} else {
			b = ev.walkTree(b, t, s, budget)
		}
		if b.State == "" && len(b.Nodes) == 0 {
			b.Empty = ev.empty(t.get("empty"), s, k, "")
		}
		return b
	}
	f := t.get("roots")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	roots, ok := r.v.([]any)
	if !ok && r.v != nil {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("roots needs a list, not %s", describeValue(r.v)), "type"))
		return ev.failed(b, &e)
	}
	nodeN := t.child("node")
	var build func(items []any, path string, depth int) []*TreeNode
	build = func(items []any, path string, depth int) []*TreeNode {
		out := []*TreeNode{}
		for i, x := range items {
			if budget <= 0 || depth > 32 || ev.cut || ev.stopMsg != "" || !ev.node() {
				b.Truncated = true
				return out
			}
			budget--
			is := s.withItem(nItem, x, i)
			tn := &TreeNode{K: path + strconv.Itoa(i), Icon: nodeN.litString("icon")}
			if tn.Label, tn.Tone, tn.Ref = ev.nodeLook(nodeN, is, &e); e.failed() {
				return out
			}
			tn.Value = ev.value(nodeN.get("value"), is, valueCtx{key: k + "[" + tn.K + "]"})
			tn.Accessories = ev.accessories(nodeN, is, k+"["+tn.K+"]")
			if cf := t.get("children"); cf != nil && cf.expr != nil {
				cr := ev.eval(cf.expr, is)
				if !e.take(cr) {
					return out
				}
				if kids, ok := cr.v.([]any); ok && len(kids) > 0 {
					tn.Children = build(kids, tn.K+".", depth+1)
				} else if cr.v != nil && !ok {
					e.take(ev.fail(cf.expr, stError, fmt.Sprintf("children needs a list, not %s", describeValue(cr.v)), "type"))
					return out
				}
			}
			out = append(out, tn)
		}
		return out
	}
	b.Nodes = build(roots, "", 0)
	if e.failed() {
		return ev.failed(b, &e)
	}
	if len(roots) == 0 {
		b.Empty = ev.empty(t.get("empty"), s, k, "")
	}
	return b
}

var conditionColumns = []string{"type", "status", "reason", "message", "lastTransitionTime"}

// conditions resolves Kubernetes conditions with their tones (4.6.4).
func (ev *ev) conditions(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "conditions", K: k}
	var e el
	f := n.get("conditions")
	var list []any
	if f != nil && f.expr != nil {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return ev.failed(b, &e)
		}
		l, ok := r.v.([]any)
		if !ok && r.v != nil {
			e.take(ev.fail(f.expr, stError, fmt.Sprintf("conditions needs a list, not %s", describeValue(r.v)), "type"))
			return ev.failed(b, &e)
		}
		list = l
	} else if st, ok := s.self["status"].(map[string]any); ok {
		list, _ = st["conditions"].([]any)
	}
	cols := conditionColumns
	if cf := n.get("columns"); cf != nil && len(cf.strs) > 0 {
		cols = cf.strs
	}
	b.Columns = cols
	polarity := map[string]any{}
	neutral := map[string]bool{}
	if pf := n.child("polarity"); pf != nil {
		for typ, pv := range pf.f {
			w, _ := pv.lit.(string)
			if w == "neutral" {
				neutral[typ] = true
				continue
			}
			polarity[typ] = w
		}
	}
	problems := n.litString("show") == "problems"
	rows := make([]ConditionRow, 0, len(list))
	for i, x := range list {
		if i >= MaxListItems {
			ev.notice(fmt.Sprintf("A list shows at most %d items.", MaxListItems))
			break
		}
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		str := func(key string) string {
			s, _ := m[key].(string)
			return s
		}
		row := ConditionRow{Type: ev.out(str("type")), Status: ev.out(str("status")), Reason: ev.out(str("reason")), Message: ev.out(str("message")),
			LastTransitionTime: ev.out(str("lastTransitionTime")), LastUpdateTime: ev.out(str("lastUpdateTime"))}
		if g, ok := toFloat(m["observedGeneration"]); ok {
			n := int64(g)
			row.ObservedGeneration = &n
		}
		switch {
		case neutral[row.Type]:
			row.Tone = "neutral"
		default:
			t, err := conditionToneHelper().call(m, polarity)
			if err == nil && tones[t] {
				row.Tone = t
			}
		}
		if problems && row.Tone != "warn" && row.Tone != "error" {
			continue
		}
		if !ev.node() {
			break
		}
		rows = append(rows, row)
	}
	b.Rows = rows
	if n.get("columns") == nil && len(rows) > 0 {
		// Of the usual columns, those that some condition has something for.
		b.Columns = slices.DeleteFunc(slices.Clone(cols), func(col string) bool {
			return !slices.ContainsFunc(rows, func(r ConditionRow) bool {
				return map[string]string{"reason": r.Reason, "message": r.Message, "lastTransitionTime": r.LastTransitionTime}[col] != "" || col == "type" || col == "status"
			})
		})
	}
	return ev.failed(b, &e)
}

// timeline resolves ordered history (4.6.5), newest first by default.
func (ev *ev) timeline(t *pnode, s *bind, k string) *Block {
	b := &Block{T: "timeline", K: k, Order: orText(t.litString("order"), "desc")}
	var e el
	f := t.get("items")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	list, ok := r.v.([]any)
	if !ok && r.v != nil {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("items needs a list, not %s", describeValue(r.v)), "type"))
		return ev.failed(b, &e)
	}
	if len(list) > MaxPagedRows {
		list = list[:MaxPagedRows]
	}
	it := t.child("item")
	items := make([]TimelineItem, 0, len(list))
	for i, x := range list {
		if ev.stopMsg != "" {
			break
		}
		is := s.withItem(nItem, x, i)
		ti := TimelineItem{K: strconv.Itoa(i), Icon: it.litString("icon")}
		tf := it.get("time")
		tr := ev.eval(tf.expr, is)
		if !e.take(tr) {
			return ev.failed(b, &e)
		}
		at, err := readTime(tr.v)
		if err != nil {
			e.take(ev.fail(tf.expr, stError, err.Error(), "type"))
			return ev.failed(b, &e)
		}
		ti.Time, ti.at = at.Format(time.RFC3339), at.UnixNano()
		if r := ev.text(it.get("title"), is); e.take(r) {
			ti.Title = r.str()
		}
		if bf := it.get("body"); bf != nil {
			if r := ev.text(bf, is); e.opt(r) {
				ti.Body = r.str()
			}
		}
		if tone, r := ev.tone(it.get("tone"), is); e.take(r) {
			ti.Tone = tone
		}
		if rf := it.get("ref"); rf != nil {
			if r := ev.eval(rf.expr, is); e.take(r) && !isEmpty(r.v) {
				if ref, err := ev.ref(rf.expr, r.v); err != nil {
					e.take(ev.fail(rf.expr, stError, err.Error(), "type"))
				} else {
					ti.Ref = ref
				}
			}
		}
		if e.failed() {
			return ev.failed(b, &e)
		}
		items = append(items, ti)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if b.Order == "asc" {
			return items[i].at < items[j].at
		}
		return items[i].at > items[j].at
	})
	sh := ev.shows(k, len(items), t.litInt("max", 50))
	for i := range items {
		if !ev.draws(sh, i) || !ev.node() {
			items = items[:i]
			break
		}
		items[i].Title, items[i].Body = ev.out(items[i].Title), ev.out(items[i].Body)
	}
	b.Items = items
	b.More, b.Next = ev.rest(sh, len(items))
	return ev.failed(b, &e)
}

var stepStates = []string{"done", "current", "pending", "failed", "skipped"}

// steps resolves progress through known steps (4.6.6): an item's state,
// or the states current and failed give.
func (ev *ev) steps(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "steps", K: k, Orientation: orText(n.litString("orientation"), "horizontal"), Steps: []Step{}}
	var e el
	f := n.get("steps")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	list, ok := r.v.([]any)
	if !ok && r.v != nil {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("steps needs a list, not %s", describeValue(r.v)), "type"))
		return ev.failed(b, &e)
	}
	current := -1
	if cf := n.get("current"); cf != nil && cf.expr != nil {
		cr := ev.eval(cf.expr, s)
		if !e.take(cr) {
			return ev.failed(b, &e)
		}
		if c, ok := toFloat(cr.v); ok {
			current = int(c)
		}
	}
	failedNow := false
	if ff := n.get("failed"); ff != nil && ff.expr != nil {
		fr := ev.eval(ff.expr, s)
		if !e.take(fr) {
			return ev.failed(b, &e)
		}
		failedNow = fr.v == true
	}
	it := n.child("item")
	for i, x := range list {
		if i >= MaxListItems || !ev.node() {
			break
		}
		is := s.withItem(nItem, x, i)
		st := Step{Label: ev.textOf(x), State: "pending"}
		switch {
		case current < 0:
		case i < current:
			st.State = "done"
		case i == current && failedNow:
			st.State = "failed"
		case i == current:
			st.State = "current"
		}
		if it != nil {
			if lf := it.get("label"); lf != nil {
				if r := ev.text(lf, is); e.take(r) {
					st.Label = r.str()
				}
			}
			if df := it.get("detail"); df != nil {
				if r := ev.text(df, is); e.opt(r) {
					st.Detail = ev.out(r.str())
				}
			}
			if sf := it.get("state"); sf != nil && sf.expr != nil {
				sr := ev.eval(sf.expr, is)
				if !e.take(sr) {
					return ev.failed(b, &e)
				}
				if w, ok := sr.v.(string); ok && containsString(stepStates, w) {
					st.State = w
				} else if sr.v != nil {
					e.take(ev.fail(sf.expr, stError, fmt.Sprintf("state: %s is not one of %s", describeValue(sr.v), strings.Join(stepStates, ", ")), "type"))
					return ev.failed(b, &e)
				}
			}
		}
		st.Label = ev.out(st.Label)
		b.Steps = append(b.Steps, st)
	}
	return ev.failed(b, &e)
}
