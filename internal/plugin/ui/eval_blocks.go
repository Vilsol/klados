package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Blocks (sections 4.4 and 4.5): display blocks and containers. Keys are
// the block's place in the template ("2.0" is the first block of the third
// block), so they stay the same across updates; inside repeat they carry
// the item's key.

var blockKeys = []string{"include", "text", "markdown", "callout", "emptyState", "fields", "stats", "code", "source", "diff", "section", "group", "tabs", "conditions", "columns", "grid", "card", "repeat", "table", "list", "tree", "timeline", "steps", "events", "logs", "chart", "terminal", "graph", "picture", "related", "metadata", "overview", "yaml", "form", "actions"}

func blockType(n *pnode) string {
	for _, k := range blockKeys {
		if n.has(k) {
			if k == "source" {
				return "code"
			}
			return k
		}
	}
	return ""
}

func childKey(parent string, i int) string {
	if parent == "" {
		return strconv.Itoa(i)
	}
	return parent + "." + strconv.Itoa(i)
}

func (ev *ev) blocks(list []*pnode, s *bind, parent string) []*Block {
	out := make([]*Block, 0, len(list))
	var keys map[string]bool
	before := ""
	for i, n := range list {
		if ev.cut || ev.stopMsg != "" {
			break
		}
		if keys == nil && n.has("key") {
			// The blocks without a key have their places as keys.
			keys = make(map[string]bool, len(list))
			for i := range list {
				keys[strconv.Itoa(i)] = true
			}
		}
		ev.untold = ""
		b := ev.block(n, s, parent, childKey(parent, i), keys)
		// Of blocks in a row that cannot tell whether they are shown, for one reason, the first says so.
		if b != nil && (ev.untold == "" || ev.untold != before) {
			out = append(out, b)
		}
		before = ev.untold
	}
	ev.untold = ""
	return out
}

// failed puts a block in its element's state.
func (ev *ev) failed(b *Block, e *el) *Block {
	if !e.failed() {
		return b
	}
	return &Block{T: b.T, K: b.K, State: e.st.state(), Error: ev.why(e.msg)}
}

// maxKey bounds the text an item gives its key: keys repeat in the keys of
// everything inside.
const maxKey = 128

// uniqueKey is key, or key~2, key~3 when seen holds it, and adds it.
func uniqueKey(seen map[string]bool, key string) string {
	key = cutString(key, maxKey)
	k := key
	for n := 2; seen[k]; n++ {
		k = key + "~" + strconv.Itoa(n)
	}
	seen[k] = true
	return k
}

func (ev *ev) block(n *pnode, s *bind, parent, k string, keys map[string]bool) *Block {
	t := blockType(n)
	for i := 0; i < MaxDepth && ev.missing[t]; i++ {
		fb := n.child("fallback")
		if fb == nil {
			break
		}
		n, t = fb, blockType(fb)
	}
	if t == "" {
		return nil
	}
	if f := n.get("when"); f != nil && f.expr != nil {
		r := ev.eval(f.expr, s)
		if r.ok() && r.v != true {
			return nil
		}
		if !r.ok() {
			if !ev.node() {
				return nil
			}
			ev.untold = string(r.st.state()) + r.msg
			return &Block{T: t, K: k, State: r.st.state(), Error: ev.why(r.msg)}
		}
	}
	if f := n.get("key"); f != nil && f.expr != nil && t != "repeat" {
		r := ev.eval(f.expr, s)
		if !r.ok() {
			return &Block{T: t, K: k, State: r.st.state(), Error: ev.why(r.msg)}
		}
		if !isEmpty(r.v) {
			key := uniqueKey(keys, ev.textOf(r.v))
			if k = key; parent != "" {
				k = parent + "." + key
			}
		}
	}
	if !ev.node() {
		return nil
	}
	s = ev.lets(n.child("let"), s)
	k = ev.out(k)
	switch t {
	case "include":
		return ev.include(n, s, k)
	case "text":
		b := &Block{T: t, K: k}
		var e el
		if r := ev.text(n.get("text"), s); e.take(r) {
			b.Text = ev.out(r.str())
		}
		if tone, r := ev.tone(n.get("tone"), s); e.take(r) {
			b.Tone = tone
		}
		if e.stale && !e.failed() {
			b.State = stateStale
		}
		return ev.failed(b, &e)
	case "markdown":
		return ev.markdown(n, s, k)
	case "callout":
		return ev.callout(n, s, k)
	case "emptyState":
		return ev.emptyState(n.child("emptyState"), s, k)
	case "fields":
		return ev.fields(n.child("fields"), s, k)
	case "stats":
		return ev.stats(n.child("stats"), s, k)
	case "code":
		return ev.code(n, s, k)
	case "diff":
		return ev.diff(n, s, k)
	case "section":
		return ev.section(n.child("section"), s, k)
	case "group":
		return &Block{T: t, K: k, Blocks: ev.blocks(n.child("group").list("blocks"), s, k)}
	case "tabs":
		return ev.tabs(n, s, k)
	case "columns":
		return ev.columns(n, s, k)
	case "grid":
		g := n.child("grid")
		return &Block{T: t, K: k, MinWidth: orText(g.litString("minWidth"), "m"), Blocks: ev.blocks(g.list("blocks"), s, k)}
	case "card":
		return ev.card(n.child("card"), s, k)
	case "repeat":
		return ev.repeat(n, s, k)
	case "table":
		return ev.table(n.child("table"), s, k)
	case "list":
		return ev.list(n.child("list"), s, k)
	case "tree":
		return ev.tree(n.child("tree"), s, k)
	case "graph":
		return ev.graph(n.child("graph"), s, k)
	case "picture":
		return ev.picture(n, s, k)
	case "conditions":
		return ev.conditions(n, s, k)
	case "timeline":
		return ev.timeline(n.child("timeline"), s, k)
	case "steps":
		return ev.steps(n, s, k)
	case "events", "logs", "chart", "terminal", "related", "metadata", "overview", "yaml":
		return ev.hostBlock(t, n, s, k)
	case "form":
		return ev.form(n.child("form"), s, k)
	case "actions":
		acts := ev.actions(n.list("actions"), s, k, actionCtx{})
		if len(acts) == 0 {
			return nil
		}
		return &Block{T: t, K: k, Actions: acts, Align: orText(n.litString("align"), "start")}
	}
	return nil
}

// include expands a fragment: its blocks, in a group, with params bound to
// the include's arguments and the fragment's defaults.
func (ev *ev) include(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "group", K: k}
	var e el
	params := map[string]any{}
	given := n.child("params")
	names := make([]string, 0, len(n.fragParams))
	for name := range n.fragParams {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		def := n.fragParams[name]
		if g := given.get(name); g != nil && g.expr != nil {
			r := ev.eval(g.expr, s)
			if !e.take(r) {
				return ev.failed(b, &e)
			}
			params[name] = r.v
			continue
		}
		if def != nil && def.expr != nil {
			r := ev.eval(def.expr, s)
			if !e.take(r) {
				return ev.failed(b, &e)
			}
			params[name] = r.v
		} else {
			params[name] = nil
		}
	}
	fs := *s
	fs.params, fs.has = params, s.has|hasParams
	b.Blocks = ev.blocks(n.frag, &fs, k)
	return b
}

func (ev *ev) markdown(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "markdown", K: k}
	var e el
	f := n.get("markdown")
	var src string
	if f.expr != nil {
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return ev.failed(b, &e)
		}
		src = ev.textOf(r.v)
	} else if r := ev.text(f, s); e.take(r) {
		src = r.str()
	} else {
		return ev.failed(b, &e)
	}
	limit := min(max(n.litInt("maxLength", 32<<10), 1), MaxCodeBytes)
	if len(src) > limit {
		cut := limit
		for cut > 0 && src[cut]&0xC0 == 0x80 {
			cut--
		}
		src, b.Truncated = src[:cut], true
	}
	b.Doc = ev.markdownDoc(src)
	return b
}

// plainDoc keeps Markdown as it is written, in a paragraph for each part between
// empty lines.
func (ev *ev) plainDoc(src string) *RichText {
	doc := &RichText{Blocks: []RichBlock{}}
	for _, para := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		doc.Blocks = append(doc.Blocks, RichBlock{Kind: "paragraph", Inlines: []RichInline{{Kind: "text", Text: ev.out(para)}}})
	}
	return doc
}

func (ev *ev) callout(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "callout", K: k}
	c := n.child("callout")
	var e el
	if r := ev.text(c.get("title"), s); e.take(r) {
		b.Title = ev.out(r.str())
	}
	if f := c.get("body"); f != nil {
		if f.node != nil && f.node.has("markdown") {
			md := ev.markdown(f.node, s, k)
			if md.State != "" {
				return &Block{T: "callout", K: k, State: md.State, Error: md.Error}
			}
			b.BodyRich = md.Doc
		} else if r := ev.text(f, s); e.take(r) {
			b.Body = ev.out(r.str())
		}
	}
	if tone, r := ev.tone(c.get("tone"), s); e.take(r) {
		b.Tone = tone
	}
	b.Icon = c.litString("icon")
	b.Actions = ev.actions(c.list("actions"), s, k, actionCtx{})
	b.Live = c.litBool("live", false)
	if e.stale && !e.failed() {
		b.State = stateStale
	}
	return ev.failed(b, &e)
}

func (ev *ev) emptyState(c *pnode, s *bind, k string) *Block {
	b := &Block{T: "emptyState", K: k, Icon: c.litString("icon")}
	var e el
	if r := ev.text(c.get("title"), s); e.take(r) {
		b.Title = ev.out(r.str())
	}
	if f := c.get("body"); f != nil {
		if r := ev.text(f, s); e.take(r) {
			b.Body = ev.out(r.str())
		}
	}
	if a := c.child("action"); a != nil {
		b.Action = ev.action(a, s, k+":action", actionCtx{})
	}
	return ev.failed(b, &e)
}

// empty resolves a collection's empty: text, or an emptyState block.
func (ev *ev) empty(f *field, s *bind, k, def string) any {
	if f == nil {
		if def == "" {
			return nil
		}
		return def
	}
	if f.node != nil && f.node.has("emptyState") {
		return ev.emptyState(f.node.child("emptyState"), s, k+":empty")
	}
	if r := ev.text(f, s); r.ok() {
		return ev.out(r.str())
	}
	return def
}

func (ev *ev) fields(f *pnode, s *bind, k string) *Block {
	b := &Block{T: "fields", K: k, Layout: orText(f.litString("layout"), "grid")}
	items := make([]FieldItem, 0, len(f.list("items")))
	for i, it := range f.list("items") {
		if ev.cut {
			break
		}
		if w := it.get("when"); w != nil && w.expr != nil {
			r := ev.eval(w.expr, s)
			if r.ok() && r.v != true {
				continue
			}
			if !r.ok() {
				items = append(items, FieldItem{Label: ev.label(it, s), Value: &Value{T: valueTypeOf(it.get("value")), State: r.st.state(), Error: ev.why(r.msg)}})
				continue
			}
		}
		v := ev.value(it.get("value"), s, valueCtx{fields: true, key: childKey(k, i)})
		if v == nil {
			continue
		}
		var e el
		fi := FieldItem{Value: v}
		if r := ev.text(it.get("label"), s); e.take(r) {
			fi.Label = ev.out(r.str())
		} else {
			fi.Value = &Value{T: v.T, State: e.st.state(), Error: ev.why(e.msg)}
		}
		if hf := it.get("help"); hf != nil {
			if r := ev.text(hf, s); r.ok() {
				fi.Help = ev.out(r.str())
			}
		}
		items = append(items, fi)
	}
	if len(items) == 0 {
		ev.nodes--
		return nil
	}
	b.Items = items
	return b
}

// label is a field's label as far as it resolves, for an error row.
func (ev *ev) label(n *pnode, s *bind) string {
	if r := ev.text(n.get("label"), s); r.ok() {
		return ev.out(r.str())
	}
	return ""
}

func valueTypeOf(f *field) string {
	if f == nil || f.node == nil {
		return "text"
	}
	if t := valueType(f.node); t != "" {
		return t
	}
	return "text"
}

func (ev *ev) stats(f *pnode, s *bind, k string) *Block {
	b := &Block{T: "stats", K: k}
	items := make([]StatItem, 0, len(f.list("items")))
	for i, it := range f.list("items") {
		if ev.cut {
			break
		}
		v := ev.value(it.get("value"), s, valueCtx{key: childKey(k, i)})
		if v == nil {
			continue
		}
		var e el
		si := StatItem{Value: v}
		if r := ev.text(it.get("label"), s); e.take(r) {
			si.Label = ev.out(r.str())
		}
		if sf := it.get("sub"); sf != nil {
			if r := ev.text(sf, s); e.opt(r) {
				si.Sub = ev.out(r.str())
			}
		}
		if tone, r := ev.tone(it.get("tone"), s); e.take(r) {
			si.Tone = tone
		}
		if sp := it.child("sparkline"); sp != nil {
			spv := &Value{T: "sparkline"}
			var se el
			ev.sparklineValue(spv, sp, s, &se)
			if se.failed() {
				spv = &Value{T: "sparkline", State: se.st.state(), Error: ev.why(se.msg)}
			}
			si.Sparkline = spv
		}
		if oc := it.child("onClick"); oc != nil {
			si.OnClick = ev.action(oc, s, k+":"+strconv.Itoa(i), actionCtx{})
		}
		if e.failed() {
			si.Value = &Value{T: v.T, State: e.st.state(), Error: ev.why(e.msg)}
		}
		items = append(items, si)
	}
	if len(items) == 0 {
		ev.nodes--
		return nil
	}
	b.Items = items
	return b
}

func (ev *ev) code(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "code", K: k}
	var e el
	lang := n.litString("language")
	auto := lang == "auto"
	if auto {
		lang = ""
	}
	if r := ev.text(n.get("title"), s); e.take(r) {
		b.Title = ev.out(r.str())
	}
	ml := n.litInt("maxLines", 30)
	if src := n.child("source"); src != nil {
		r := ev.eval(src.get("ref").expr, s)
		if !e.take(r) {
			return ev.failed(b, &e)
		}
		if isEmpty(r.v) {
			b.State = stateEmpty
		} else if ref, err := ev.ref(src.get("ref").expr, r.v); err != nil {
			e.take(ev.fail(src.get("ref").expr, stError, err.Error(), "type"))
		} else {
			b.Source = ref
			if p := src.get("path"); p != nil && p.expr != nil {
				if pr := ev.eval(p.expr, s); e.take(pr) {
					b.SourcePath = ev.out(ev.textOf(pr.v))
				}
			}
		}
		if auto {
			// What the text looks like is known to whoever reads it.
			b.Language = languageOf(b.Title, "")
		} else {
			b.Language = orText(lang, "yaml")
		}
	} else {
		r := ev.eval(n.get("code").expr, s)
		if !e.take(r) {
			return ev.failed(b, &e)
		}
		text, isText := r.v.(string)
		if !isText && r.v != nil {
			y, err := ev.toYAML(r.v)
			if err != nil {
				e.take(ev.fail(n.get("code").expr, stError, err.Error(), "type"))
				return ev.failed(b, &e)
			}
			text = y
			lang = orText(lang, "yaml")
		}
		if text == "" && b.Title == "" {
			b.State = stateEmpty
		}
		if auto && lang == "" {
			lang = languageOf(b.Title, text)
		}
		ev.longText(b, text, ml)
		b.Language = orText(lang, "text")
	}
	b.MaxLines = &ml
	b.Wrap = n.litBool("wrap", false)
	return ev.failed(b, &e)
}

func (ev *ev) diff(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "diff", K: k, Mode: orText(n.litString("mode"), "split"), Language: orText(n.litString("language"), "yaml")}
	var e el
	d := n.child("diff")
	sides := [2]*string{}
	for i, key := range []string{"left", "right"} {
		f := d.get(key)
		r := ev.eval(f.expr, s)
		if !e.take(r) {
			return ev.failed(b, &e)
		}
		text, ok := r.v.(string)
		if !ok && r.v != nil {
			y, err := ev.toYAML(r.v)
			if err != nil {
				e.take(ev.fail(f.expr, stError, err.Error(), "type"))
				return ev.failed(b, &e)
			}
			text = y
		}
		if len(text) > MaxCodeBytes {
			b.Truncated = true
		}
		text = ev.outLimit(text, MaxCodeBytes)
		sides[i] = &text
	}
	b.Left, b.Right = sides[0], sides[1]
	b.LeftLabel, b.RightLabel = "Before", "After"
	if r := ev.text(n.get("leftLabel"), s); e.take(r) && n.has("leftLabel") {
		b.LeftLabel = ev.out(r.str())
	}
	if r := ev.text(n.get("rightLabel"), s); e.take(r) && n.has("rightLabel") {
		b.RightLabel = ev.out(r.str())
	}
	return ev.failed(b, &e)
}

func (ev *ev) collapsed(n *pnode, s *bind, e *el) bool {
	f := n.get("collapsed")
	if f == nil || f.expr == nil {
		return false
	}
	r := ev.eval(f.expr, s)
	return e.opt(r) && r.v == true
}

func (ev *ev) section(sec *pnode, s *bind, k string) *Block {
	b := &Block{T: "section", K: k, Collapsible: sec.litBool("collapsible", false)}
	var e el
	if f := sec.get("title"); f != nil {
		if r := ev.text(f, s); e.opt(r) {
			b.Title = ev.out(r.str())
		}
	}
	if f := sec.get("description"); f != nil {
		if r := ev.text(f, s); e.opt(r) {
			b.Description = ev.out(r.str())
		}
	}
	b.Collapsed = ev.collapsed(sec, s, &e)
	if e.failed() {
		return ev.failed(b, &e)
	}
	b.Actions = ev.actions(sec.list("actions"), s, k, actionCtx{})
	b.Blocks = ev.blocks(sec.list("blocks"), s, k)
	return b
}

// tabs evaluates the selected tab only (9.5 13): the others carry their id,
// label and badge, and come without blocks, pending.
func (ev *ev) tabs(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "tabs", K: k, Tabs: []*Tab{}}
	selected := ev.in.Tabs[k]
	var visible []*pnode
	for _, tn := range n.list("tabs") {
		if w := tn.get("when"); w != nil && w.expr != nil {
			if r := ev.eval(w.expr, s); r.ok() && r.v != true {
				continue
			}
		}
		visible = append(visible, tn)
	}
	found := false
	for _, tn := range visible {
		if tn.litString("id") == selected {
			found = true
		}
	}
	if !found && len(visible) > 0 {
		selected = visible[0].litString("id")
	}
	for _, tn := range visible {
		if ev.cut || !ev.node() {
			break
		}
		id := tn.litString("id")
		tab := &Tab{ID: id}
		if r := ev.text(tn.get("label"), s); r.ok() {
			tab.Label = ev.out(r.str())
		} else {
			tab.Label, tab.State = id, r.st.state()
		}
		tab.Badge = ev.value(tn.get("badge"), s, valueCtx{key: k + "/" + id})
		if w := tn.get("when"); w != nil && w.expr != nil {
			if r := ev.eval(w.expr, s); !r.ok() {
				tab.State = r.st.state()
			}
		}
		if id == selected && tab.State == "" {
			tab.Blocks = ev.blocks(tn.list("blocks"), s, k+"/"+id)
		} else if tab.State == "" {
			tab.State = statePending
		}
		b.Tabs = append(b.Tabs, tab)
	}
	return b
}

func (ev *ev) columns(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "columns", K: k}
	cols := make([]ColumnEntry, 0, len(n.list("columns")))
	for i, c := range n.list("columns") {
		w := min(max(c.litInt("width", 1), 1), 4)
		cols = append(cols, ColumnEntry{Width: w, Blocks: ev.blocks(c.list("blocks"), s, fmt.Sprintf("%s.c%d", k, i))})
	}
	b.Columns = cols
	return b
}

func (ev *ev) card(c *pnode, s *bind, k string) *Block {
	b := &Block{T: "card", K: k, Icon: c.litString("icon"), Collapsible: c.litBool("collapsible", false)}
	var e el
	if r := ev.text(c.get("title"), s); e.take(r) {
		b.Title = ev.out(r.str())
	}
	if f := c.get("subtitle"); f != nil {
		if r := ev.text(f, s); e.opt(r) {
			b.Subtitle = ev.out(r.str())
		}
	}
	b.Collapsed = ev.collapsed(c, s, &e)
	if e.failed() {
		return ev.failed(b, &e)
	}
	b.Badge = ev.value(c.get("badge"), s, valueCtx{key: k + ":badge"})
	if oc := c.child("onClick"); oc != nil {
		b.OnClick = ev.action(oc, s, k+":onClick", actionCtx{})
	}
	b.Actions = ev.actions(c.list("actions"), s, k, actionCtx{})
	b.Blocks = ev.blocks(c.list("blocks"), s, k)
	return b
}

// repeat draws its blocks once per item (4.5.7), keyed by key (default the
// index): max items (default 50, at most 200) until a window asks for more.
func (ev *ev) repeat(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "repeat", K: k}
	var e el
	f := n.get("repeat")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	var list []any
	switch x := r.v.(type) {
	case nil:
	case []any:
		list = x
	default:
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("repeat needs a list, not %s", describeValue(r.v)), "type"))
		return ev.failed(b, &e)
	}
	total := len(list)
	b.Total = &total
	sh := ev.shows(k, total, n.litInt("max", 50))
	as := orText(n.litString("as"), nItem)
	items := make([]RepeatItem, 0, min(total, sh.limit))
	seen := map[string]bool{}
	for i, x := range list {
		if ev.cut || ev.stopMsg != "" || !ev.draws(sh, i) || !ev.node() {
			break
		}
		is := s.withItem(as, x, i)
		key := strconv.Itoa(i)
		if kf := n.get("key"); kf != nil && kf.expr != nil {
			kr := ev.eval(kf.expr, is)
			if !kr.ok() {
				return &Block{T: "repeat", K: k, State: kr.st.state(), Error: ev.why(kr.msg)}
			}
			if !isEmpty(kr.v) {
				key = ev.textOf(kr.v)
			}
		}
		key = ev.out(uniqueKey(seen, key))
		items = append(items, RepeatItem{K: key, Blocks: ev.blocks(n.list("blocks"), is, k+"["+key+"]")})
	}
	b.Items = items
	b.More, b.Next = ev.rest(sh, len(items))
	if total == 0 {
		b.Empty = ev.empty(n.get("empty"), s, k, "")
	}
	return b
}
