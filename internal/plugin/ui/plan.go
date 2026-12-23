package ui

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// A plan is a loaded template prepared for evaluation, once per template:
// its raw tree with every field resolved to its compiled expression, its
// interpolated text, its bare word or its literal, so that an evaluation
// walks pointers and never builds a JSON pointer or looks one up.

type plan struct {
	root *pnode
	// file names the template for messages.
	file string
	// paths holds the expressions that are a plain field path (status.phase,
	// let.p), by expression: the evaluator walks those without CEL, as the
	// Projector does (projection.simplePath).
	paths map[*Expr][]string
	// live holds the live forms among the panel's blocks, and among those of
	// each dialog, by its id: what else is there may read their values.
	live map[string][]*pnode
}

var simplePath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)

func pathOf(e *Expr) []string {
	src := strings.TrimSpace(e.Source)
	if !simplePath.MatchString(src) {
		return nil
	}
	switch src {
	case "true", "false", "null":
		return nil
	}
	segs := strings.Split(src, ".")
	if segs[0] == nLet {
		segs[0] = LetVariable
	}
	return segs
}

// pnode is one map of the template.
type pnode struct {
	ptr string
	f   map[string]*field
	// lets is the order of the node's expression fields as written: a let
	// map's names, each reading those before it.
	lets []string
	// frag holds the blocks of a fragment an include block expands to, and
	// fragParams the defaults of its parameters.
	frag       []*pnode
	fragParams map[string]*field
}

// field is one key of a map: exactly one of the forms is set.
type field struct {
	expr  *Expr
	text  *Text
	query *PromQL
	word  string
	lit   any // a scalar written as is (prose without ${}, an id, a bool, a number)
	node  *pnode
	list  []*pnode
	// strs is a list of scalars (a conditions column list, event types), and
	// scalars the same list as fields (a bool's two labels are text).
	strs    []string
	scalars []*field
	// raw is the value as written, for const data sources.
	raw any
}

func (p *plan) get(n *pnode, key string) *field {
	if n == nil {
		return nil
	}
	return n.f[key]
}

// maxPlanDepth bounds the plan's recursion whatever the loader let through.
const maxPlanDepth = (MaxIncludeDepth + 1) * (MaxDepth + 1)

func (t *Template) getPlan() *plan {
	t.planOnce.Do(func() {
		p := &plan{file: t.File, paths: map[*Expr][]string{}}
		for _, e := range t.Exprs {
			if segs := pathOf(e); segs != nil {
				p.paths[e] = segs
			}
		}
		p.root = p.compile(t, t.Raw, "", 0, nil)
		p.live = map[string][]*pnode{"": liveForms(p.root.get("blocks"))}
		if d := p.root.child("dialogs"); d != nil {
			for id, f := range d.f {
				p.live[id] = liveForms(f.node.get("blocks"))
			}
		}
		t.plan = p
	})
	return t.plan
}

func (p *plan) compile(t *Template, m map[string]any, ptr string, depth int, includes []string) *pnode {
	n := &pnode{ptr: ptr, f: make(map[string]*field, len(m))}
	if depth > maxPlanDepth {
		return n
	}
	for k, v := range m {
		if strings.HasPrefix(k, "x-") {
			continue
		}
		n.f[k] = p.field(t, v, ptr+"/"+escapePointer(k), depth+1, includes)
	}
	if name, ok := m["include"].(string); ok {
		p.expand(t, n, name, depth, includes)
	}
	n.lets = letOrder(n)
	return n
}

// liveForms finds them where the loader's liveInputs does.
func liveForms(f *field) []*pnode {
	if f == nil {
		return nil
	}
	var out []*pnode
	nodes := f.list
	if f.node != nil {
		nodes = append(slices.Clone(nodes), f.node)
	}
	for _, n := range nodes {
		if form := n.child("form"); form.litBool("live", false) {
			out = append(out, form)
		}
		for _, k := range n.keys() {
			if k != "form" {
				out = append(out, liveForms(n.f[k])...)
			}
		}
	}
	return out
}

// letOrder orders a node's expression fields by their place in the file,
// which the raw map lost.
func letOrder(n *pnode) []string {
	names := make([]string, 0, len(n.f))
	for k, f := range n.f {
		if f.expr != nil {
			names = append(names, k)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := n.f[names[i]].expr, n.f[names[j]].expr
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return names[i] < names[j]
	})
	return names
}

// expand prepares the fragment an include block names: its blocks and its
// parameters' defaults, under <site>/@<name> as the loader compiled them.
func (p *plan) expand(t *Template, n *pnode, name string, depth int, includes []string) {
	frag := t.FragmentRaw[name]
	if frag == nil || len(includes) >= MaxIncludeDepth || containsString(includes, name) {
		return
	}
	inc := append(append([]string(nil), includes...), name)
	base := n.ptr + "/@" + name
	if blocks, ok := frag["blocks"].([]any); ok {
		for i, b := range blocks {
			if bm, ok := b.(map[string]any); ok {
				n.frag = append(n.frag, p.compile(t, bm, base+"/blocks/"+strconv.Itoa(i), depth+1, inc))
			}
		}
	}
	if params, ok := frag["params"].(map[string]any); ok {
		n.fragParams = map[string]*field{}
		for pn, decl := range params {
			d, _ := decl.(map[string]any)
			ptr := base + "/params/" + escapePointer(pn) + "/default"
			f := &field{}
			if def, ok := d["default"]; ok {
				f = p.field(t, def, ptr, depth+1, inc)
			}
			n.fragParams[pn] = f
		}
	}
}

func (p *plan) field(t *Template, v any, ptr string, depth int, includes []string) *field {
	f := &field{raw: v}
	switch x := v.(type) {
	case map[string]any:
		f.node = p.compile(t, x, ptr, depth, includes)
	case []any:
		for i, it := range x {
			ip := ptr + "/" + strconv.Itoa(i)
			switch y := it.(type) {
			case map[string]any:
				f.list = append(f.list, p.compile(t, y, ip, depth, includes))
			case string:
				if e := t.Exprs[ip]; e != nil {
					// A bare string where a value goes is a text value.
					f.list = append(f.list, &pnode{ptr: ip, f: map[string]*field{"text": {expr: e}}})
				}
				f.strs = append(f.strs, y)
				f.scalars = append(f.scalars, p.field(t, y, ip, depth, includes))
			default:
				f.strs = append(f.strs, scalarText(y))
				f.scalars = append(f.scalars, &field{lit: y, raw: y})
			}
		}
	case string:
		switch {
		case t.Exprs[ptr] != nil:
			f.expr = t.Exprs[ptr]
		case t.Texts[ptr] != nil:
			f.text = t.Texts[ptr]
		case t.Queries[ptr] != nil:
			f.query = t.Queries[ptr]
		case t.Words[ptr] != "":
			f.word = t.Words[ptr]
		default:
			f.lit = x
		}
	default:
		f.lit = x
	}
	return f
}

func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func escapePointer(s string) string {
	if !strings.ContainsAny(s, "~/") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Accessors over a node's fields.

func (n *pnode) get(key string) *field {
	if n == nil {
		return nil
	}
	return n.f[key]
}

func (n *pnode) has(key string) bool { return n.get(key) != nil }

// litString is a literal string field, or "".
func (n *pnode) litString(key string) string {
	f := n.get(key)
	if f == nil {
		return ""
	}
	if s, ok := f.lit.(string); ok {
		return s
	}
	return f.word
}

func (n *pnode) litBool(key string, def bool) bool {
	f := n.get(key)
	if f == nil {
		return def
	}
	if b, ok := f.lit.(bool); ok {
		return b
	}
	return def
}

func (n *pnode) litInt(key string, def int) int {
	f := n.get(key)
	if f == nil {
		return def
	}
	if num, ok := f.lit.(json.Number); ok {
		if i, err := num.Int64(); err == nil {
			return int(i)
		}
		if fl, err := num.Float64(); err == nil {
			return int(fl)
		}
	}
	return def
}

func (n *pnode) litFloat(key string) (float64, bool) {
	f := n.get(key)
	if f == nil {
		return 0, false
	}
	if num, ok := f.lit.(json.Number); ok {
		if fl, err := num.Float64(); err == nil {
			return fl, true
		}
	}
	return 0, false
}

func (n *pnode) child(key string) *pnode {
	if f := n.get(key); f != nil {
		return f.node
	}
	return nil
}

func (n *pnode) list(key string) []*pnode {
	if f := n.get(key); f != nil {
		return f.list
	}
	return nil
}
