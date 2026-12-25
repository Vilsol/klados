package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Scopes (docs/PLUGIN_UI.md, section 3.3): which names an expression may
// read where it stands. The loader checks every expression against its
// scope; a name read outside it is a load error that names the rule.

// The names the host binds. Every other free identifier is a top-level
// field of the object, as in descriptor expressions.
const (
	nSelf    = "self"
	nPlugins = "plugins"
	nLet     = "let"
	nData    = "data"
	nViews   = "views"
	nSources = "sources"
	nTallies = "views.tallies"  // no name of a template's: Expr.Tallies
	nFailed  = "sources.failed" // nor this: Expr.Failed
	nHost    = "host"
	nInput   = "input"
	nParams  = "params"
	nRow     = "row"
	nItem    = "item"
	nIndex   = "index"
	nTotal   = "total"
	nResult  = "result"
	// nArgs is bound in the filter of a lookupAll only, and a field anywhere
	// else.
	nArgs = "args"
	// nStrings stands for the CEL variable that t() reads the messages from.
	nStrings = "t()"
	// nTime stands for the one that time() reads the present from.
	nTime = "time()"
)

var reservedNames = []string{nSelf, nPlugins, nLet, nData, nSources, nViews, nHost, nInput, nParams, nRow, nItem, nIndex, nTotal, nResult, nStrings, nTime}

// Slots by scope (section 4.11).
var (
	objectSlots = map[string]bool{"detailTab": true, "detailBanner": true, "overviewField": true, "contextMenu": true, "objectAction": true, "listColumn": true}
	gvrSlots    = map[string]bool{"detailTab": true, "detailBanner": true, "overviewField": true, "listColumn": true, "contextMenu": true, "objectAction": true, "listBanner": true, "createForm": true}
)

// scope is what an expression may read at one place. Passed by value; the
// maps are copied before a change.
type scope struct {
	// where names the place for messages: "a listColumn value".
	where string
	// object: self and free identifiers are the panel's object.
	object bool
	// cell: computed for each object at ingest (a list column, a view table
	// column, a view's filter and facets). It reads only that object and
	// plugins.<own>; free identifiers are the object's fields.
	cell bool
	// gvr is the kind of the object self reads ("" unknown, "*" any kind).
	gvr string
	// rowGVR is the kind of the row object in a view table's row actions.
	rowGVR string

	host, data, views, input, params, result, total, row, index bool
	// filter: of a lookupAll, evaluated for each object of the kind.
	filter bool
	// rowObject: row is an object (a view table), so actions on row know
	// its kind.
	rowObject bool
	// rowAction: an action of a table's rows, or what runs after it. bulk: one
	// for all that are selected.
	rowAction, bulk bool
	// column names the table whose column's value the engine computes, "a view
	// table" or "a list column": what an expression gives is all there is.
	column string
	// items are the names bound to the current element: item, or the `as`
	// of a repeat.
	items []string
	lets  []string
	// fragParams holds the declared parameters inside a fragment; nil means
	// params are free-form (pages, dialogs).
	fragParams map[string]string
	// inputs by id, and whether each is sensitive; secrets: they are read here as
	// they are (readsSecrets).
	inputs  map[string]bool
	secrets bool
	// invocation: evaluated when an action runs or a form opens, not on
	// every update, so reading host.now needs no tick.
	invocation  bool
	repeatDepth int
	guards      []string
	// header is the scope of a table's own fields (title, column labels),
	// kept while its rows are bound.
	header *scope
}

func (s scope) with(f func(*scope)) scope {
	f(&s)
	return s
}

func (s scope) withItem(name string) scope {
	s.items = append(slices.Clone(s.items), name)
	s.index = true
	return s
}

func (s scope) withLets(names []string) scope {
	s.lets = append(slices.Clone(s.lets), names...)
	return s
}

func (s scope) withGuard(ptr string) scope {
	s.guards = append(slices.Clone(s.guards), ptr)
	return s
}

func (s scope) withInputs(ids map[string]bool) scope {
	s.input = true
	m := maps.Clone(s.inputs)
	if m == nil {
		m = map[string]bool{}
	}
	maps.Copy(m, ids)
	s.inputs = m
	return s
}

// secret tells whether input.<id> is sensitive; "" is any of them.
func (s scope) secret(id string) bool {
	if id != "" {
		return s.inputs[id]
	}
	return slices.Contains(slices.Collect(maps.Values(s.inputs)), true)
}

// filterScope is the scope of a lookupAll's filter.
func filterScope() scope {
	return scope{where: "a lookupAll's filter", filter: true, items: []string{nItem, nArgs}}
}

// cellScope is the scope of a cell over objects of gvr.
func cellScope(where, gvr string) scope {
	return scope{where: where, cell: true, object: true, gvr: gvr}
}

func (s scope) isItem(name string) bool { return slices.Contains(s.items, name) }

// binds reports whether name is readable here, and if not, why.
func (s scope) binds(name string, own string) (ok bool, msg, fix string) {
	if s.isItem(name) {
		return true, "", ""
	}
	if name == nStrings {
		if s.host {
			return true, "", ""
		}
		return false, fmt.Sprintf("%s has no t(): it is computed once for all windows, whatever their language", s.where), "write plain text there; the text of a label, a block or an action can be a message"
	}
	if name == nTime {
		if s.host {
			return true, "", ""
		}
		return false, fmt.Sprintf("%s has no time(): it is computed when an object changes, and not as time passes", s.where), "show a value {time: …}, whose words the renderer keeps up to date"
	}
	if s.filter {
		return false, fmt.Sprintf("%s is not bound in %s, which reads only the object, as item, and args", name, s.where), "write item." + name + " for a field of the object, and give what the panel knows in args: beside lookupAll"
	}
	if s.cell {
		switch name {
		case nSelf, nPlugins:
			return true, "", ""
		case nRow:
			if s.rowObject {
				return true, "", ""
			}
		case nIndex:
			if s.index {
				return true, "", ""
			}
		}
		if !slices.Contains(reservedNames, name) {
			return true, "", ""
		}
		return false, fmt.Sprintf("%s is computed for each object when it is listed (a cell), so it reads only that object and plugins.%s, not %s", s.where, own, name), "read the object's fields (metadata.name, status.phase) or plugins." + own
	}
	switch name {
	case nSelf:
		if s.object {
			return true, "", ""
		}
		return false, fmt.Sprintf("self is not bound in %s: it has no object", s.where), "read host, data, views or params instead"
	case nPlugins:
		if s.object || s.rowObject {
			return true, "", ""
		}
		return false, fmt.Sprintf("plugins is not bound in %s: it has no object", s.where), "plugins." + own + " is the enricher output of the object a per-object slot or a view table row shows"
	case nHost:
		if s.host {
			return true, "", ""
		}
		return false, fmt.Sprintf("host is not bound in %s", s.where), ""
	case nLet:
		if len(s.lets) > 0 {
			return true, "", ""
		}
		return false, "let is not bound here: no let declares a name in scope", "declare it with let: {name: expr} on the template or an enclosing block"
	case nData, nSources:
		if s.data {
			return true, "", ""
		}
		return false, fmt.Sprintf("%s is not bound in %s", name, s.where), "data sources are read in the template's blocks, values and actions, and by other data sources, not by views or the template's when"
	case nViews:
		if s.views {
			return true, "", ""
		}
		return false, fmt.Sprintf("views is not bound in %s", s.where), "views are read in the template's blocks, values and actions"
	case nInput:
		if s.input {
			return true, "", ""
		}
		return false, "input is only bound inside a form, a dialog, or next to a live form", "move this into the form, or make the form live: true"
	case nParams:
		if s.params {
			return true, "", ""
		}
		return false, "params is only bound in pages, dialogs and fragments", ""
	case nRow:
		if s.row {
			return true, "", ""
		}
		return false, "row is only bound in a table's columns, row actions, let, rowKey and expand", "outside a table, read the object or an item"
	case nItem:
		return false, "item is only bound inside chips, list, tree, timeline, steps and repeat", ""
	case nIndex:
		if s.index {
			return true, "", ""
		}
		return false, "index is only bound inside repeat, rows tables and lists", ""
	case nTotal:
		if s.total {
			return true, "", ""
		}
		return false, "total is only bound in a table's title, footer and bulk actions", "write ${total} in title or footer"
	case nResult:
		if s.result {
			return true, "", ""
		}
		return false, "result is only bound in an action's onSuccess", ""
	}
	// A free identifier: a field of the object.
	if s.object {
		return true, "", ""
	}
	return false, fmt.Sprintf("%s is not bound in %s, which has no object, so it is not a field either", quoteWord(name), s.where),
		"read host, data, views, let or params; a global slot shows no object"
}

// hostFields are the fields of host (section 3.3); a nil value is a leaf.
var hostFields = map[string][]string{
	"cluster":    {"id", "name", "readOnly", "version", "capabilities", "health"},
	"gvr":        nil,
	"namespaces": nil,
	"now":        nil,
	"plugin":     {"name", "version"},
	"settings":   nil,
	"locale":     nil,
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func describeSlot(slot string) string {
	if slot == "" {
		return "a template"
	}
	if strings.ContainsRune("aeiou", rune(slot[0])) {
		return "an " + slot + " template"
	}
	return "a " + slot + " template"
}
