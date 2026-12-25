package ui

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/cel-go/common/ast"

	"github.com/Vilsol/klados/internal/celenv"
)

// An include in the place of a value or an action (docs/PLUGIN_UI.md, 3.9) is
// replaced before the walk by what the fragment has there, with what the include
// gives written into its expressions in the place of params.<name>. All that
// follows, from the permissions to the cells of a list and RunAction, sees a
// template without it. Fragments of blocks stay, and have their params at run time.

// inclusion is what an include put in the place of the node that has it.
type inclusion struct {
	// site is the include as it is written, bad what is wrong with it.
	site     *node
	place    string // value or action
	name     string
	frag     *fragFile
	bad, fix string
	defaults map[string]*node // the parameters that the include leaves out
}

// origin is where a node is written that an include put into another file.
type origin struct {
	frag *fragFile
	// The node's path from the depth of the include on is its path in the
	// fragment, below under.
	depth int
	under []string
	// from is where the include stands.
	from string
}

func (o *origin) path(path []string) []string {
	return append(slices.Clone(o.under), path[min(o.depth, len(path)):]...)
}

// cut is a parameter in an expression: at from to to of what is written there
// stands what the include gives, at at to end of the whole.
type cut struct{ at, end, from, to int }

// written is the offset in a scalar as it is written, for one in its value.
func (n *node) written(off int) int {
	shift := 0
	for _, c := range n.cuts {
		if off < c.at {
			break
		}
		if off < c.end {
			return c.from
		}
		shift = c.to - c.end
	}
	return off + shift
}

// copyOf is n as it stands at o.
func (n *node) copyOf(o *origin) *node {
	if n == nil {
		return nil
	}
	c := *n
	c.origin, c.keys, c.vals, c.items = o, make([]*node, len(n.keys)), make([]*node, len(n.vals)), make([]*node, len(n.items))
	for i := range n.keys {
		c.keys[i], c.vals[i] = n.keys[i].copyOf(o), n.vals[i].copyOf(o)
	}
	for i := range n.items {
		c.items[i] = n.items[i].copyOf(o)
	}
	return &c
}

// weight is about what a copy of n takes, in bytes.
func (n *node) weight() int64 {
	if n == nil {
		return 0
	}
	w := int64(16 + len(n.raw))
	for i := range n.keys {
		w += n.keys[i].weight() + n.vals[i].weight()
	}
	for _, it := range n.items {
		w += it.weight()
	}
	return w
}

// argument is what an include gives a parameter: an expression, and the names
// that it reads.
type argument struct {
	text  string
	reads []string
}

// given is what the expressions of a fragment read as params.
type given struct {
	args map[string]argument
	// bound are the names that mean something else here than at the include.
	bound []string
	p     *pluginLoad
}

func (g *given) binding(names ...string) *given {
	if g == nil {
		return nil
	}
	c := *g
	c.bound = append(slices.Clone(g.bound), names...)
	return &c
}

type expander struct {
	p     *pluginLoad
	frags map[string]*fragFile
	file  string
	// chain are the fragments that what is walked now comes from.
	chain []string
}

// expand puts the values and actions of fragments into a template, or a
// fragment of blocks, whose tree is described by m.
func (p *pluginLoad) expand(file string, frags map[string]*fragFile, root *node, m map[string]any, def string, depth int) {
	x := &expander{p: p, frags: frags, file: file}
	x.walk(root, m, def, depth, nil)
}

func (x *expander) walk(n *node, m map[string]any, def string, depth int, g *given) {
	if n == nil {
		return
	}
	s := x.p.s
	m, def = s.resolveFor(m, def, n)
	if m == nil {
		return
	}
	switch n.kind {
	case scalarNode:
		if g != nil {
			x.fill(n, m, g)
		}
	case seqNode:
		items, _ := m["items"].(map[string]any)
		for _, it := range n.items {
			x.walk(it, items, def, depth+1, g)
		}
	case mapNode:
		props := map[string]prop{}
		s.collect(m, n, def, props, 0)
		for i, k := range n.keys {
			p, ok := props[k.raw]
			if !ok || strings.HasPrefix(k.raw, "x-") {
				continue
			}
			inner := g
			switch {
			case k.raw == "item" && p.owner == "ValueChips":
				inner = g.binding(nItem, nIndex)
			case k.raw == "onSuccess":
				inner = g.binding(nResult)
			}
			x.walk(n.vals[i], p.schema, p.owner, depth+1, inner)
		}
		if def == "ValueObject" || def == "Action" {
			if name, ok := n.get("include").str(); ok {
				x.include(n, name, def, depth)
			}
		}
	}
}

// include makes n what the fragment has. Its params are filled in already.
func (x *expander) include(n *node, name, def string, depth int) {
	site := *n
	inc := &inclusion{site: &site, place: map[string]string{"ValueObject": "value", "Action": "action"}[def], name: name, frag: x.frags[name], defaults: map[string]*node{}}
	bad := func(msg, fix string) {
		inc.bad, inc.fix = msg, fix
		*n = node{kind: mapNode, line: site.line, col: site.col, origin: site.origin, incs: []*inclusion{inc}}
	}
	if slices.Contains(x.chain, name) {
		bad(fmt.Sprintf("include cycle: %s → %s", strings.Join(x.chain, " → "), name), "a fragment must not include itself, directly or through others")
		return
	}
	if len(x.chain) >= MaxIncludeDepth {
		if inc.frag != nil {
			inc.frag.used = true
		}
		bad(fmt.Sprintf("includes nest deeper than %d (%s → %s)", MaxIncludeDepth, strings.Join(x.chain, " → "), name), "flatten the fragments")
		return
	}
	frag := inc.frag
	if frag == nil {
		names := sortedKeys(x.frags)
		if near := x.frags[nearest(name, names)]; near != nil {
			near.used = true
		}
		bad(fmt.Sprintf("there is no fragment %s", name), orHint(didYouMean(name, names), "create fragments/"+name+".yaml next to the template"))
		return
	}
	frag.used = true
	if frag.broken {
		bad(fmt.Sprintf("fragment %s has problems", name), "fix "+frag.file+" first")
		return
	}
	what := frag.root.get(inc.place)
	if what == nil {
		bad(fmt.Sprintf("fragment %s has no %s, and here stands one", name, inc.place), "include one that is written with "+inc.place+": in the place of blocks:")
		return
	}
	if !x.p.charge(what.weight()) {
		bad(fmt.Sprintf("the plugin's templates exceed %d MiB together, with what their includes put in", MaxPluginBytes>>20), "remove templates the plugin does not need, or make the fragments smaller")
		return
	}
	o := &origin{frag: frag, depth: depth, under: []string{inc.place}, from: fmt.Sprintf("%s:%d:%d", orText(site.file(), x.file), site.line, site.col)}
	if site.origin != nil {
		o.from += " via " + site.origin.from
	}
	g := &given{args: map[string]argument{}, p: x.p}
	for _, pn := range sortedKeys(frag.params) {
		arg := site.get("params").get(pn)
		if arg == nil {
			if d := frag.root.get("params").get(pn).get("default"); d != nil {
				arg = d.copyOf(&origin{frag: frag, depth: depth, under: []string{"params", pn, "default"}, from: o.from})
				inc.defaults[pn] = arg
			}
		}
		g.args[pn] = x.p.argument(arg)
	}
	c := what.copyOf(o)
	if c.kind == scalarNode {
		c = &node{kind: mapNode, keys: []*node{{raw: "text", value: "text", line: c.line, col: c.col, origin: o}}, vals: []*node{c}}
	}
	inner := *x
	inner.chain = append(slices.Clone(x.chain), name)
	inner.walk(c, x.p.s.defs[def], def, depth, g)
	c.line, c.col, c.origin, c.incs = site.line, site.col, site.origin, append([]*inclusion{inc}, c.incs...)
	if id := site.get("id"); id != nil {
		if i := slices.IndexFunc(c.keys, func(k *node) bool { return k.raw == "id" }); i >= 0 {
			c.keys, c.vals = slices.Delete(c.keys, i, i+1), slices.Delete(c.vals, i, i+1)
		}
		c.keys, c.vals = append(c.keys, site.keyNode("id")), append(c.vals, id)
	}
	*n = *c
}

var literal = regexp.MustCompile(`^('[^'\\]*'|"[^"\\]*"|[0-9]+|\[\])$`)

func (p *pluginLoad) argument(n *node) argument {
	src, ok := n.str()
	if !ok || n.bad != "" {
		return argument{text: "null"}
	}
	src = strings.TrimSpace(uncommented(src))
	parsed, err := p.parse(src)
	if err != nil {
		return argument{text: "null"} // which the check of the include says
	}
	if !simplePath.MatchString(src) && !literal.MatchString(src) {
		src = "(" + src + ")"
	}
	return argument{text: src, reads: authorNames(parsed.Free)}
}

// parse is that of the template environment. What a fragment has is read again for
// each include of it.
func (p *pluginLoad) parse(src string) (*celenv.Parsed, error) {
	if done, ok := p.parsed[src]; ok {
		return done.of, done.err
	}
	of, err := templateEnv().Parse(src)
	if p.parsed == nil {
		p.parsed = map[string]parsed{}
	}
	p.parsed[src] = parsed{of, err}
	return of, err
}

type parsed struct {
	of  *celenv.Parsed
	err error
}

// uncommented is src without its comments, which would go on over what comes
// after it.
func uncommented(src string) string {
	if !strings.Contains(src, "//") {
		return src
	}
	var b strings.Builder
	for i := 0; i < len(src); {
		end := celenv.SkipText(src, i)
		if end == i {
			end++
		} else if src[i] == '/' {
			i = end
			continue
		}
		b.WriteString(src[i:end])
		i = end
	}
	return b.String()
}

// fill puts the arguments into the scalar n, where m has it hold expressions.
func (x *expander) fill(n *node, m map[string]any, g *given) {
	src, ok := n.str()
	if !ok || !strings.Contains(src, nParams) {
		return
	}
	out, cuts, why, fix := src, []cut(nil), "", ""
	switch {
	case m["x-cel"] != nil:
		if words, _ := m["x-words"].([]any); slices.Contains(words, any(src)) || m["x-gvr"] == true && gvrConstant.MatchString(src) {
			return
		}
		out, cuts, why, fix = g.into(src, 0, 0)
	case m["x-text"] == true || m["x-promql"] == true:
		segs, _, err := splitText(src)
		if err != nil || strings.HasPrefix(src, "$t:") {
			return
		}
		var b strings.Builder
		last := 0
		for _, seg := range segs {
			if !seg.isExpr {
				continue
			}
			b.WriteString(src[last:seg.offset])
			with, more, bad, how := g.into(seg.expr, seg.offset, b.Len())
			b.WriteString(with)
			cuts, last = append(cuts, more...), seg.offset+len(seg.expr)
			if why == "" {
				why, fix = bad, how
			}
		}
		b.WriteString(src[last:])
		out = b.String()
	default:
		return
	}
	if why == "" && !x.p.charge(int64(len(out)-len(src))) {
		why, fix = fmt.Sprintf("the plugin's templates exceed %d MiB together, with what their includes put in", MaxPluginBytes>>20), "remove templates the plugin does not need, or pass less"
	}
	if why != "" {
		n.bad, n.fix = why, fix
		return
	}
	n.value, n.cuts = out, cuts
}

// charge adds to the bytes of the plugin's templates; false when that is more
// than a plugin may have.
func (p *pluginLoad) charge(n int64) bool {
	if p.total+max(n, 0) > MaxPluginBytes {
		return false
	}
	p.total += max(n, 0)
	return true
}

// into is the expression src, which stands at the offset from of its scalar, with
// the arguments in it. The whole has it at the offset at.
func (g *given) into(src string, from, at int) (out string, cuts []cut, why, fix string) {
	if !strings.Contains(src, nParams) {
		return src, nil, "", ""
	}
	p, err := g.p.parse(src)
	if err != nil {
		return src, nil, "", "" // where it is compiled says what is wrong
	}
	if why, fix = g.refuses(p.Ast.NativeRep().Expr(), nil); why != "" {
		return src, nil, why, fix
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(src); i++ {
		if end := celenv.SkipText(src, i); end > i {
			i = end - 1
			continue
		}
		name, end := paramAt(src, i)
		if name == "" {
			continue
		}
		b.WriteString(src[last:i])
		start := at + b.Len()
		b.WriteString(g.args[name].text)
		cuts = append(cuts, cut{at: start, end: at + b.Len(), from: from + i, to: from + end})
		if b.Len() > celenv.TemplateExpressionLength && utf8.RuneCountInString(b.String()) > celenv.TemplateExpressionLength {
			return src, nil, fmt.Sprintf("with its parameters the expression is longer than %d characters", celenv.TemplateExpressionLength), "pass less: what is long goes into a let of the template, and let.<name> into the parameter"
		}
		last, i = end, end-1
	}
	b.WriteString(src[last:])
	return b.String(), cuts, "", ""
}

// paramAt is the name of the parameter that is read at src[i], and where that ends.
func paramAt(src string, i int) (string, int) {
	if !strings.HasPrefix(src[i:], nParams) || i > 0 && isIdentByte(src[i-1]) {
		return "", 0
	}
	if before := strings.TrimRight(src[:i], " \t\r\n"); strings.HasSuffix(before, ".") || strings.HasSuffix(before, ".?") {
		return "", 0
	}
	space := func(j int) int {
		return j + len(src[j:]) - len(strings.TrimLeft(src[j:], " \t\r\n"))
	}
	j := space(i + len(nParams))
	if j >= len(src) || src[j] != '.' {
		return "", 0
	}
	j = space(j + 1)
	end := j
	for end < len(src) && isIdentByte(src[end]) {
		end++
	}
	return src[j:end], end
}

// refuses is why the arguments cannot be put into e, inside of which the names
// of here are items of lists.
func (g *given) refuses(e ast.Expr, here []string) (why, fix string) {
	const read = "write params.<name>, as in params.word"
	each := func(of ...ast.Expr) bool {
		for _, o := range of {
			if why, fix = g.refuses(o, here); why != "" {
				return true
			}
		}
		return false
	}
	switch e.Kind() {
	case ast.IdentKind:
		if e.AsIdent() == nParams {
			return "a value or an action of a fragment has its parameters one by one, not params as a whole", read
		}
	case ast.SelectKind:
		sel := e.AsSelect()
		if of := sel.Operand(); of.Kind() != ast.IdentKind || of.AsIdent() != nParams {
			each(of)
			return why, fix
		}
		name := sel.FieldName()
		if sel.IsTestOnly() {
			return "a parameter is always there: has(params." + name + ") says nothing", "give it a default, and compare it with that"
		}
		arg, ok := g.args[name]
		if !ok {
			return fmt.Sprintf("params.%s is not a parameter of this fragment", name), orHint(didYouMean(name, sortedKeys(g.args)), "declare it under params:")
		}
		for _, r := range arg.reads {
			if slices.Contains(here, r) || slices.Contains(g.bound, r) {
				return fmt.Sprintf("the parameter %s reads %s, and in this place of the fragment %s is something else", name, r, r), "give the item in the fragment another name, or pass what it reads as a let"
			}
		}
	case ast.CallKind:
		c := e.AsCall()
		if c.IsMemberFunction() && each(c.Target()) {
			return why, fix
		}
		each(c.Args()...)
	case ast.ListKind:
		each(e.AsList().Elements()...)
	case ast.MapKind:
		for _, ent := range e.AsMap().Entries() {
			if me := ent.AsMapEntry(); each(me.Key(), me.Value()) {
				break
			}
		}
	case ast.StructKind:
		for _, f := range e.AsStruct().Fields() {
			if each(f.AsStructField().Value()) {
				break
			}
		}
	case ast.ComprehensionKind:
		c := e.AsComprehension()
		if each(c.IterRange(), c.AccuInit()) {
			return why, fix
		}
		names := []string{c.IterVar(), c.AccuVar()}
		if c.HasIterVar2() {
			names = append(names, c.IterVar2())
		}
		if slices.Contains(names, nParams) {
			return "an item cannot be called params here", "give it another name"
		}
		here = append(slices.Clone(here), names...)
		each(c.LoopCondition(), c.LoopStep(), c.Result())
	}
	return why, fix
}

// included checks what an include gives the fragment that n is of, in the scope
// where it stands; false when n is not worth walking.
func (w *tw) included(n *node, path []string, sc scope) bool {
	for _, inc := range n.incs {
		if !w.inclusion(inc, path, sc) {
			return false
		}
	}
	return true
}

func (w *tw) inclusion(inc *inclusion, path []string, sc scope) bool {
	w.needs(inc.site, "include in the place of "+map[string]string{"value": "a value", "action": "an action"}[inc.place], "ui/1.1")
	before := w.errors
	if w.count > MaxExpressions {
		return false // reported where it was too much
	}
	if inc.bad != "" {
		w.problem(inc.site.get("include"), -1, append(slices.Clone(path), "include"), 4, SeverityError, inc.bad, inc.fix)
		return false
	}
	w.needsIn(inc.frag.file, inc.frag.root, inc.place+" of a fragment", "ui/1.1")
	w.arguments(inc.site, path, inc.frag, inc.name)
	for _, pn := range sortedKeys(inc.frag.params) {
		want := paramType(inc.frag.params[pn].typ)
		if g := inc.site.get("params").get(pn); g != nil {
			if g.bad != "" {
				w.problem(g, -1, append(slices.Clone(path), "params", pn), 3, SeverityError, g.bad, g.fix)
			} else if src, ok := g.str(); ok {
				w.compileSite(g, append(slices.Clone(path), "params", pn), src, "any", sc, siteOpts{checked: true})
			}
		} else if d := inc.defaults[pn]; d != nil {
			if src, ok := d.str(); ok {
				w.compileSite(d, path, src, want, sc, siteOpts{checked: true})
			}
		}
	}
	return w.errors == before
}

// arguments checks that the include n gives the fragment the parameters that it
// has, those that it needs, and of a type that fits.
func (w *tw) arguments(n *node, path []string, frag *fragFile, name string) {
	given := n.get("params")
	if given != nil && given.kind == mapNode {
		for _, k := range given.keys {
			if strings.HasPrefix(k.raw, "x-") {
				continue
			}
			if _, ok := frag.params[k.raw]; !ok {
				w.keyProblem(given, k.raw, append(slices.Clone(path), "params"), 4, SeverityError,
					fmt.Sprintf("fragment %s has no parameter %s", name, k.raw), orHint(didYouMean(k.raw, sortedKeys(frag.params)), "its parameters are: "+strings.Join(sortedKeys(frag.params), ", ")))
			}
		}
	}
	for _, pn := range sortedKeys(frag.params) {
		decl := frag.params[pn]
		if decl.required && decl.def == "" && given.get(pn) == nil {
			w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("fragment %s needs the parameter %s", name, pn), fmt.Sprintf("add params: {%s: <expression>}", pn))
			continue
		}
		if g := given.get(pn); g != nil {
			if src, ok := g.str(); ok {
				if w.p.cache.compiles >= MaxPluginCompiles && !w.p.cache.cached(src, celenv.PanelScalarCostLimit) {
					continue // reported where the argument is compiled
				}
				if c := w.p.cache.compile(src, celenv.PanelScalarCostLimit); c.err == nil && !typeFits(paramType(decl.typ), c.out) {
					w.problem(g, -1, append(slices.Clone(path), "params", pn), 4, SeverityError,
						fmt.Sprintf("parameter %s of fragment %s is %s, but this expression gives %s", pn, name, decl.typ, typeName(c.out)), typeFixFor(paramType(decl.typ)))
				}
			}
		}
	}
}

// file is the one that n is written in, "" for that of the walk.
func (n *node) file() string {
	if n == nil || n.origin == nil {
		return ""
	}
	return n.origin.frag.file
}

// mergeIncluded says once what is wrong with a fragment, however often it is
// included.
func mergeIncluded(ps []Problem) []Problem {
	type key struct {
		at   Problem
		what string
	}
	first := map[key]int{}
	froms := map[int][]string{}
	out := ps[:0:0]
	for _, p := range ps {
		if p.from == "" {
			out = append(out, p)
			continue
		}
		k := key{p, ""}
		k.at.from = ""
		i, there := first[k]
		if !there {
			i = len(out)
			first[k] = i
			out = append(out, p)
		}
		if !slices.Contains(froms[i], p.from) {
			froms[i] = append(froms[i], p.from)
		}
	}
	for _, i := range slices.Sorted(maps.Keys(froms)) {
		more := ""
		if n := len(froms[i]) - 1; n > 0 {
			more = fmt.Sprintf(", and %d more %s", n, plural(n, "place"))
		}
		out[i].Message += " (included from " + froms[i][0] + more + ")"
	}
	return out
}
