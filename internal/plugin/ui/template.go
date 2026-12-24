package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/celenv"
)

// tstate is what one template's walk shares across its file and the
// fragments it includes.
type tstate struct {
	p *pluginLoad
	s *schemas

	slot, gvr, id string
	tick          bool
	readsNow      bool
	// count and nodes count the expressions and the nodes, fragments
	// included.
	count, nodes int
	data         map[string]*node
	views        map[string]string
	// tallies are the facets and sums of each view ("facets.ready").
	tallies map[string][]string
	dialogs map[string]bool
	// later is what each file uses that came after the vocabulary it names.
	later    map[string]*later
	tmpl     *Template
	problems []Problem
	seen     map[string]bool
	errors   int
	// overCompiles: the plugin's compile limit refused an expression of
	// this template (reported once).
	overCompiles bool
	// targets are the kinds checked for the expressions at these pointers.
	targets map[string]string
	// schemaBad holds the places pass 2 refused, by file and pointer: pass 3
	// does not compile them again.
	schemaBad map[string]bool
}

// tw walks one file (a template, or a fragment expanded into it).
type tw struct {
	*tstate
	file      string
	src       []byte
	root      *node
	lineCache []string
	// optional has the let names whose value may be none.
	optional map[string]bool
	// prefix is the pointer under which a fragment's expressions are kept:
	// <include site>/@<fragment>.
	prefix   string
	includes []string
	// includedFrom names the include site for messages inside a fragment.
	includedFrom string
}

func (w *tw) ptr(path []string) string {
	if len(path) == 0 {
		if w.prefix != "" {
			return w.prefix
		}
		return "/"
	}
	return w.prefix + pointer(path)
}

func (w *tw) isBad(path []string) bool { return w.schemaBad[w.file+"\x00"+pointer(path)] }

// problem records a problem at node n (offset off inside its text, or -1).
func (w *tw) problem(n *node, off int, path []string, pass int, sev Severity, msg, fix string) {
	line, col := 0, 0
	if n != nil {
		line, col = w.pos(n, off)
	}
	if w.includedFrom != "" {
		msg += " (included from " + w.includedFrom + ")"
	}
	p := Problem{File: w.file, Line: line, Column: col, Path: pointer(path), Message: msg, Fix: fix, Severity: sev, Pass: pass}
	k := p.String()
	if w.seen[k] {
		return
	}
	w.seen[k] = true
	w.problems = append(w.problems, p)
	if sev == SeverityError {
		w.errors++
	}
}

// keyProblem records a problem about a key of map node m.
func (w *tw) keyProblem(m *node, key string, path []string, pass int, sev Severity, msg, fix string) {
	n := m.keyNode(key)
	if n == nil {
		n = m
	}
	w.problem(n, -1, append(slices.Clone(path), key), pass, sev, msg, fix)
}

// panelScope is the scope of a template's blocks, values and actions.
func (w *tw) panelScope(root *node) scope {
	sc := scope{where: describeSlot(w.slot), object: objectSlots[w.slot], gvr: w.gvr, host: true, data: true, views: true, params: w.slot == "page"}
	if w.slot == "command" && root.get("target") != nil {
		sc.object = true
		sc.where = "a command template with target: picker"
	}
	if w.slot == "listColumn" {
		return cellScope("a listColumn value", w.gvr)
	}
	if ids := liveInputs(root.get("blocks")); len(ids) > 0 {
		sc = sc.withInputs(ids)
	}
	return sc
}

// headerScope is the scope of the template's own when and label: the object
// and host, before data, views and let exist.
func (w *tw) headerScope() scope {
	sc := scope{where: "the template's when and label", object: objectSlots[w.slot], gvr: w.gvr, host: true, params: w.slot == "page"}
	if w.slot == "listColumn" {
		sc.where = "a listColumn's when and label"
	}
	return sc
}

// dataScope is the scope of data sources and of views' constant terms: the
// object, host and the params of the route, or of the template's dialogs.
func (w *tw) dataScope(where string) scope {
	return scope{where: where, object: objectSlots[w.slot], gvr: w.gvr, host: true, params: w.slot == "page" || len(w.dialogs) > 0}
}

// liveInputs lists the inputs of the live forms among blocks (and the blocks
// they contain), as inputIDs does.
func liveInputs(blocks *node) map[string]bool {
	ids := map[string]bool{}
	var walk func(n *node, depth int)
	walk = func(n *node, depth int) {
		if n == nil || depth > MaxDepth {
			return
		}
		switch n.kind {
		case seqNode:
			for _, it := range n.items {
				walk(it, depth+1)
			}
		case mapNode:
			if f := n.get("form"); f != nil && f.get("live").boolean() {
				maps.Copy(ids, inputIDs(f.get("inputs")))
			}
			for i, k := range n.keys {
				if k.raw != "form" {
					walk(n.vals[i], depth+1)
				}
			}
		}
	}
	walk(blocks, 0)
	return ids
}

// inputIDs lists inputs by id, and whether each is sensitive.
func inputIDs(inputs *node) map[string]bool {
	ids := map[string]bool{}
	if inputs == nil || inputs.kind != seqNode {
		return ids
	}
	for _, in := range inputs.items {
		if id, ok := in.get("id").str(); ok {
			ids[id] = in.get("sensitive").boolean()
		}
	}
	return ids
}

// readsSecrets are the fields whose expressions read sensitive inputs as they
// are: none of them is drawn. A yes or a no is, and what goes to the cluster or to
// the plugin's own code when the user submits. All others are Blind.
var readsSecrets = map[string]bool{
	"when": true, "disabledWhen": true, "required": true, "rule": true,
	"args": true, "patch": true, "apply": true,
}

// childScope is the scope of key (declared by owner) inside map parent.
func (w *tw) childScope(owner, key string, parent *node, sc scope, path []string) (scope, bool) {
	if w.slot == "listColumn" && (owner == "" && key == "dialogs" || key == "onClick") {
		// A click is about the object of its row: it is evaluated as in a panel.
		return scope{where: "a list column's click", object: true, gvr: w.gvr, host: true}, false
	}
	switch owner {
	case "":
		if w.prefix != "" {
			// A fragment's root: only blocks and params matter.
			return sc, false
		}
		switch key {
		case "when", "label":
			return w.headerScope(), false
		case "data":
			// It may read another one (sourceOrder).
			return w.dataScope("a data source").with(func(s *scope) { s.data = true }), false
		case "views":
			return w.dataScope("a view's namespaces, labelSelector, ownerUid and names"), false
		case "let":
			return sc.with(func(s *scope) { s.lets = nil }), false
		case "value", "sortBy":
			if w.slot == "listColumn" {
				s := cellScope("a listColumn value", w.gvr)
				s.column = "a list column"
				return s, false
			}
		case "steps":
			return sc.withInputs(stepInputs(parent.get("steps"))), false
		case "submit":
			return sc.withInputs(stepInputs(parent.get("steps"))).with(func(s *scope) { s.invocation = true }), false
		}
		return sc, false
	case "View":
		if key == "filter" || key == "facets" || key == "sums" {
			s := cellScope("a view's filter, facets and sums", w.viewGVR(parent))
			if key == "filter" && parent.has("args") {
				s.items = []string{nArgs}
			}
			return s, false
		}
	case "LookupAll":
		if key == "filter" {
			return filterScope(), false
		}
	case "TableSpec":
		return w.tableScope(key, parent, sc)
	case "Column":
		if key == "label" && sc.header != nil {
			return *sc.header, false
		}
	case "BlockRepeat":
		switch key {
		case "key", "blocks":
			as := "item"
			if a, ok := parent.get("as").str(); ok {
				as = a
			}
			s := sc.withItem(as)
			s.repeatDepth++
			return s, false
		}
	case "ListSpec", "TimelineSpec", "BlockSteps", "ValueChips":
		if key == "item" {
			return sc.withItem(nItem), false
		}
	case "TreeSpec":
		if key == "children" || key == "node" {
			return sc.withItem(nItem), false
		}
	case "BlockPicture":
		if key == "regions" {
			return sc.withItem(nItem), false
		}
	case "GraphSpec":
		if key == "node" {
			return sc.withItem(nItem), false
		}
	case "ReferencesSource":
		if key == "follow" {
			return sc.withItem(nItem), false
		}
	case "FormSpec", "DialogForm":
		ids := inputIDs(parent.get("inputs"))
		s := sc.withInputs(ids)
		if key == "submit" {
			s.invocation = true
		}
		return s, false
	case "Dialog":
		if key == "submit" {
			return sc.with(func(s *scope) { s.invocation = true }), false
		}
	case "InputShared", "Input":
		if key == "default" {
			return sc.with(func(s *scope) { s.invocation = true }), false
		}
	}
	if isActionDef(owner) {
		switch key {
		case "when", "disabledWhen", "label", "disabledReason", "confirm", "id", "icon", "intent", "mutates":
			return sc, false
		case "onSuccess":
			return sc.with(func(s *scope) { s.result = true; s.invocation = true }), false
		}
		return sc.with(func(s *scope) { s.invocation = true }), false
	}
	return sc, false
}

func isActionDef(owner string) bool {
	return owner == "Action" || strings.HasPrefix(owner, "Action") && owner != "Actions"
}

func stepInputs(steps *node) map[string]bool {
	ids := map[string]bool{}
	if steps == nil || steps.kind != seqNode {
		return ids
	}
	for _, st := range steps.items {
		maps.Copy(ids, inputIDs(st.get("inputs")))
	}
	return ids
}

// viewGVR is the kind of a view node (inline) or of the named view a table
// or list uses.
func (w *tw) viewGVR(n *node) string {
	if n == nil {
		return ""
	}
	if g, ok := n.get("gvr").str(); ok {
		return g
	}
	return ""
}

// tableScope gives the scopes inside a table: the rows (cells for a view
// table, row and index for a rows table), and total in title and footer.
func (w *tw) tableScope(key string, table *node, sc scope) (scope, bool) {
	v := table.get("view")
	isView := v != nil
	gvr := ""
	if isView {
		if name, ok := v.str(); ok {
			gvr = w.views[name]
		} else {
			gvr = w.viewGVR(v)
		}
	}
	header := sc
	var lets []string
	if l := table.get("let"); l != nil && l.kind == mapNode && !isView {
		lets = keysOf(l)
	}
	rows := func() scope {
		if isView {
			s := cellScope("a view table column", gvr)
			s.rowObject, s.column = true, "a view table"
			s.header = &header
			return s
		}
		s := sc.with(func(s *scope) { s.row = true; s.index = true; s.header = &header })
		return s.withLets(lets)
	}
	switch key {
	case "let":
		if isView {
			return sc, true
		}
		return sc.with(func(s *scope) { s.row = true; s.index = true }), false
	case "columns", "rowKey", "expand":
		return rows(), false
	case "title", "footer":
		return sc.with(func(s *scope) { s.total = true }), false
	case "onRowClick", "rowActions", "bulkActions":
		s := sc.with(func(s *scope) {
			s.row = true
			// A bulk action's total is the number of rows it runs on (4.6.1).
			s.total = key == "bulkActions"
			if isView {
				s.rowObject = true
				s.rowGVR = gvr
			} else {
				s.index = true
			}
		})
		return s.withLets(lets), false
	}
	return sc, false
}

// include expands a fragment at an include site: its blocks are walked in
// the site's scope, with the fragment's params declared.
func (w *tw) include(n *node, path []string, sc scope) {
	name, ok := n.get("include").str()
	if !ok {
		return
	}
	if slices.Contains(w.includes, name) {
		w.problem(n.get("include"), -1, append(slices.Clone(path), "include"), 4, SeverityError,
			fmt.Sprintf("include cycle: %s → %s", strings.Join(w.includes, " → "), name), "a fragment must not include itself, directly or through others")
		return
	}
	if len(w.includes) >= MaxIncludeDepth {
		w.problem(n.get("include"), -1, append(slices.Clone(path), "include"), 4, SeverityError,
			fmt.Sprintf("includes nest deeper than %d (%s → %s)", MaxIncludeDepth, strings.Join(w.includes, " → "), name), "flatten the fragments")
		return
	}
	frag := w.p.fragment(w.file, name)
	if frag == nil {
		names := w.p.fragmentNames(w.file)
		if near := w.p.fragment(w.file, nearest(name, names)); near != nil {
			near.used = true
		}
		w.problem(n.get("include"), -1, append(slices.Clone(path), "include"), 4, SeverityError,
			fmt.Sprintf("there is no fragment %s", name), orHint(didYouMean(name, names), "create fragments/"+name+".yaml next to the template"))
		return
	}
	frag.used = true
	if frag.broken {
		w.problem(n.get("include"), -1, append(slices.Clone(path), "include"), 4, SeverityError,
			fmt.Sprintf("fragment %s has problems", name), "fix "+frag.file+" first")
		return
	}
	// Parameters: known, required ones given, types that fit.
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
	fsc := sc
	fsc.fragParams = map[string]string{}
	for pn, d := range frag.params {
		fsc.fragParams[pn] = d.typ
	}
	fsc.params = true
	fw := &tw{tstate: w.tstate, file: frag.file, src: frag.src, root: frag.root,
		prefix: w.ptr(path) + "/@" + name, includes: append(slices.Clone(w.includes), name)}
	line, col := w.pos(n, -1)
	fw.includedFrom = fmt.Sprintf("%s:%d:%d", w.file, line, col)
	if w.includedFrom != "" {
		fw.includedFrom += " via " + w.includedFrom
	}
	// The fragment's own defaults compile in the site's scope.
	for _, pn := range sortedKeys(frag.params) {
		if d := frag.root.get("params").get(pn).get("default"); d != nil {
			if src, ok := d.str(); ok {
				fw.compileSite(d, []string{"params", pn, "default"}, src, paramType(frag.params[pn].typ), sc, siteOpts{})
			}
		}
	}
	blocks := frag.root.get("blocks")
	fw.visit(blocks, w.s.at("/$defs/Blocks"), "Blocks", []string{"blocks"}, fsc, "Fragment", "blocks")
}

func paramType(t string) string {
	switch t {
	case "double":
		return "number"
	case "":
		return "any"
	}
	return t
}
