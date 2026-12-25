package ui

import (
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/cel-go/common/ast"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/resource"
)

// Passes 4 and 5, per node: references (data, views, dialogs, fragments,
// pages, inputs, assets, the action kinds a place allows, the content a slot
// allows) and permissions (every kind a template reads or changes has its
// verbs in permissions.resources; logs, exec and metrics their flags).

// check runs the checks of one map node and returns the scope its keys
// start from.
func (w *tw) check(elem string, n *node, path []string, sc scope, parentOwner, key string) scope {
	if w.isBad(path) {
		return sc
	}
	for _, key := range []string{"actions", "rowActions", "bulkActions", "regions"} {
		w.uniqueActions(n.get(key), append(slices.Clone(path), key))
	}
	switch elem {
	case "Dialog":
		ids := inputIDs(n.get("form").get("inputs"))
		maps.Copy(ids, stepInputs(n.get("steps")))
		d := w.panelBase()
		d.params = true
		d.where = "a dialog"
		if len(ids) > 0 {
			d = d.withInputs(ids)
		}
		if live := liveInputs(n.get("blocks")); len(live) > 0 {
			d = d.withInputs(live)
		}
		w.uniqueIDs(n.get("steps"), append(slices.Clone(path), "steps"), "step")
		w.uniqueStepInputs(n.get("steps"), append(slices.Clone(path), "steps"))
		return d
	case "FormSpec", "DialogForm":
		w.uniqueIDs(n.get("inputs"), append(slices.Clone(path), "inputs"), "input")
	case "BlockRepeat":
		if sc.repeatDepth >= MaxRepeatDepth {
			w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("repeat nests deeper than %d", MaxRepeatDepth), "flatten the data with let, or use a table")
		}
		if as, ok := n.get("as").str(); ok && as != nItem && slices.Contains(reservedNames, as) {
			// An action on self would act on the item.
			w.problem(n.get("as"), -1, append(slices.Clone(path), "as"), 4, SeverityError, fmt.Sprintf("the item cannot be called %s: the host binds that name", as), "choose another name, as "+as+"Item")
		}
	case "TableSpec":
		w.checkTable(n, path, sc)
	case "BlockTabs":
		w.uniqueIDs(n.get("tabs"), append(slices.Clone(path), "tabs"), "tab")
	case "ListSpec":
		if name, ok := n.get("view").str(); ok && w.views[name] == "" {
			w.problem(n.get("view"), -1, append(slices.Clone(path), "view"), 4, SeverityError, fmt.Sprintf("there is no view %s", name), orHint(didYouMean(name, sortedKeys(w.views)), "declare it under views:"))
		}
		if n.has("view") {
			w.keyProblem(n, "view", path, 4, SeverityWarning, "this klados does not draw a list of a view yet; the block shows as unavailable", "use a table with view:, or a list of data: lookupAll items")
		}
	case "SidebarEntry":
		if category, ok := n.get("category").str(); ok && strings.Contains(category, "${") {
			w.keyProblem(n, "category", path, 4, SeverityError, "the category of a sidebar entry is plain text: it stands in the same group on every cluster", "write a word; what changes goes into the label or the badge")
		}
		w.knownPage(n.get("to").get("page"), append(slices.Clone(path), "to", "page"))
	case "View":
		w.checkView(n, path)
	case "DataFn":
		w.checkDataFn(n, path)
	case "DataLookup":
		l, at := n.get("lookup"), append(slices.Clone(path), "lookup")
		if g, ok := l.get("gvr").str(); ok {
			w.needVerbs(l.get("gvr"), append(at, "gvr"), g, "a lookup", "get")
		}
		w.targetKinds(append(at, "ref"), w.eachKind(l, at, "a lookup", "get"))
		w.selfScopedOnly(n, path, "a lookup")
	case "DataLookupAll":
		l, at := n.get("lookupAll"), append(slices.Clone(path), "lookupAll")
		if g, ok := l.get("gvr").str(); ok {
			w.needVerbs(l.get("gvr"), append(at, "gvr"), g, "a lookupAll", "list", "watch")
		}
		w.eachKind(l, at, "a lookupAll", "list", "watch")
		w.selfScopedOnly(n, path, "a lookupAll")
	case "DataMetric":
		if n.get("metric").has("query") {
			w.needFlag(n.get("metric"), append(slices.Clone(path), "metric", "query"), "metrics", "a Prometheus query")
		}
		w.minDuration(n.get("refresh"), append(slices.Clone(path), "refresh"), 10*time.Second, "refresh")
	case "ValueSparkline":
		src := n.get("sparkline")
		if name, ok := src.get("metric").str(); ok {
			if d := w.data[name]; d == nil || !d.has("metric") {
				w.problem(src.get("metric"), -1, append(slices.Clone(path), "sparkline", "metric"), 4, SeverityError, fmt.Sprintf("%s is not a metric data source of this template", name), orHint(didYouMean(name, sortedKeys(w.data)), "declare it under data: as {metric: {...}}"))
			}
		}
		if sc.cell && !src.has("usage") {
			w.problem(src, -1, append(slices.Clone(path), "sparkline"), 4, SeverityError, "a sparkline in a list column or view table column takes only usage", "write sparkline: {usage: cpu} or {usage: memory}")
		}
	case "ValueRef":
		if n.get("health").boolean() && sc.column != "" {
			w.keyProblem(n, "health", path, 4, SeverityError, fmt.Sprintf("the cells of %s hold only what the object itself says, and no health of another", sc.column), "leave health out, or use a table of rows")
		}
	case "ValueImage":
		w.checkImage(n, path)
	case "ValueSecret":
		w.needVerbs(n.get("secret"), append(slices.Clone(path), "secret"), "core.v1.secrets", "a secret value", "get")
	case "BlockOverview":
		w.tmpl.overview = true
		w.needObject(n, "overview", path, sc)
	case "BlockLogs":
		w.needFlag(n.get("logs"), append(slices.Clone(path), "logs"), "logs", "a logs block")
	case "BlockTerminal":
		w.needFlag(n.get("terminal"), append(slices.Clone(path), "terminal"), "exec", "a terminal block")
	case "BlockChart":
		if series := n.get("chart").get("series"); series != nil {
			for i, s := range series.items {
				if s.has("query") {
					w.needFlag(s.get("query"), append(slices.Clone(path), "chart", "series", fmt.Sprint(i), "query"), "metrics", "a Prometheus query")
				}
			}
		}
	case "OwnershipSource", "ReferencesSource":
		w.refKind(n.get("root"), append(slices.Clone(path), "root"), sc, "the root of a tree or graph", "get")
		for _, key := range []string{"kinds", "owned"} {
			if kinds := n.get(key); kinds != nil {
				for i, k := range kinds.items {
					g, _ := k.str()
					w.needVerbs(k, append(slices.Clone(path), key, fmt.Sprint(i)), g, "what objects own", "list", "watch")
				}
			}
		}
		if f := n.get("follow"); f != nil {
			w.tmpl.use(Use{GVR: AnyKind, Verb: "get", What: "following references"})
			w.followed(f, append(slices.Clone(path), "follow"))
		}
		w.selfScopedOnly(n, path, "a walk from object to object")
	case "BlockRelated":
		w.needObject(n, "related", path, sc)
	case "BlockMetadata":
		w.needObject(n, "metadata", path, sc)
	case "BlockEvents":
		if kinds := n.get("events").get("kinds"); kinds != nil {
			w.checkEvents(n.get("events"), kinds, append(slices.Clone(path), "events"), sc)
			return sc
		}
		w.needObject(n, "events", path, sc)
		if f := n.get("events").get("for"); f != nil {
			at := append(slices.Clone(path), "events", "for")
			if src, _ := f.str(); src != "self" {
				w.needVerbs(f, at, "core.v1.events", "events of another object", "list", "watch")
			} else {
				w.selfTarget(at, sc)
			}
		}
	case "BlockYaml":
		w.checkYaml(n, path, sc)
	case "BlockCode":
		if r := n.get("source").get("ref"); r != nil {
			w.refKind(r, append(slices.Clone(path), "source", "ref"), sc, "a code source", "get")
		}
	case "Include":
		w.include(n, path, sc)
	case "Input":
		if n.get("sensitive").boolean() && n.has("default") {
			w.keyProblem(n, "default", path, 4, SeverityWarning, "the default of a sensitive input is not used: it is never sent to the window", "leave it out")
		}
		if p, ok := n.get("pattern").str(); ok {
			if _, err := regexp.Compile(p); err != nil {
				w.keyProblem(n, "pattern", path, 4, SeverityError, "the pattern is no RE2 expression: "+err.Error(), "see https://github.com/google/re2/wiki/Syntax")
			}
		}
		typ, _ := n.get("type").str()
		if w.slot == "settings" && (typ == "resourcePicker" || typ == "namespacePicker") {
			w.keyProblem(n, "type", path, 4, SeverityError, "a settings template has no "+typ+": it shows no cluster", "take the name as text")
		}
		for _, key := range []string{"min", "max"} {
			if b, ok := n.get(key).str(); ok && typ == "quantity" {
				if _, err := celenv.ParseQuantity(b); err != nil {
					w.keyProblem(n, key, path, 4, SeverityError, quoteWord(b)+" is not a quantity", "write it like 512Mi or 100m")
				}
			}
		}
		if typ == "resourcePicker" {
			if g, ok := n.get("gvr").str(); ok {
				w.needVerbs(n.get("gvr"), append(slices.Clone(path), "gvr"), g, "a resourcePicker", "list", "watch")
			}
		}
	}
	if strings.HasPrefix(elem, "Value") && sc.column != "" {
		// The engine computes one cell for an expression, and nothing else.
		if n.has("item") {
			w.keyProblem(n, "item", path, 4, SeverityWarning, sc.column+" does not compute item: the chips show the list's items as text", "map the list itself, as chips: x.map(i, i.name), or use a rows table")
		}
		if n.has("onClick") && sc.rowObject {
			w.keyProblem(n, "onClick", path, 4, SeverityWarning, "a value in "+sc.column+" has no onClick", "use onRowClick or rowActions")
		}
	}
	if strings.HasPrefix(elem, "Block") || elem == "Include" {
		w.slotBlocks(elem, n, path)
	}
	if strings.HasPrefix(elem, "Action") && elem != "Actions" {
		w.checkAction(elem, n, path, sc, parentOwner, key)
	}
	if strings.HasPrefix(elem, "Value") && w.prefix == "" && (pointer(path) == "/value" || pointer(path) == "/entry/badge") {
		w.slotValue(elem, n, path)
	}
	return sc
}

// panelBase is the template's panel scope without anything a block added.
func (w *tw) panelBase() scope {
	sc := scope{where: describeSlot(w.slot), object: objectSlots[w.slot], gvr: w.gvr, host: true, data: true, views: true, params: w.slot == "page"}
	if w.slot == "command" && w.tmplRoot().get("target") != nil {
		sc.object = true
	}
	if l := w.tmplRoot().get("let"); l != nil && l.kind == mapNode {
		sc = sc.withLets(keysOf(l))
	}
	return sc
}

func (w *tw) tmplRoot() *node { return w.p.files[w.tmpl.File].root }

func (w *tw) uniqueIDs(list *node, path []string, what string) {
	if list == nil || list.kind != seqNode {
		return
	}
	seen := map[string]bool{}
	for i, it := range list.items {
		id, ok := it.get("id").str()
		if !ok {
			continue
		}
		if seen[id] {
			w.problem(it.get("id"), -1, append(slices.Clone(path), fmt.Sprint(i), "id"), 4, SeverityError, fmt.Sprintf("two %ss have the id %s", what, id), "give each its own id")
		}
		seen[id] = true
	}
}

// uniqueStepInputs: a flow submits the values of all its steps together.
func (w *tw) uniqueStepInputs(steps *node, path []string) {
	if steps == nil || steps.kind != seqNode {
		return
	}
	seen := map[string]bool{}
	for i, st := range steps.items {
		inputs := st.get("inputs")
		if inputs == nil || inputs.kind != seqNode {
			continue
		}
		for j, in := range inputs.items {
			id, ok := in.get("id").str()
			if ok && seen[id] {
				w.problem(in.get("id"), -1, append(slices.Clone(path), fmt.Sprint(i), "inputs", fmt.Sprint(j), "id"), 4, SeverityError, "two inputs have the id "+id, "give each its own id, in all steps")
			}
			seen[id] = true
		}
	}
}

// uniqueActions: an action is found by its id among its siblings, so each has
// one of its own.
func (w *tw) uniqueActions(list *node, path []string) {
	if list == nil || list.kind != seqNode {
		return
	}
	seen := map[string]bool{}
	for i, it := range list.items {
		if it.kind != mapNode {
			continue
		}
		id, given := it.get("id").str()
		if !given {
			label, ok := it.get("label").str()
			if !ok {
				continue
			}
			id = slug(label)
		}
		at := append(slices.Clone(path), fmt.Sprint(i))
		switch {
		case id == "":
			w.problem(it, -1, at, 4, SeverityError, "the action needs an id: its label has no letter a-z or digit to make one of", "add id: with letters, digits, - and _")
		case seen[id]:
			w.problem(it, -1, at, 4, SeverityError, fmt.Sprintf("two actions here have the id %s", id), "give one an id of its own")
		}
		seen[id] = true
	}
}

func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func (w *tw) checkTable(n *node, path []string, sc scope) {
	v := n.get("view")
	if name, ok := v.str(); ok && w.views[name] == "" {
		w.problem(v, -1, append(slices.Clone(path), "view"), 4, SeverityError, fmt.Sprintf("there is no view %s", name), orHint(didYouMean(name, sortedKeys(w.views)), "declare it under views:"))
	}
	cols := n.get("columns")
	var ids []string
	if cols != nil {
		seen := map[string]bool{}
		for i, c := range cols.items {
			id, ok := c.get("id").str()
			if !ok {
				l, _ := c.get("label").str()
				id = slug(l)
			}
			if id == "" {
				w.problem(c, -1, append(slices.Clone(path), "columns", fmt.Sprint(i)), 4, SeverityError, "the column needs an id: its label has no letter a-z or digit to make one of", "add id: with letters, digits, - and _")
			} else if seen[id] {
				w.problem(c, -1, append(slices.Clone(path), "columns", fmt.Sprint(i)), 4, SeverityError, fmt.Sprintf("two columns have the id %s", id), "give one an id of its own")
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if ds := n.get("defaultSort").get("column"); ds != nil {
		if id, ok := ds.str(); ok && !slices.Contains(ids, id) {
			w.problem(ds, -1, append(slices.Clone(path), "defaultSort", "column"), 4, SeverityError, fmt.Sprintf("there is no column %s", id), orHint(didYouMean(id, ids), "the column ids are: "+strings.Join(ids, ", ")))
		}
	}
}

func (w *tw) checkView(n *node, path []string) {
	g, ok := n.get("gvr").str()
	if !ok {
		return
	}
	w.needVerbs(n.get("gvr"), append(slices.Clone(path), "gvr"), g, "a view", "list", "watch")
	w.selfScopedOnly(n, path, "a view")
	if fs, ok := n.get("fieldSelector").str(); ok {
		if g != "core.v1.events" || !strings.HasPrefix(fs, "involvedObject.uid=") || strings.Contains(fs, ",") {
			w.problem(n.get("fieldSelector"), -1, append(slices.Clone(path), "fieldSelector"), 4, SeverityError, "the host allows only the field selector involvedObject.uid=… on core.v1.events", "filter with filter: or labelSelector: instead")
		}
	}
}

func (w *tw) checkDataFn(n *node, path []string) {
	name, ok := n.get("fn").str()
	if !ok || w.p.in.App != nil {
		return // klados' own are in the binary: package builtin has their names
	}
	m := w.p.in.Manifest
	var declared []string
	if m != nil && m.Extensions != nil {
		for _, d := range m.Extensions.Data {
			declared = append(declared, d.Name)
		}
	}
	if !slices.Contains(declared, name) {
		w.problem(n.get("fn"), -1, append(slices.Clone(path), "fn"), 4, SeverityError, fmt.Sprintf("the manifest declares no data function %s", name), orHint(didYouMean(name, declared), fmt.Sprintf("add {\"name\": %q} to extensions.data in manifest.json", name)))
		return
	}
	if !w.p.hasWasm() {
		w.problem(n.get("fn"), -1, append(slices.Clone(path), "fn"), 4, SeverityError, fmt.Sprintf("data function %s needs the plugin's Wasm module, and the manifest names none", name), "set extensions.enrichers.wasm, or use a lookup or const source")
	}
}

func (w *tw) checkImage(n *node, path []string) {
	p, ok := n.get("image").str()
	if !ok {
		return
	}
	fi, err := fs.Stat(w.p.root, p)
	switch {
	case err != nil:
		w.problem(n.get("image"), -1, append(slices.Clone(path), "image"), 4, SeverityError, fmt.Sprintf("%s does not exist in the plugin", p), "add the file under assets/, or fix the path")
	case !fi.Mode().IsRegular():
		w.problem(n.get("image"), -1, append(slices.Clone(path), "image"), 4, SeverityError, fmt.Sprintf("%s is not a file", p), "")
	case fi.Size() > MaxImage:
		w.problem(n.get("image"), -1, append(slices.Clone(path), "image"), 4, SeverityError, fmt.Sprintf("%s is %d KiB; an image is at most %d KiB", p, fi.Size()>>10, MaxImage>>10), "shrink it")
	}
}

// checkEvents checks a block that shows the events of kinds: a plugin sees only
// those of kinds that it may list.
func (w *tw) checkEvents(n, kinds *node, path []string, sc scope) {
	at := func(more ...string) []string { return append(slices.Clone(path), more...) }
	if n.has("for") {
		w.keyProblem(n, "for", path, 4, SeverityError, "for is one object, whose events are shown whatever its kind, and kinds are for those of many", "write ownedBy for the events of an object and of what it owns, or take one of them out")
	}
	if n.has("ownedBy") && n.has("namespaces") {
		w.keyProblem(n, "namespaces", path, 4, SeverityError, "with ownedBy the events are looked for in the namespace of that object", "take namespaces out")
	}
	w.needVerbs(kinds, at("kinds"), "core.v1.events", "events of many objects", "list", "watch")
	for i, k := range kinds.items {
		g, _ := k.str()
		w.needVerbs(k, at("kinds", fmt.Sprint(i)), g, "the events of a kind", "list", "watch")
	}
	if owner := n.get("ownedBy"); owner != nil {
		w.refKind(owner, at("ownedBy"), sc, "what owns the objects of events", "get")
	}
	w.selfScopedOnly(n, path, "a list of the events of many objects")
}

// needObject requires an object for a block of klados' own that shows one, the panel's when it names none.
func (w *tw) needObject(n *node, key string, path []string, sc scope) {
	if sc.object || n.get(key).has("for") {
		return
	}
	fix := "take it out"
	if key == "events" || key == "yaml" {
		fix = "give it for: ref('<gvr>', namespace, name)"
	}
	if key == "events" {
		fix += ", or kinds: [<gvr>, …] for those of many objects"
	}
	w.keyProblem(n, key, path, 5, SeverityError, fmt.Sprintf("%s shows what belongs to an object, and %s shows none", key, describeSlot(w.slot)), fix)
}

func (w *tw) checkYaml(n *node, path []string, sc scope) {
	w.needObject(n, "yaml", path, sc)
	y := n.get("yaml")
	f := y.get("for")
	src, _ := f.str()
	if at := append(slices.Clone(path), "yaml", "for"); f != nil && src != "self" {
		w.refKind(f, at, sc, "a YAML view of another object", "get")
	} else if f != nil {
		w.selfTarget(at, sc)
	}
	if y.get("editable").boolean() {
		g := sc.gvr
		if f != nil && src != "self" {
			g = ""
			if r, _ := w.constRef(src, sc); r != "" {
				g = r
			}
		}
		switch {
		case g == "*":
			w.keyProblem(y, "editable", append(slices.Clone(path), "yaml"), 5, SeverityError, "an editable YAML block on a template for every kind (gvr: \"*\") cannot be checked against permissions", "remove editable, or give the template one kind")
		case g != "":
			w.needVerbs(y.keyNode("editable"), append(slices.Clone(path), "yaml", "editable"), g, "editing YAML", "update")
		}
	}
}

// refKind requires a CelRef expression whose kind is a constant, and the
// verbs on that kind.
func (w *tw) refKind(n *node, path []string, sc scope, what string, verbs ...string) {
	src, ok := n.str()
	if !ok {
		return
	}
	g, self := w.constRef(src, sc)
	if g != "" && g != "*" {
		w.target(path, g)
	}
	switch {
	case self && sc.gvr != "*" && sc.gvr != "":
		return
	case g == "":
		w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s must name its kind as a constant, so the host can check permissions before the plugin runs", what), "write ref('<group>.<version>.<resource>', namespace, name)")
	default:
		w.needVerbs(n, path, g, what, verbs...)
	}
}

// followed warns of the kinds that a follow names as constants and the plugin may not
// get: their objects are drawn without what a node reads of them.
func (w *tw) followed(n *node, path []string) {
	src, _ := n.str()
	p, err := templateEnv().Parse(src)
	if err != nil || w.p.in.App != nil {
		return
	}
	said := map[string]bool{}
	ast.PostOrderVisit(p.Ast.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		var kind ast.Expr
		switch {
		case e.Kind() == ast.CallKind && e.AsCall().FunctionName() == "ref" && len(e.AsCall().Args()) == 3:
			kind = e.AsCall().Args()[0]
		case e.Kind() == ast.MapKind:
			fields, _ := constantFields(e)
			kind = fields["gvr"]
		}
		if kind == nil {
			return
		}
		g, _ := literalString(kind)
		parsed, err := resource.ParseGVR(g)
		if err != nil || said[g] || slices.Contains(w.p.verbs(parsed), "get") {
			return
		}
		said[g] = true
		w.problem(n, -1, path, 5, SeverityWarning, fmt.Sprintf("an object of %s is drawn without what is in it: following a reference needs the \"get\" verb on its kind", g), "add it to permissions.resources")
	}))
}

// eachKind requires the verbs on the kinds that n lists, and returns those.
func (w *tw) eachKind(n *node, path []string, what string, verbs ...string) (gvrs []string) {
	kinds := n.get("kinds")
	if kinds == nil {
		return nil
	}
	for i, k := range kinds.items {
		if g, ok := k.str(); ok {
			w.needVerbs(k, append(slices.Clone(path), "kinds", strconv.Itoa(i)), g, what, verbs...)
			gvrs = append(gvrs, g)
		}
	}
	return gvrs
}

// constRef reads the kind of a CelRef expression when it is constant: self,
// ref('gvr', …) or a map literal with a constant 'gvr'. self reports the
// object of the scope.
func (w *tw) constRef(src string, sc scope) (gvr string, self bool) {
	p, err := templateEnv().Parse(src)
	if err != nil {
		return "", false
	}
	e := p.Ast.NativeRep().Expr()
	switch e.Kind() {
	case ast.IdentKind:
		if sc.isItem(e.AsIdent()) {
			return "", false
		}
		switch e.AsIdent() {
		case nSelf:
			return sc.gvr, true
		case nRow:
			if sc.rowObject {
				return sc.rowGVR, false
			}
		}
	case ast.CallKind:
		c := e.AsCall()
		if c.FunctionName() == "ref" && len(c.Args()) == 3 {
			if s, ok := literalString(c.Args()[0]); ok {
				return s, false
			}
		}
	case ast.MapKind:
		fields, ok := constantFields(e)
		if !ok {
			return "", false
		}
		for k := range fields {
			if !slices.Contains([]string{"gvr", "namespace", "name", "text"}, k) {
				return "", false
			}
		}
		if g, ok := fields["gvr"]; ok {
			s, _ := literalString(g)
			return s, false
		}
	}
	return "", false
}

// constantFields are the entries of a map literal by key. ok is false when a
// key is computed, optional or written twice: which entry the map ends up
// with is then not known.
func constantFields(e ast.Expr) (fields map[string]ast.Expr, ok bool) {
	fields = map[string]ast.Expr{}
	for _, ent := range e.AsMap().Entries() {
		me := ent.AsMapEntry()
		k, ok := literalString(me.Key())
		if _, twice := fields[k]; !ok || twice || me.IsOptional() {
			return nil, false
		}
		fields[k] = me.Value()
	}
	return fields, true
}

// target records the kind whose verbs were checked for the expression at
// path (Expr.Target).
func (w *tw) target(path []string, gvr string) {
	if w.targets == nil {
		w.targets = map[string]string{}
	}
	w.targets[w.ptr(path)] = gvr
}

// targetKinds does it for a reference to an object of one of several kinds.
func (w *tw) targetKinds(path, gvrs []string) {
	if w.among == nil {
		w.among = map[string][]string{}
	}
	w.among[w.ptr(path)] = gvrs
}

// selfTarget records the kind of the panel's own object at path, which needs
// no permission but is still the only kind that may come out there.
func (w *tw) selfTarget(path []string, sc scope) {
	if sc.gvr != "" && sc.gvr != "*" {
		w.target(path, sc.gvr)
	}
}

func literalString(e ast.Expr) (string, bool) {
	if e.Kind() != ast.LiteralKind {
		return "", false
	}
	s, ok := e.AsLiteral().Value().(string)
	return s, ok
}

// applyKind reads the kind an apply object creates: its apiVersion and kind
// must be constants.
func applyKind(src string) (string, bool) {
	p, err := templateEnv().Parse(src)
	if err != nil {
		return "", false
	}
	e := p.Ast.NativeRep().Expr()
	if e.Kind() != ast.MapKind {
		return "", false
	}
	fields, ok := constantFields(e)
	if !ok || fields["apiVersion"] == nil || fields["kind"] == nil {
		return "", false
	}
	apiVersion, _ := literalString(fields["apiVersion"])
	kind, _ := literalString(fields["kind"])
	return gvrOfKind(apiVersion, kind)
}

// gvrOfKind guesses the resource of a kind as Kubernetes does, but for a kind
// in a vowel and y, whose plural is regular: gateways, not gatewaies.
func gvrOfKind(apiVersion, kind string) (string, bool) {
	if apiVersion == "" || kind == "" {
		return "", false
	}
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return "", false
	}
	plural, _ := meta.UnsafeGuessKindToResource(gv.WithKind(kind))
	resource, lower := plural.Resource, strings.ToLower(kind)
	if n := len(lower); n > 1 && lower[n-1] == 'y' && strings.IndexByte("aeiou", lower[n-2]) >= 0 {
		resource = lower + "s"
	}
	group := gv.Group
	if group == "" {
		group = "core"
	}
	return group + "." + gv.Version + "." + resource, true
}

// CheckObject reports whether obj, which this expression gave for apply, is
// of the kind the loader checked the plugin's permissions for.
func (e *Expr) CheckObject(obj map[string]any) error {
	apiVersion, _ := obj["apiVersion"].(string)
	kind, _ := obj["kind"].(string)
	if g, ok := gvrOfKind(apiVersion, kind); !ok || e.Target == "" || g != e.Target {
		return fmt.Errorf("the object is a %s %s, but the template declared %s here", orText(apiVersion, "v?"), orText(kind, "?"), orText(e.Target, "no kind"))
	}
	return nil
}

// needVerbs requires verbs on gvr in permissions.resources (decision 5:
// templates show only kinds the plugin declared).
func (w *tw) needVerbs(n *node, path []string, gvr, what string, verbs ...string) {
	if gvr == "" || gvr == "*" {
		return
	}
	parsed, err := resource.ParseGVR(gvr)
	if err != nil || !w.s.gvr.MatchString(gvr) {
		msg, fix := patternMessage("Gvr", "", gvr)
		w.problem(n, -1, path, 5, SeverityError, msg, fix)
		return
	}
	have := w.p.verbs(parsed)
	var missing []string
	for _, v := range verbs {
		if !slices.Contains(have, v) {
			missing = append(missing, v)
		}
	}
	if len(missing) == 0 {
		w.useVerbs(gvr, what, verbs)
		return
	}
	group := parsed.Group
	shown := gvrDisplay(parsed)
	entry := fmt.Sprintf(`{"group": %q, "version": %q, "resource": %q, "verbs": [%s]}`, group, parsed.Version, parsed.Resource, quoteList(append(slices.Clone(have), missing...)))
	if have == nil {
		w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s is not in permissions.resources (%s needs %s)", gvr, what, strings.Join(verbs, " and ")), "add "+entry+" to permissions.resources")
		return
	}
	w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s needs the %s %s on %s", what, quoteList(missing), plural(len(missing), "verb"), shown), "add it to permissions.resources: "+entry)
}

func gvrDisplay(g schema.GroupVersionResource) string {
	if g.Group == "" {
		return g.Version + " " + g.Resource
	}
	return g.Group + "/" + g.Version + " " + g.Resource
}

func quoteList(vs []string) string {
	q := make([]string, len(vs))
	for i, v := range vs {
		q[i] = fmt.Sprintf("%q", v)
	}
	return strings.Join(q, ", ")
}

func (w *tw) needFlag(n *node, path []string, flag, what string) {
	if w.p.flag(flag) {
		w.tmpl.use(Use{Permission: flag, What: what})
		return
	}
	w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s needs permissions.%s", what, flag), fmt.Sprintf("set \"%s\": true under permissions in manifest.json", flag))
}

// selfScopedOnly refuses data beyond the object in a template for every
// kind (decision 5).
func (w *tw) selfScopedOnly(n *node, path []string, what string) {
	if w.p.in.App != nil {
		return // klados knows on which kinds its own stand
	}
	if w.gvr == "*" {
		w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s is not allowed in a template for every kind (gvr: \"*\"): such a template may show only its own object", what), "give the template one kind")
	}
}

func (w *tw) minDuration(n *node, path []string, min time.Duration, field string) {
	s, ok := n.str()
	if !ok {
		return
	}
	d, err := time.ParseDuration(s)
	if err == nil && d < min {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("%s is %s; the shortest allowed is %s", field, s, min), fmt.Sprintf("write %s: %s or longer", field, shortDuration(min)))
	}
}

func shortDuration(d time.Duration) string {
	s := d.String()
	s = strings.TrimSuffix(s, "0s")
	if strings.HasSuffix(s, "m") || strings.HasSuffix(s, "h") {
		return s
	}
	return d.String()
}

// The action kinds each on* place allows (sections 4.2, 4.6.1, 4.11).
var (
	valueClickKinds = []string{"open", "navigate", "external", "copy", "dialog", "openPanel"}
	regionKinds     = append([]string{"command"}, valueClickKinds...)
	navigateKinds   = []string{"open", "navigate"} // a link opens on a click only (7.2)
	submitKinds     = []string{"patch", "apply", "command", "saveSettings"}
	mutatingKinds   = []string{"patch", "apply", "delete"}
)

func actionKind(elem string) string {
	k := strings.TrimPrefix(elem, "Action")
	if k == "" {
		return ""
	}
	return strings.ToLower(k[:1]) + k[1:]
}

func (w *tw) checkAction(elem string, n *node, path []string, sc scope, parentOwner, key string) {
	kind := actionKind(elem)
	if kind == "" || kind == "shared" {
		return
	}
	mutates := slices.Contains(mutatingKinds, kind) || kind == "command" && n.get("mutates").boolean()
	place, allowed := "", []string(nil)
	switch {
	case key == "onClick" && parentOwner == "":
		place, allowed = "a "+w.slot+"'s onClick", nil
		if mutates {
			w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("%s runs no action that changes the cluster", place), "use a dialog with the action in it")
		}
	case key == "onClick":
		place, allowed = "an onClick", valueClickKinds
	case parentOwner == "BlockPicture":
		place, allowed = "a region of a picture", regionKinds
		if mutates {
			w.problem(n, -1, path, 4, SeverityError, "a region of a picture runs no action that changes the cluster", "open a dialog that holds the action")
			allowed = nil
		}
	case key == "onRowClick":
		place = "onRowClick"
		if mutates {
			w.problem(n, -1, path, 4, SeverityError, "onRowClick runs no action that changes the cluster", "put it in rowActions, where it asks first")
		}
	case key == "navigate" && parentOwner == "OnSuccess":
		place, allowed = "onSuccess.navigate", navigateKinds
	case key == "run" && parentOwner == "OnSuccess":
		place, allowed = "onSuccess.run", mutatingKinds
		w.checkStep(n, path)
	case key == "bulkActions":
		place, allowed = "a bulk action", mutatingKinds
	case key == "submit" && (parentOwner == "FormSpec" || parentOwner == "Dialog"):
		place, allowed = "a form's submit", submitKinds
	case key == "submit" && parentOwner == "" && w.slot == "createForm":
		place, allowed = "a createForm's submit", []string{"apply"}
	}
	if allowed != nil && !slices.Contains(allowed, kind) {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("%s cannot be a %s action", place, kind), "it takes "+strings.Join(allowed, ", "))
	}
	if kind == "saveSettings" && !(w.slot == "settings" && key == "submit") {
		w.problem(n, -1, path, 4, SeverityError, "saveSettings is only the submit of the settings slot's form", "use it in a settings template")
	}
	if w.slot == "settings" && (key == "submit" && kind != "saveSettings" || key != "submit" && !slices.Contains(settingsActions, kind)) {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("a settings template cannot have a %s action: it does nothing but save the settings", kind), "submit with saveSettings: true; beside it there may be copy and external")
	}
	if w.slot == "createForm" && key == "submit" && kind != "apply" {
		w.problem(n, -1, path, 4, SeverityError, "a createForm's form submits with apply", "write submit: {label: Create, apply: {object: …}}")
	}
	if w.slot == "overviewCard" && mutates {
		w.problem(n, -1, path, 4, SeverityError, "an overviewCard offers only actions that change nothing, and dialogs", "open a dialog that holds the action")
	}
	switch kind {
	case "dialog":
		if id, ok := n.get("dialog").str(); ok && !w.dialogs[id] {
			w.problem(n.get("dialog"), -1, append(slices.Clone(path), "dialog"), 4, SeverityError, fmt.Sprintf("there is no dialog %s", id), orHint(didYouMean(id, sortedKeys(w.dialogs)), "declare it under dialogs:"))
		}
	case "refresh":
		w.dataRefs(n.get("refresh"), append(slices.Clone(path), "refresh"))
	case "download":
		if d := n.get("download").get("data"); d != nil {
			if name, ok := d.str(); ok && w.data[name] == nil {
				w.problem(d, -1, append(slices.Clone(path), "download", "data"), 4, SeverityError, fmt.Sprintf("there is no data source %s", name), orHint(didYouMean(name, sortedKeys(w.data)), "declare it under data:"))
			}
		}
	case "command":
		if w.p.in.App == nil && !w.p.hasWasm() {
			w.problem(n.get("command"), -1, append(slices.Clone(path), "command"), 4, SeverityError, "a command action runs the plugin's Wasm module, and the manifest names none", "set extensions.enrichers.wasm, or use a patch, apply or delete action")
		}
	case "navigate":
		nav := n.get("navigate")
		if to, _ := nav.get("to").str(); to == "page" {
			w.knownPage(nav.get("page"), append(slices.Clone(path), "navigate", "page"))
			if nav.has("tab") {
				w.needs(nav.get("tab"), "tab of a page", "ui/1.1")
				w.knownTab(nav, append(slices.Clone(path), "navigate", "tab"))
			}
		}
	case "openPanel":
		switch p, _ := n.get("openPanel").str(); p {
		case "logs":
			w.needFlag(n.get("openPanel"), append(slices.Clone(path), "openPanel"), "logs", "opening logs")
		case "terminal":
			w.needFlag(n.get("openPanel"), append(slices.Clone(path), "openPanel"), "exec", "opening a terminal")
		}
	case "patch", "delete":
		w.targetVerbs(n, path, sc, kind, parentOwner, key)
	case "apply":
		obj := n.get("apply").get("object")
		if src, ok := obj.str(); ok {
			g, ok := applyKind(src)
			if !ok {
				w.problem(obj, -1, append(slices.Clone(path), "apply", "object"), 5, SeverityError, "apply.object must give apiVersion and kind as constants, so the host can check permissions before the plugin runs", "write {'apiVersion': 'velero.io/v1', 'kind': 'Backup', …}, every key once and as a constant")
			} else {
				if w.slot == "createForm" && g != w.gvr {
					w.problem(obj, -1, append(slices.Clone(path), "apply", "object"), 4, SeverityError, fmt.Sprintf("a createForm for %s makes a %s", w.gvr, g), "the user is told that it is for the kind of gvr: make one of that kind")
				}
				w.target(append(slices.Clone(path), "apply", "object"), g)
				verbs := []string{"create"}
				if m, _ := n.get("apply").get("mode").str(); m == "serverSide" {
					verbs = []string{"create", "patch"}
				}
				w.needVerbs(obj, append(slices.Clone(path), "apply", "object"), g, "apply", verbs...)
			}
		}
	}
	if os := n.get("onSuccess"); os != nil {
		at := append(slices.Clone(path), "onSuccess")
		w.dataRefs(os.get("refresh"), append(slices.Clone(at), "refresh"))
		if os.has("run") {
			w.checkRun(os, at, kind, sc)
		}
	}
	if w.gvr == "*" && mutates && kind != "command" && w.p.in.App == nil {
		w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("a %s action is not allowed in a template for every kind (gvr: \"*\"): its verbs cannot be checked", kind), "give the template one kind")
	}
}

// MaxChain bounds the actions that one click does.
const MaxChain = 4

// checkRun checks an onSuccess with run, of an action of kind.
func (w *tw) checkRun(os *node, at []string, kind string, sc scope) {
	run := append(slices.Clone(at), "run")
	if !slices.Contains(mutatingKinds, kind) {
		fix := "klados chains what it does on the cluster itself: patch, apply and delete"
		if kind == "command" {
			fix = "a command has code: do all of it there"
		}
		w.problem(os.keyNode("run"), -1, run, 4, SeverityError, fmt.Sprintf("nothing runs after a %s action", kind), fix)
	}
	if sc.bulk {
		w.problem(os.keyNode("run"), -1, run, 4, SeverityError, "a bulk action does one thing to each row", "leave run out, or make it a row action")
	}
	for _, key := range []string{"navigate", "close", "stay"} {
		if os.has(key) {
			w.problem(os.keyNode(key), -1, append(slices.Clone(at), key), 4, SeverityError, fmt.Sprintf("%s stands beside run, which is not done yet then", key), "put it into the onSuccess of the last action")
		}
	}
	steps := 1
	for p := at; len(p) >= 2 && p[len(p)-1] == "onSuccess" && p[len(p)-2] == "run"; p = p[:len(p)-2] {
		steps++
	}
	if steps == MaxChain {
		w.problem(os.keyNode("run"), -1, run, 4, SeverityError, fmt.Sprintf("one click does at most %d actions", MaxChain), "leave some to clicks of their own")
	}
}

// checkStep checks what is not for an action that another one runs.
func (w *tw) checkStep(n *node, path []string) {
	if n.has("confirm") {
		w.keyProblem(n, "confirm", path, 4, SeverityError, "the question is asked once, before the first action", "put confirm on the action that is clicked; klados says there all that follows")
	}
	if n.get("patch").has("ifUnchanged") {
		w.keyProblem(n.get("patch"), "ifUnchanged", append(slices.Clone(path), "patch"), 4, SeverityError, "the action before may have changed the object", "leave ifUnchanged out here; klados does this only when it is still what the user was asked")
	}
}

func (w *tw) dataRefs(list *node, path []string) {
	if list == nil || list.kind != seqNode {
		return
	}
	for i, it := range list.items {
		if name, ok := it.str(); ok && w.data[name] == nil {
			w.problem(it, -1, append(slices.Clone(path), fmt.Sprint(i)), 4, SeverityError, fmt.Sprintf("there is no data source %s", name), orHint(didYouMean(name, sortedKeys(w.data)), "declare it under data:"))
		}
	}
}

// targetVerbs requires the verb of a patch or delete on its target's kind.
func (w *tw) targetVerbs(n *node, path []string, sc scope, kind, parentOwner, key string) {
	what, action := "a "+kind+" action", path
	needs := func(at *node, path []string, gvr string) {
		w.needVerbs(at, path, gvr, what, kind)
		if kind == "patch" && gvr != "" && gvr != "*" {
			w.patches(n, action, gvr)
		}
	}
	if t := n.get("target"); t != nil {
		at := append(slices.Clone(path), "target")
		if kinds := w.eachKind(n, path, what, kind); kinds != nil {
			w.targetKinds(at, kinds)
			for _, g := range kinds {
				if kind == "patch" {
					w.patches(n, action, g)
				}
			}
			return
		}
		w.refKind(t, at, sc, what, kind)
		if src, ok := t.str(); ok {
			// The object that is shown may be read without a verb, not changed.
			g, _ := w.constRef(src, sc)
			needs(t, at, g)
		}
		return
	}
	switch {
	case sc.rowAction:
		if !sc.rowObject {
			w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s in a rows table has no object to act on", what), "give it target: ref('<gvr>', namespace, name)")
			return
		}
		needs(n.keyNode(kind), append(slices.Clone(path), kind), sc.rowGVR)
	case sc.object && sc.gvr == "*":
		// Reported by checkAction.
	case sc.object:
		needs(n.keyNode(kind), append(slices.Clone(path), kind), sc.gvr)
	default:
		w.problem(n, -1, path, 5, SeverityError, fmt.Sprintf("%s here has no object to act on: %s shows none", what, describeSlot(w.slot)), "give it target: ref('<gvr>', namespace, name)")
	}
}

// knownPage reports the id n of a page that the plugin does not have.
func (w *tw) knownPage(n *node, path []string) {
	if id, ok := n.str(); ok && !w.p.pages[id] {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("this plugin has no page %s", id), orHint(didYouMean(id, sortedKeys(w.p.pages)), "add a template with slot: page and id: "+id))
	}
}

// knownTab requires a tab of the page that nav leads to, in it or in the fragments
// of the plugin.
func (w *tw) knownTab(nav *node, path []string) {
	page, _ := nav.get("page").str()
	id, _ := nav.get("tab").str()
	if !w.p.pages[page] {
		return
	}
	var ids []string
	var walk func(n *node)
	walk = func(n *node) {
		if tabs := n.get("tabs"); tabs != nil {
			for _, t := range tabs.items {
				if id, ok := t.get("id").str(); ok {
					ids = append(ids, id)
				}
			}
		}
		for _, of := range slices.Concat(n.vals, n.items) {
			walk(of)
		}
	}
	for _, f := range w.p.files {
		if f.root != nil && f.slot == "page" && f.id == page {
			walk(f.root)
		}
	}
	for _, of := range w.p.frags {
		for _, f := range of {
			walk(f.root)
		}
	}
	if !slices.Contains(ids, id) {
		w.problem(nav.get("tab"), -1, path, 4, SeverityError, fmt.Sprintf("the page %s has no tab %s", page, id), orHint(didYouMean(id, ids), "give a tabs block of that page a tab with this id"))
	}
}

// Content each slot allows (section 4.11), for its top-level blocks.
var slotBlockKinds = map[string][]string{
	"overviewCard": {"text", "callout", "fields", "stats", "chart", "list", "table", "actions"},
	"listBanner":   {"text", "callout", "actions"},
	"detailBanner": {"text", "callout", "actions", "events", "group"},
	"createForm":   {"form", "text", "callout", "fields", "code"},
	"settings":     {"form", "text", "callout"},
}

func (w *tw) slotBlocks(elem string, n *node, path []string) {
	allowed, ok := slotBlockKinds[w.slot]
	if !ok || w.prefix != "" || len(path) != 2 || path[0] != "blocks" {
		return
	}
	k := strings.ToLower(strings.TrimPrefix(elem, "Block")[:1]) + strings.TrimPrefix(elem, "Block")[1:]
	if elem == "Include" {
		return
	}
	if !slices.Contains(allowed, k) {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("a %s block does not belong in %s", k, describeSlot(w.slot)), "it takes "+strings.Join(allowed, ", "))
	}
}

var slotValueKinds = map[string][]string{
	"listColumn":   {"text", "badge", "time", "duration", "number", "quantity", "bool", "progress", "meter", "ref", "chips", "labels", "icon", "sparkline"},
	"statusBar":    {"text", "badge", "number", "icon", "time"},
	"headerWidget": {"text", "badge", "number", "icon", "time"},
	"sidebarEntry": {"number", "badge"},
}

// SlotTakes names the blocks or the values that a slot is limited to, if it is.
func SlotTakes(slot string) (kinds []string, of string) {
	if kinds := slotBlockKinds[slot]; kinds != nil {
		return kinds, "blocks"
	}
	return slotValueKinds[slot], "values"
}

func (w *tw) slotValue(elem string, n *node, path []string) {
	allowed, ok := slotValueKinds[w.slot]
	if !ok {
		return
	}
	k := strings.TrimPrefix(elem, "Value")
	if k == "" || k == "Object" {
		return
	}
	k = strings.ToLower(k[:1]) + k[1:]
	if !slices.Contains(allowed, k) {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("a %s value does not belong in %s", k, describeSlot(w.slot)), "it takes "+strings.Join(allowed, ", "))
	}
}
