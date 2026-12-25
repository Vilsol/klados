package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/Vilsol/klados/internal/celenv"
)

// The walker visits a template's tree with the schema beside it: for every
// node it knows the definition that describes it, so it finds expressions by
// the schema's markers (x-cel, x-text, x-words, x-promql, x-cel-if), and the
// scope each one has from the definitions around it.

// prop is the schema of one key of a map and the definition declaring it.
type prop struct {
	schema map[string]any
	owner  string
}

// collect gathers the property schemas that apply to the keys of inst,
// most specific last: a base ($ref) first, then the definition's own
// properties, then those of the branches inst selects (dependentSchemas,
// if/then/else, oneOf).
func (s *schemas) collect(m map[string]any, inst *node, owner string, out map[string]prop, depth int) {
	if m == nil || depth > 16 {
		return
	}
	if ref, ok := m["$ref"].(string); ok {
		target := strings.TrimPrefix(ref, "#")
		o := defOf(target)
		if o == "" {
			o = owner
		}
		s.collect(s.at(target), inst, o, out, depth+1)
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for _, k := range inst.keys {
			if v, ok := props[k.raw].(map[string]any); ok {
				out[k.raw] = prop{v, owner}
			}
		}
	}
	if pp, ok := m["patternProperties"].(map[string]any); ok {
		for pat, v := range pp {
			vm, ok := v.(map[string]any)
			if !ok || pat == "^x-" {
				continue
			}
			for _, k := range inst.keys {
				if _, set := out[k.raw]; !set && !strings.HasPrefix(k.raw, "x-") {
					out[k.raw] = prop{vm, owner}
				}
			}
		}
	}
	if ds, ok := m["dependentSchemas"].(map[string]any); ok {
		for _, k := range inst.keys {
			if d, ok := ds[k.raw].(map[string]any); ok {
				s.collect(d, inst, owner, out, depth+1)
			}
		}
	}
	if all, ok := m["allOf"].([]any); ok {
		for _, a := range all {
			if am, ok := a.(map[string]any); ok {
				s.collect(am, inst, owner, out, depth+1)
			}
		}
	}
	if cond, ok := m["if"].(map[string]any); ok {
		if s.matches(cond, inst) {
			if t, ok := m["then"].(map[string]any); ok {
				s.collect(t, inst, owner, out, depth+1)
			}
		} else if e, ok := m["else"].(map[string]any); ok {
			s.collect(e, inst, owner, out, depth+1)
		}
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if branches, ok := m[key].([]any); ok {
			for _, b := range branches {
				if bm, ok := b.(map[string]any); ok && s.matches(bm, inst) {
					s.collect(bm, inst, owner, out, depth+1)
					break
				}
			}
		}
	}
}

// matches is a shallow test of whether inst fits a schema: its type, the
// keys it requires and the constants of its properties.
func (s *schemas) matches(m map[string]any, inst *node) bool {
	for i := 0; i < 8; i++ {
		ref, ok := m["$ref"].(string)
		if !ok || hasOwn(m) {
			break
		}
		next := s.at(strings.TrimPrefix(ref, "#"))
		if next == nil {
			break
		}
		m = next
	}
	if t, ok := m["type"]; ok && !typeMatches(t, gotType(inst)) {
		return false
	}
	if c, ok := m["const"]; ok {
		if inst == nil || inst.kind != scalarNode || fmt.Sprint(inst.value) != fmt.Sprint(c) {
			return false
		}
	}
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			if !inst.has(r.(string)) {
				return false
			}
		}
	}
	if props, ok := m["properties"].(map[string]any); ok && inst != nil && inst.kind == mapNode {
		for k, v := range props {
			vm, ok := v.(map[string]any)
			if !ok {
				continue
			}
			if _, hasConst := vm["const"]; !hasConst {
				continue
			}
			if c := inst.get(k); c != nil && !s.matches(vm, c) {
				return false
			}
		}
	}
	if m["not"] != nil {
		if nm, ok := m["not"].(map[string]any); ok && s.matches(nm, inst) {
			return false
		}
	}
	return true
}

func typeMatches(t any, got string) bool {
	switch tt := t.(type) {
	case string:
		return tt == got || tt == "integer" && got == "number" || tt == "number" && got == "number"
	case []any:
		for _, x := range tt {
			if typeMatches(x, got) {
				return true
			}
		}
	}
	return false
}

// resolveFor follows the schema of a value to the definition that describes
// n: pure $refs, and the oneOf or anyOf branch n fits.
func (s *schemas) resolveFor(m map[string]any, def string, n *node) (map[string]any, string) {
	for i := 0; m != nil && i < 16; i++ {
		if ref, ok := m["$ref"].(string); ok && !hasOwn(m) {
			target := strings.TrimPrefix(ref, "#")
			if d := defOf(target); d != "" {
				def = d
			}
			m = s.at(target)
			continue
		}
		picked := false
		for _, key := range []string{"oneOf", "anyOf"} {
			branches, ok := m[key].([]any)
			if !ok || m["properties"] != nil {
				continue
			}
			for _, b := range branches {
				if bm, ok := b.(map[string]any); ok && s.matches(bm, n) {
					m, picked = bm, true
					break
				}
			}
			if picked {
				break
			}
		}
		if !picked {
			return m, def
		}
	}
	return m, def
}

// visit walks node n described by schema m (in definition def) at path.
func (w *tw) visit(n *node, m map[string]any, def string, path []string, sc scope, owner, key string) {
	if n == nil || w.tooMany(n, path) || !w.included(n, path, sc) {
		return
	}
	m, def = w.s.resolveFor(m, def, n)
	if m == nil {
		return
	}
	switch n.kind {
	case scalarNode:
		w.scalar(n, m, path, sc, owner, key)
	case seqNode:
		items, _ := m["items"].(map[string]any)
		for i, it := range n.items {
			w.visit(it, items, def, append(path, strconv.Itoa(i)), sc, owner, key)
		}
	case mapNode:
		w.mapNode(n, m, def, path, sc, owner, key)
	}
}

// tooMany counts a node of the expanded template; true once there are more
// than MaxTemplateNodes, which is reported the first time.
func (w *tw) tooMany(n *node, path []string) bool {
	w.nodes++
	if w.nodes == MaxTemplateNodes+1 {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("the template has more than %d elements (fragments included)", MaxTemplateNodes), "split it into several templates")
	}
	return w.nodes > MaxTemplateNodes
}

func (w *tw) mapNode(n *node, m map[string]any, def string, path []string, sc scope, parentOwner, underKey string) {
	props := map[string]prop{}
	w.s.collect(m, n, def, props, 0)
	elem := def
	if def == "Block" || def == "ValueObject" || def == "Action" || def == "DataSource" {
		elem = elementOf(def, n)
	}
	writes := n
	if len(n.incs) > 0 && len(n.vals) > 0 {
		writes = n.vals[0]
	}
	w.since(writes, w.s.defs[elem], underKey)
	sc = w.check(elem, n, path, sc, parentOwner, underKey)
	// A block's let binds names for its other keys; its when guards them.
	inner := sc
	if lp, ok := props["let"]; ok && n.get("let") != nil && n.get("let").kind == mapNode && lp.owner != "TableSpec" {
		inner = inner.withLets(keysOf(n.get("let")))
	}
	if wp, ok := props["when"]; ok && n.has("when") && wp.owner != "" {
		inner = inner.withGuard(w.ptr(append(path, "when")))
	}
	for i, k := range n.keys {
		if strings.HasPrefix(k.raw, "x-") {
			continue
		}
		p, ok := props[k.raw]
		if !ok {
			continue
		}
		w.since(k, p.schema, k.raw)
		child := n.vals[i]
		cpath := append(slices.Clone(path), k.raw)
		base := inner
		if k.raw == "when" || k.raw == "let" {
			base = sc
		}
		csc, skip := w.childScope(p.owner, k.raw, n, base, cpath)
		if skip {
			continue
		}
		csc.secrets = csc.secrets || readsSecrets[k.raw]
		if isLetSchema(p.schema) {
			w.letMap(child, cpath, csc)
			continue
		}
		w.visit(child, p.schema, p.owner, cpath, csc, p.owner, k.raw)
	}
	if inner.column != "" {
		w.derivedCells(elem, n, path, inner)
	}
	if elem == "View" {
		w.compared(n, path)
	}
}

// since notes the use in n of an element or a field, called name when it has no name
// of its own, that came after the vocabulary its file is written for.
func (w *tw) since(n *node, m map[string]any, name string) {
	since, ok := m["x-since"].(string)
	if !ok {
		return
	}
	if elem, ok := m["x-element"].(string); ok {
		name = elem
	}
	w.needs(n, name, "ui/"+since)
}

func (w *tw) needs(n *node, name, version string) {
	if n != nil && n.origin != nil {
		w.needsIn(n.origin.frag.file, n.origin.frag.root, name, version)
		return
	}
	w.needsIn(w.file, w.root, name, version)
}

func (w *tw) needsIn(file string, root *node, name, version string) {
	said, _ := root.get("schema").str()
	_, has, ok := parseVersion(said)
	_, minor, _ := parseVersion(version)
	if !ok || minor <= has {
		return
	}
	l := w.later[file]
	if l == nil {
		l = &later{schema: root.get("schema"), said: said}
		w.later[file] = l
	}
	l.minor = max(l.minor, minor)
	if !slices.Contains(l.names, name) {
		l.names = append(l.names, name)
	}
}

// later is what a file uses of a vocabulary after its own. A klados with the
// vocabulary it names knows none of it, and could not say so (9.2).
type later struct {
	schema *node
	said   string
	names  []string
	minor  int
}

func (l *later) problem(file string) Problem {
	return Problem{File: file, Line: l.schema.line, Column: l.schema.col, Path: "/schema", Severity: SeverityError, Pass: 2,
		Message: fmt.Sprintf("%s needs klados vocabulary 1.%d (%s), but says %s", file, l.minor, strings.Join(l.names, ", "), l.said),
		Fix:     fmt.Sprintf("write schema: ui/1.%d, so that an older klados can say what it lacks", l.minor)}
}

// derivedCells adds, beside the cells of a column's value, one
// that is a function of them, as if the template had written it: a badge's
// default tone (4.3.2), and what a quantity, a meter, a duration or a part of
// a whole sorts by, whose own cells may be text ("250m", "90m"). The engine
// computes the cells, and the renderers have no table of words and parse no
// quantities.
func (w *tw) derivedCells(elem string, n *node, path []string, sc scope) {
	expr := func(keys ...string) string {
		if e := w.tmpl.Exprs[w.ptr(append(slices.Clone(path), keys...))]; e != nil {
			return e.Source
		}
		return ""
	}
	cell := func(n *node, as, src string) {
		if w.p.cache.compile(src, celenv.CellCostLimit).err == nil {
			w.compileSite(n, append(slices.Clone(path), as), src, "any", sc, siteOpts{})
		}
	}
	if b := expr("badge"); elem == "ValueBadge" && b != "" && !n.has("tone") {
		cell(n.get("badge"), "tone", "toneOf("+b+")")
	}
	if w.root.at(path[:len(path)-1]).has("sortBy") {
		return
	}
	switch elem {
	case "ValueQuantity":
		if q := expr("quantity"); q != "" {
			cell(n.get("quantity"), "sort", "cores("+q+")")
		}
	case "ValueDuration":
		if d := expr("duration"); d != "" {
			cell(n.get("duration"), "sort", "seconds("+d+")")
		}
	case "ValueProgress":
		if v, m := expr("value"), expr("max"); v != "" && m != "" {
			cell(n.get("value"), "sort", "ratio("+v+", "+m+")")
		}
	case "ValueMeter":
		v, m, from := expr("meter", "value"), expr("meter", "max"), expr("meter", "min")
		switch {
		case v == "" || m == "":
		case from == "":
			cell(n.get("meter").get("value"), "sort", "ratio("+v+", "+m+")")
		default:
			cell(n.get("meter").get("value"), "sort", "ratio(cores("+v+") - cores("+from+"), cores("+m+") - cores("+from+"))")
		}
	}
}

func isLetSchema(m map[string]any) bool {
	ref, _ := m["$ref"].(string)
	return ref == "#/$defs/Let"
}

// letMap compiles a let map in order: each name may read the names written
// before it.
func (w *tw) letMap(n *node, path []string, sc scope) {
	if n == nil || n.kind != mapNode {
		return
	}
	before := len(sc.lets)
	names := sc.withLets(keysOf(n)).lets
	for i, k := range n.keys {
		if strings.HasPrefix(k.raw, "x-") {
			continue
		}
		v := n.vals[i]
		if s, ok := v.str(); ok {
			w.compileSite(v, append(slices.Clone(path), k.raw), s, "any", sc, siteOpts{})
		}
		before++
		sc.lets = names[:before:before]
	}
}

func keysOf(n *node) []string {
	var out []string
	for _, k := range n.keys {
		if !strings.HasPrefix(k.raw, "x-") {
			out = append(out, k.raw)
		}
	}
	return out
}

// elementOf names the element definition of a union node: Block with a
// table key is BlockTable.
var (
	elementPrefix = map[string]string{"Block": "Block", "ValueObject": "Value", "Action": "Action", "DataSource": "Data"}
	elementKeys   = map[string][]string{
		"Block":       {"include", "text", "markdown", "callout", "emptyState", "fields", "stats", "code", "source", "diff", "section", "group", "tabs", "conditions", "columns", "grid", "card", "repeat", "table", "list", "tree", "timeline", "steps", "events", "logs", "chart", "terminal", "graph", "picture", "related", "metadata", "overview", "yaml", "form", "actions"},
		"ValueObject": {"link", "badge", "time", "duration", "since", "until", "number", "quantity", "bool", "progress", "value", "timeRange", "meter", "ref", "chips", "labels", "icon", "image", "secret", "sparkline", "text"},
		"Action":      {"open", "navigate", "copy", "external", "download", "refresh", "dialog", "openPanel", "command", "patch", "apply", "delete", "saveSettings"},
		"DataSource":  {"fn", "lookup", "lookupAll", "metric", "const"},
	}
)

func elementOf(def string, n *node) string {
	prefix := elementPrefix[def]
	for _, k := range elementKeys[def] {
		if n.has(k) {
			switch {
			case def == "Block" && k == "include":
				return "Include"
			case def == "Block" && k == "source":
				return "BlockCode"
			case def == "ValueObject" && (k == "since" || k == "until"):
				return "ValueDuration"
			case def == "ValueObject" && (k == "value" || k == "timeRange"):
				return "ValueProgress"
			case def == "DataSource" && k == "lookupAll":
				return "DataLookupAll"
			}
			return prefix + strings.ToUpper(k[:1]) + k[1:]
		}
	}
	return def
}

type siteOpts struct {
	list, paged bool
	// offset of the expression inside the node's text (${} parts).
	offset int
	text   bool
	words  []string
	// checked: what an include gives a parameter, which is evaluated in the places
	// where the fragment has it.
	checked bool
}

var (
	// gvrConstant is $defs/Gvr: whoever writes one out means the kind.
	gvrConstant = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.v[0-9]+((alpha|beta)[0-9]+)?\.[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	// gvrLike is what a mistyped one may look like.
	gvrLike = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
)

// scalar handles a string the schema marks as an expression or as text.
func (w *tw) scalar(n *node, m map[string]any, path []string, sc scope, owner, key string) {
	s, ok := n.str()
	if !ok {
		return
	}
	if w.isBad(path) {
		return
	}
	if n.bad != "" {
		w.problem(n, -1, path, 3, SeverityError, n.bad, n.fix)
		return
	}
	opts := siteOpts{list: listSite(owner, key)}
	if opts.list && owner == "TableSpec" && key == "rows" {
		opts.paged = w.root.at(path[:len(path)-1]).get("paged").boolean()
	}
	if _, ok := m["x-cel-if"]; ok {
		// markdown is prose unless expr: true sits next to it.
		if parent := w.root.at(path[:len(path)-1]); parent != nil && parent.get("expr").boolean() {
			w.compileSite(n, path, s, "string", sc, opts)
			return
		}
		w.text(n, path, s, sc)
		return
	}
	if typ, ok := m["x-cel"].(string); ok {
		if m["x-gvr"] == true {
			if gvrConstant.MatchString(s) {
				return
			}
			if root, _, _ := strings.Cut(s, "."); gvrLike.MatchString(s) && !sc.isItem(root) && !slices.Contains(reservedNames, root) && !slices.Contains([]string{"metadata", "spec", "status"}, root) {
				w.problem(n, 0, path, 3, SeverityWarning, fmt.Sprintf("%s is not a GVR, so it is compiled as an expression that reads the field %s", quoteWord(s), root), "write a GVR as apps.v1.deployments, or core.v1.pods for the core group")
			}
		}
		if words, ok := m["x-words"].([]any); ok {
			var ws []string
			for _, x := range words {
				ws = append(ws, x.(string))
			}
			if slices.Contains(ws, s) {
				w.tmpl.Words[w.ptr(path)] = s
				return
			}
			opts.words = ws
		}
		if since, ok := m["x-cel-since"].(string); ok {
			w.needs(n, key+" as an expression", "ui/"+since)
		}
		w.compileSite(n, path, s, typ, sc, opts)
		return
	}
	if m["x-promql"] == true {
		w.promQL(n, path, s, sc)
		return
	}
	if m["x-text"] == true {
		w.text(n, path, s, sc)
	}
}

// listSite marks the places whose expression builds a list (section 5.6).
func listSite(owner, key string) bool {
	switch {
	case owner == "BlockRepeat" && key == "repeat",
		owner == "TableSpec" && key == "rows",
		owner == "ValueChips" && key == "chips",
		strings.HasPrefix(owner, "Input") && key == "options",
		owner == "TreeSpec" && (key == "roots" || key == "children"),
		owner == "GraphSpec" && (key == "nodes" || key == "edges"),
		owner == "ReferencesSource" && key == "follow",
		owner == "TimelineSpec" && key == "items",
		owner == "BlockSteps" && key == "steps",
		owner == "ListSpec" && key == "items",
		owner == "ChartSeries" && key == "data",
		owner == "SparklineSource" && key == "series",
		owner == "BlockConditions" && key == "conditions":
		return true
	}
	return false
}

func (w *tw) text(n *node, path []string, s string, sc scope) {
	if key, ok := strings.CutPrefix(s, "$t:"); ok {
		if !reMessageKey.MatchString(key) {
			w.problem(n, -1, path, 3, SeverityError, quoteWord(key)+" is no key of a message", "write $t: and a key of strings/en.json, and nothing else; in a longer text ${t('key')}")
			return
		}
		if e := w.compileSite(n, path, "t('"+key+"', null)", "string", sc, siteOpts{text: true}); e != nil {
			w.tmpl.Texts[w.ptr(path)] = &Text{Parts: []TextPart{{Expr: e}}}
		}
		return
	}
	if !strings.Contains(s, "${") {
		return
	}
	segs := w.split(n, path, s)
	if segs == nil {
		return
	}
	if sc.column != "" {
		w.problem(n, -1, path, 3, SeverityWarning, sc.column+" does not compute text with ${…} inside a value", "write plain text, or compute the whole text in the value's expression")
	}
	if t := w.parts(n, path, segs, nil, sc); t != nil {
		w.tmpl.Texts[w.ptr(path)] = t
	}
}

func (w *tw) promQL(n *node, path []string, s string, sc scope) {
	segs := w.split(n, path, s)
	places, bad, why, fix := promQLPlaces(segs)
	if bad >= 0 {
		w.problem(n, segs[bad].offset-len("${"), path, 3, SeverityError, why, fix)
		return
	}
	if t := w.parts(n, path, segs, places, sc); t != nil {
		line, col := w.pos(n, 0)
		w.tmpl.Queries[w.ptr(path)] = &PromQL{Text: *t, places: places, source: s, file: orText(n.file(), w.file), line: line, col: col}
	}
}

func (w *tw) split(n *node, path []string, s string) []textSegment {
	segs, bad, err := splitText(s)
	if err != nil {
		w.problem(n, bad, path, 3, SeverityError, err.Error(), "close it with }, or write $${ for a literal ${")
		return nil
	}
	return segs
}

// parts compiles the expressions of a text, or of a query with their places; nil
// if one has a problem.
func (w *tw) parts(n *node, path []string, segs []textSegment, places []place, sc scope) *Text {
	t := &Text{}
	ok, i := true, 0
	for _, seg := range segs {
		if !seg.isExpr {
			t.Parts = append(t.Parts, TextPart{Literal: seg.literal})
			continue
		}
		want := "any"
		if places != nil && places[i] == numberPlace {
			want = "number"
		}
		i++
		e := w.compileSite(n, path, seg.expr, want, sc, siteOpts{offset: seg.offset, text: true})
		if e == nil {
			ok = false
			continue
		}
		t.Parts = append(t.Parts, TextPart{Expr: e})
	}
	if !ok {
		return nil
	}
	return t
}

// compileSite compiles one expression in its scope and records it.
func (w *tw) compileSite(n *node, path []string, src, want string, sc scope, o siteOpts) *Expr {
	if strings.TrimSpace(src) == "" {
		w.problem(n, -1, path, 3, SeverityError, "the expression is empty", "write an expression, or remove the key")
		return nil
	}
	w.count++
	if w.count > MaxExpressions {
		if w.count == MaxExpressions+1 {
			w.problem(n, -1, path, 3, SeverityError, fmt.Sprintf("the template has more than %d expressions (fragments included)", MaxExpressions), "split it into several templates")
		}
		return nil
	}
	limit := uint64(celenv.PanelScalarCostLimit)
	switch {
	case o.paged, path[len(path)-1] == "rule":
		limit = celenv.PagedRowsCostLimit
	case o.list, sc.filter:
		// A filter walks lists of the object. What all objects cost is bounded
		// apart (Sift).
		limit = celenv.ListCostLimit
	case sc.cell:
		limit = celenv.CellCostLimit
	case len(path) == 2 && path[0] == nLet && w.prefix == "":
		limit = celenv.ListCostLimit
	}
	if w.p.cache.compiles >= MaxPluginCompiles && !w.p.cache.cached(src, limit) {
		if !w.overCompiles {
			w.overCompiles = true
			w.problem(n, -1, path, 3, SeverityError, fmt.Sprintf("the plugin's templates hold more than %d distinct expressions", MaxPluginCompiles), "remove templates, or share expressions through fragments and let")
		}
		return nil
	}
	c := w.p.cache.compile(src, limit)
	if c.err != nil {
		off := c.err.offset
		if off >= 0 {
			off += o.offset
		} else if o.offset > 0 {
			off = o.offset
		}
		fix := c.err.fix
		w.problem(n, off, path, 3, SeverityError, c.err.msg, fix)
		return nil
	}
	if o.words != nil && singleIdent(src) {
		msg := fmt.Sprintf("%s is not one of the words %s takes (%s), so it is compiled as an expression that reads the field %s", quoteWord(src), path[len(path)-1], strings.Join(o.words, ", "), src)
		fix := didYouMean(src, o.words)
		if fix == "" {
			fix = "write one of the words, or quote a CEL string: \"'" + src + "'\""
		}
		w.problem(n, o.offset, path, 3, SeverityWarning, msg, fix)
	}
	good := true
	for _, name := range c.free {
		if ok, msg, fix := sc.binds(name, w.p.ownKey); !ok {
			w.problem(n, offsetPlus(identOffset(src, name), o.offset), path, 3, SeverityError, msg, fix)
			good = false
		}
	}
	if !good {
		return nil
	}
	rd, ok := w.chains(n, path, src, c, sc, o)
	if !ok {
		return nil
	}
	if !typeFits(want, c.out) {
		w.problem(n, offsetPlus(0, o.offset), path, 3, SeverityError, fmt.Sprintf("needs %s, but this expression gives %s", typeArticle[want], typeWithArticle(c.out)), typeFixFor(want))
		return nil
	}
	if c.cost > limit && !o.checked {
		advice := "filter or cap the lists it walks (.filter first), or move the work into let"
		if sc.cell {
			advice = "it is computed for each object of the kind, so show less of it there, and the whole of it in a tab"
		} else if len(path) > 0 && path[0] == nLet {
			advice = "filter or cap the lists it walks (.filter first), look things up by key (let.byName[?key], after a groupBy) and not with in or exists, or do it where one item is drawn: a let of the block in a repeat, or of the table"
		}
		w.problem(n, offsetPlus(0, o.offset), path, 3, SeverityWarning, fmt.Sprintf("its worst case may cost %d, over the limit of %d for this place, with 100-item lists; at run time it fails when it really does", c.cost, limit), advice)
	}
	cell := sc.cell
	if sc.object && !sc.cell && !o.list {
		cell = true
		for _, r := range c.free {
			if slices.Contains(reservedNames, r) && r != nSelf && r != nPlugins {
				cell = false
			}
		}
	}
	if len(path) > 1 && path[len(path)-2] == nLet {
		if w.optional == nil {
			w.optional = map[string]bool{}
		}
		w.optional[path[len(path)-1]] = c.out.TypeName() == "optional_type"
	}
	if slices.Contains(c.free, nStrings) {
		w.needs(n, "t()", "ui/1.1")
		w.messageKeys(n, path, src, celenv.MessageKeys(c.parsed.Ast), o.offset)
	}
	if slices.Contains(c.free, nTime) {
		w.needs(n, "time()", "ui/1.1")
	}
	if strings.Contains(src, "refOf(") && namesGroup(c.parsed.Ast) {
		w.needs(n, "refOf() with a group", "ui/1.1")
	}
	if o.checked {
		return nil
	}
	line, col := w.pos(n, offsetPlus(0, o.offset))
	e := &Expr{Source: src, Type: want, Line: line, Col: col, File: orText(n.file(), w.file), Program: c.prg, CostLimit: limit, Reads: c.free, Cell: cell, Invocation: sc.invocation, Guards: sc.guards,
		Data: rd[nData], Sources: rd[nSources], Failed: rd[nFailed], Lets: rd[nLet], Views: rd[nViews], Tallies: rd[nTallies], Host: rd[nHost],
		Inputs: rd[nInput], Secret: slices.ContainsFunc(rd[nInput], sc.secret), Blind: !sc.secrets}
	key := w.ptr(path)
	e.Target, e.Among = w.targets[key], w.among[key]
	if o.text {
		key = fmt.Sprintf("%s#%d", key, o.offset)
	}
	w.tmpl.Exprs[key] = e
	if readsHostNow(c.parsed.Ast) {
		w.readsNow = true
	}
	return e
}

func offsetPlus(off, base int) int {
	if off < 0 {
		if base > 0 {
			return base
		}
		return -1
	}
	return off + base
}

// chains checks every name.field chain an expression reads against what the
// template declares: let and data names, views and their fields, input ids,
// fragment params, host fields, and plugins.<own>.
//
// It also returns, for data, let, views and input, the names the expression reads
// ("" for a name chosen at run time), and for host the fields (Expr.Host).
func (w *tw) chains(n *node, path []string, src string, c *compiled, sc scope, o siteOpts) (map[string][]string, bool) {
	ok := true
	free := c.free
	reads := map[string][]string{}
	report := func(name, msg, fix string) {
		w.problem(n, offsetPlus(identOffset(src, name), o.offset), path, 3, SeverityError, msg, fix)
		ok = false
	}
	for _, name := range pastLets(c.parsed.Ast) {
		if w.optional[name] {
			report(nLet, fmt.Sprintf("let.%s is an optional, in which .? finds no fields", name), "end the let with .orValue({})")
		}
	}
	identChains(c.parsed.Ast, func(chain []string, _ int64, _ bool) {
		if chain[0] == LetVariable {
			chain[0] = nLet
		}
		root := chain[0]
		if !slices.Contains(free, root) || sc.isItem(root) {
			return
		}
		next := ""
		if len(chain) > 1 {
			next = chain[1]
		}
		if (root == nData || root == nSources || root == nLet || root == nViews || root == nInput) && !slices.Contains(reads[root], next) {
			reads[root] = append(reads[root], next)
		}
		if root == nHost {
			field := next
			if len(chain) > 2 && next != "" && chain[2] != "" {
				field += "." + chain[2]
			}
			if !slices.Contains(reads[nHost], field) {
				reads[nHost] = append(reads[nHost], field)
			}
		}
		switch root {
		case nSelf, nRow:
			if next == nPlugins && (root == nSelf || sc.rowObject) {
				report(root, root+" holds the object's own fields, no plugin output", "write plugins."+w.p.ownKey+".<field>")
			}
		case nPlugins:
			if next != w.p.ownKey {
				if next == "" {
					report(root, "a template reads only its own plugin's output, as plugins."+w.p.ownKey, "write plugins."+w.p.ownKey+".<field>")
				} else {
					report(root, fmt.Sprintf("plugins.%s is not this plugin's output; a template reads only plugins.%s", next, w.p.ownKey), "write plugins."+w.p.ownKey+".<field>")
				}
			}
		case nLet:
			if next != "" && !slices.Contains(sc.lets, next) {
				report(root, fmt.Sprintf("let.%s is not declared here", next), orHint(didYouMean(next, sc.lets), "declare it in a let of the template or an enclosing block"))
			}
		case nData, nSources:
			if next != "" && w.data[next] == nil {
				report(root, fmt.Sprintf("%s.%s is not a data source of this template", root, next), orHint(didYouMean(next, sortedKeys(w.data)), "declare it under data:"))
			} else if root == nSources && len(chain) > 2 && chain[2] != "" && !slices.Contains(sourceFields, chain[2]) {
				report(root, fmt.Sprintf("sources.%s.%s is not a field of a source", next, chain[2]), orHint(didYouMean(chain[2], sourceFields), "a source has state, failed, complete and problem"))
			} else if root == nSources && len(chain) > 2 && chain[2] == "failed" && next != "" {
				w.needs(n, "sources.<name>.failed", "ui/1.1")
				if !slices.Contains(reads[nFailed], next) {
					reads[nFailed] = append(reads[nFailed], next)
				}
			}
		case nViews:
			if next != "" && w.views[next] == "" {
				report(root, fmt.Sprintf("views.%s is not a view of this template", next), orHint(didYouMean(next, sortedKeys(w.views)), "declare it under views:"))
				return
			}
			part := func(i int) string {
				if len(chain) > i {
					return chain[i]
				}
				return ""
			}
			switch field, name := part(2), part(3); field {
			case "count", "state":
			case "", "facets", "sums", "missing":
				if name != "" && next != "" {
					var have []string
					for _, t := range w.tallies[next] {
						if kind, n, _ := strings.Cut(t, "."); field == kind || field == "missing" {
							have = append(have, n)
						}
					}
					if !slices.Contains(have, name) {
						what, where := strings.TrimSuffix(field, "s"), field
						if field == "missing" {
							what, where = "facet or sum", "facets or sums"
						}
						report(root, fmt.Sprintf("view %s has no %s %s", next, what, name), orHint(didYouMean(name, have), "declare it in the view's "+where))
						return
					}
				}
				if field == "missing" {
					field = ""
				}
				if t := next + "." + field + "." + name; !slices.Contains(reads[nTallies], t) {
					reads[nTallies] = append(reads[nTallies], t)
				}
			default:
				report(root, fmt.Sprintf("views.%s.%s is not a field of a view", next, field), orHint(didYouMean(field, []string{"count", "facets", "sums", "missing", "state"}), "a view gives count, facets, sums, missing and state"))
			}
		case nInput:
			if _, known := sc.inputs[next]; next != "" && !known {
				report(root, fmt.Sprintf("input.%s is not an input of this form", next), orHint(didYouMean(next, sortedKeys(sc.inputs)), "the form's inputs are: "+strings.Join(sortedKeys(sc.inputs), ", ")))
			}
		case nParams:
			if sc.fragParams != nil && next != "" {
				if _, ok := sc.fragParams[next]; !ok {
					report(root, fmt.Sprintf("params.%s is not a parameter of this fragment", next), orHint(didYouMean(next, sortedKeys(sc.fragParams)), "declare it under params:"))
				}
			}
		case nHost:
			if next == "" {
				return
			}
			subs, known := hostFields[next]
			switch {
			case !known:
				report(root, fmt.Sprintf("host.%s is not a host field", next), orHint(didYouMean(next, sortedKeys(hostFields)), "host has: "+strings.Join(sortedKeys(hostFields), ", ")))
			case w.slot == "settings" && (next == "cluster" || next == "namespaces"):
				report(root, "host."+next+" is not bound in a settings template: it shows no cluster", "read host.settings")
			case next == "gvr" && w.slot != "listBanner" && w.slot != "createForm":
				report(root, "host.gvr is bound only in listBanner and createForm templates", "this template's kind is "+w.gvr)
			case next == "now" && !w.tick && !sc.invocation:
				report(root, "host.now is read, but the template declares no tick, so the value would never change", "add tick: 1m (at least 5s), or let the renderer keep time with time (format: relative), duration (since) or progress.timeRange")
			case len(chain) > 2 && subs != nil && chain[2] != "" && !slices.Contains(subs, chain[2]):
				report(root, fmt.Sprintf("host.%s.%s is not a host field", next, chain[2]), orHint(didYouMean(chain[2], subs), "host."+next+" has: "+strings.Join(subs, ", ")))
			}
		}
	})
	for _, names := range reads {
		slices.Sort(names)
	}
	return reads, ok
}

func orHint(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// identOffset finds the byte offset of the first use of identifier name in
// src outside string literals, or -1.
func identOffset(src, name string) int {
	for i := 0; i < len(src); i++ {
		if end := celenv.SkipText(src, i); end > i {
			i = end - 1
			continue
		}
		if strings.HasPrefix(src[i:], name) {
			before := i == 0 || !isIdentByte(src[i-1]) && src[i-1] != '.'
			end := i + len(name)
			after := end >= len(src) || !isIdentByte(src[end])
			if before && after {
				return i
			}
		}
	}
	return -1
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// blockPos is pos inside a literal block scalar (|), whose lines stand below
// n as they are.
func blockPos(lines []string, n *node, off int) (int, int) {
	if off > len(n.raw) {
		return n.line, n.col
	}
	before := n.raw[:off]
	k := strings.Count(before, "\n")
	col := off - (strings.LastIndexByte(before, '\n') + 1)
	text, _, _ := strings.Cut(n.raw[off-col:], "\n")
	if n.line+k >= len(lines) {
		return n.line, n.col
	}
	line := strings.TrimSuffix(lines[n.line+k], "\r")
	indent := len(line) - len(text)
	if indent < 0 || line[indent:] != text || strings.TrimLeft(line[:indent], " ") != "" {
		return n.line, n.col
	}
	return n.line + k + 1, indent + utf8.RuneCountInString(text[:col]) + 1
}

// pos maps a byte offset inside a scalar to its line and column in the file.
// The offset is exact for literal block scalars, and for single-line plain
// and quoted scalars written without escapes; otherwise the scalar's start
// is given.
func (w *tw) pos(n *node, off int) (int, int) {
	if off < 0 || n.line < 1 {
		return n.line, n.col
	}
	lines := w.lines()
	if n.origin != nil {
		lines = n.origin.frag.lines()
	}
	off = n.written(off)
	if n.style&yaml.LiteralStyle != 0 {
		return blockPos(lines, n, off)
	}
	if n.line > len(lines) || strings.ContainsRune(n.raw, '\n') {
		return n.line, n.col
	}
	line := lines[n.line-1]
	start := byteCol(line, n.col)
	if start < 0 {
		return n.line, n.col
	}
	shift := 0
	if n.style != 0 && start < len(line) && (line[start] == '\'' || line[start] == '"') {
		start++
		shift = 1
	}
	if !strings.HasPrefix(line[start:], n.raw) || off > len(n.raw) {
		return n.line, n.col
	}
	return n.line, n.col + shift + utf8.RuneCountInString(n.raw[:off])
}

func byteCol(line string, col int) int {
	c := 1
	for i := range line {
		if c == col {
			return i
		}
		c++
	}
	if c == col {
		return len(line)
	}
	return -1
}

func (f *fragFile) lines() []string {
	if f.lineCache == nil {
		f.lineCache = strings.Split(string(f.src), "\n")
	}
	return f.lineCache
}

func (w *tw) lines() []string {
	if w.lineCache == nil {
		w.lineCache = strings.Split(string(w.src), "\n")
	}
	return w.lineCache
}
