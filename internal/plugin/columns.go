package plugin

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// RenderPlugin is the render type of a plugin list column: the frontend
// renders it with the plugin's component.
const RenderPlugin resource.RenderType = "plugin"

func toListColumnEntry(pluginName string, lc types.ListColumn) ListColumnEntry {
	e := ListColumnEntry{
		PluginName: pluginName,
		GVR:        lc.Gvr,
		ID:         lc.Id,
		ColumnID:   PluginColumnID(pluginName, lc.Id),
		Label:      lc.Label,
		Component:  lc.Component,
		Expr:       PluginsField + "." + PluginKey(pluginName),
		Inputs:     maps.Clone(map[string]string(lc.Inputs)),
	}
	if lc.Expr != nil && *lc.Expr != "" {
		e.Expr = *lc.Expr
	}
	if lc.SortExpr != nil {
		e.SortExpr = *lc.SortExpr
	}
	if lc.NeedsObject != nil {
		e.NeedsObject = *lc.NeedsObject
	}
	if lc.Width != nil {
		e.Width = *lc.Width
	}
	return e
}

// Column is the entry as a descriptor column of the realtime Projector's set.
func (e ListColumnEntry) Column() resource.Column {
	return resource.Column{
		ID:         e.ColumnID,
		Name:       e.Label,
		Expr:       e.Expr,
		RenderType: RenderPlugin,
		Width:      e.Width,
		SortExpr:   e.SortExpr,
		Inputs:     maps.Clone(e.Inputs),
	}
}

// MergeDescriptor is the descriptor of gvr with what active plugins have for it:
// their descriptors, and every list column for the kind. Of a kind with a built-in
// descriptor their columns take the place of klados' own, and the rest is added, as
// the frontend does it. builtin may be nil. The result is a copy.
func (r *Registry) MergeDescriptor(gvr string, builtin *resource.Descriptor) *resource.Descriptor {
	return r.MergeDescriptorOver(gvr, builtin, nil)
}

// MergeDescriptorOver is MergeDescriptor with what discovery says of a kind that
// has no built-in descriptor, nil if it says nothing.
func (r *Registry) MergeDescriptorOver(gvr string, builtin, own *resource.Descriptor) *resource.Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var of []*resource.Descriptor
	for _, p := range r.plugins {
		if p.Status != StatusActive {
			continue
		}
		for _, d := range p.Descriptors {
			if d.GVR() != gvr {
				continue
			}
			c := *r.shown(d)
			c.OverviewFields = slices.Clone(c.OverviewFields)
			for i := range c.OverviewFields {
				c.OverviewFields[i].Plugin = p.Manifest.Name
			}
			of = append(of, &c)
		}
	}
	var out *resource.Descriptor
	switch {
	case builtin != nil:
		c := *builtin
		out = &c
		for _, d := range of {
			if len(d.Columns) > 0 {
				out.Columns, out.Plugin = d.Columns, d.Plugin
			}
			out.OverviewFields = append(slices.Clone(out.OverviewFields), d.OverviewFields...)
			out.DetailPanels = resource.AddPanels(out.DetailPanels, d.DetailPanels)
			out.Actions = resource.AddActions(out.Actions, d.Actions)
		}
	case len(of) > 0:
		out = resource.WithPlugins(gvr, own, of)
	case own != nil:
		c := *own
		out = &c
	}
	var extra []resource.Column
	for _, lc := range r.listColumns {
		if lc.GVR == gvr {
			extra = append(extra, lc.Column())
		}
	}
	extra = append(extra, r.templateColumns(gvr)...)
	if len(extra) == 0 {
		return out
	}
	if out == nil {
		out = &resource.Descriptor{Columns: resource.FallbackColumns}
	}
	out.Columns = append(slices.Clone(out.Columns), extra...)
	return out
}

// ColumnGVRs lists the GVRs the named plugin contributes columns or
// descriptors to.
func (r *Registry) ColumnGVRs(name string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	set := map[string]bool{}
	for _, lc := range r.listColumns {
		if lc.PluginName == name {
			set[lc.GVR] = true
		}
	}
	for _, tc := range r.templateCells {
		if tc.plugin == name {
			set[tc.gvr] = true
		}
	}
	for _, p := range r.plugins {
		if p.Manifest.Name == name {
			for _, d := range p.Descriptors {
				set[d.GVR()] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// Template cells (docs/PLUGIN_UI.md, T12 and T30): the cel: cells of a
// plugin's list columns (value, sortBy), view tables (columns and rowKey) and
// views (filter, facets, sums) join their
// kind's column set when the plugin loads, so the realtime Projector
// computes them with every list of the kind from its first load, and
// opening, closing or reopening a template costs no pass. Their id is
// "cel:" + the expression as written: a panel puts exactly that among a
// view's column ids and sort keys. A view is only of kinds the manifest
// declares with list and watch (decision 5); a list column, like a tab, is
// about the objects the user looks at, and needs none.
const (
	// MaxTemplateCellsPerKind bounds the distinct cells one plugin adds to a
	// kind; past it the rest are left out with a warning on the plugin page
	// and read CELL_STATE_UNAVAILABLE.
	MaxTemplateCellsPerKind = 24
	// MaxTemplateCellsPerKindTotal bounds what every plugin together adds
	// to a kind, taken from the plugins in turn (by name), one cell each.
	MaxTemplateCellsPerKindTotal = 48
)

// templateCell is one cell a loaded plugin's templates add to a kind.
type templateCell struct {
	plugin string
	// The plugin's load: resource.Column.TemplateOf.
	load      string
	gvr, expr string
}

// cellReads are the names a view-table cell cannot read: the loader
// refuses them in cells; item and index belong to lists inside a value.
var cellReads = []string{"item", "index", "total", "host", "let", "__let__", "data", "views", "input", "params", "result"}

// collectTemplateCells lists the cells p's templates add, in source order,
// at most MaxTemplateCellsPerKind per kind; a warning on p's page names
// what the limit left out.
func collectTemplateCells(p *LoadedPlugin, load string) []templateCell {
	if p.UI == nil || p.Manifest == nil {
		return nil
	}
	perms := NewPermissionSet(p.Manifest.Permissions)
	var out []templateCell
	seen := map[[2]string]bool{}
	count := map[string]int{}
	over := map[string]*ui.Problem{}
	for _, t := range p.UI.Templates {
		doc, frags := templateJSON(t)
		keys := slices.SortedFunc(maps.Keys(t.Exprs), func(a, b string) int {
			ea, eb := t.Exprs[a], t.Exprs[b]
			if c := cmp.Compare(ea.Line, eb.Line); c != 0 {
				return c
			}
			if c := cmp.Compare(ea.Col, eb.Col); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
		for _, key := range keys {
			e := t.Exprs[key]
			if !e.Cell || strings.Contains(key, "#") || slices.ContainsFunc(e.Reads, func(r string) bool { return slices.Contains(cellReads, r) }) {
				continue
			}
			gvr := t.GVR
			if t.Slot == "listColumn" && (strings.HasPrefix(key, "/dialogs/") || strings.Contains(key, "/onClick/")) {
				// Evaluated for the one row that is clicked.
				continue
			}
			if t.Slot != "listColumn" {
				var ok bool
				if gvr, ok = cellGVR(doc, frags, key); !ok || !perms.AllowsResource(gvr, "list") || !perms.AllowsResource(gvr, "watch") {
					continue
				}
			}
			k := [2]string{gvr, e.Source}
			if seen[k] {
				continue
			}
			seen[k] = true
			if count[gvr] >= MaxTemplateCellsPerKind {
				if over[gvr] == nil {
					over[gvr] = &ui.Problem{File: e.File, Line: e.Line, Column: e.Col, Path: key, Severity: ui.SeverityWarning, Pass: 5,
						Fix: "share expressions between tables, or move some columns to a rows table"}
				}
				over[gvr].Message = fmt.Sprintf("the templates compute more than %d distinct cells for %s (%d); the cells past the limit, from this one on, show as unavailable",
					MaxTemplateCellsPerKind, gvr, count[gvr]+1)
				count[gvr]++
				continue
			}
			count[gvr]++
			out = append(out, templateCell{plugin: p.Manifest.Name, load: load, gvr: gvr, expr: e.Source})
		}
	}
	for _, gvr := range slices.Sorted(maps.Keys(over)) {
		p.UI.Problems = append(p.UI.Problems, *over[gvr])
	}
	return out
}

// templateJSON is a template and its fragments as plain JSON, to resolve
// the pointers of its expressions.
func templateJSON(t *ui.Template) (any, map[string]any) {
	frags := map[string]any{}
	for name, f := range t.Fragments {
		frags[name] = plainJSON(f)
	}
	return plainJSON(t.Doc), frags
}

func plainJSON(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// viewCells are the fields of a view whose expressions are cells of its kind.
var viewCells = map[string]bool{"filter": true, "facets": true, "sums": true}

// cellGVR resolves the expression at pointer key to the kind whose cell it
// is: a column or rowKey of a table with a view, or the filter, a facet or a
// sum of a view. ok is false for any other expression.
func cellGVR(doc any, frags map[string]any, key string) (string, bool) {
	segs := strings.Split(strings.TrimPrefix(key, "/"), "/")
	for i, s := range segs {
		segs[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	views, _ := field(doc, "views").(map[string]any)
	viewGVR := func(v any) (string, bool) {
		if name, ok := v.(string); ok {
			v = views[name]
		}
		g, ok := field(v, "gvr").(string)
		return g, ok && g != ""
	}
	if len(segs) >= 3 && segs[0] == "views" && viewCells[segs[2]] {
		return viewGVR(views[segs[1]])
	}
	cur := doc
	var table any
	rest := -1
	for i, s := range segs {
		if name, ok := strings.CutPrefix(s, "@"); ok {
			cur = frags[name]
			continue
		}
		switch n := cur.(type) {
		case map[string]any:
			cur = n[s]
		case []any:
			j, err := strconv.Atoi(s)
			if err != nil || j < 0 || j >= len(n) {
				return "", false
			}
			cur = n[j]
		default:
			return "", false
		}
		if s == "table" {
			if m, ok := cur.(map[string]any); ok && m["view"] != nil {
				table, rest = m, i+1
			} else {
				table, rest = nil, -1
			}
		}
	}
	if table == nil || rest >= len(segs) {
		return "", false
	}
	view := field(table, "view")
	switch segs[rest] {
	case "columns", "rowKey":
		return viewGVR(view)
	case "view":
		if rest+1 < len(segs) && viewCells[segs[rest+1]] {
			return viewGVR(view)
		}
	}
	return "", false
}

func field(v any, name string) any {
	m, _ := v.(map[string]any)
	return m[name]
}

// templateColumns are the template cells of gvr as Projector columns: each
// plugin's in order, the plugins (by name) in turn, at most
// MaxTemplateCellsPerKindTotal distinct cells. r.mu held.
func (r *Registry) templateColumns(gvr string) []resource.Column {
	byPlugin := map[string][]templateCell{}
	for _, tc := range r.templateCells {
		if tc.gvr == gvr {
			byPlugin[tc.plugin] = append(byPlugin[tc.plugin], tc)
		}
	}
	names := slices.Sorted(maps.Keys(byPlugin))
	var out []resource.Column
	seen := map[string]bool{}
	dropped := 0
	for i := 0; ; i++ {
		more := false
		for _, name := range names {
			cells := byPlugin[name]
			if i >= len(cells) {
				continue
			}
			more = true
			tc := cells[i]
			id := realtime.CELCellID(tc.expr)
			if seen[id] {
				continue
			}
			if len(seen) >= MaxTemplateCellsPerKindTotal {
				dropped++
				continue
			}
			seen[id] = true
			out = append(out, resource.Column{ID: id, Expr: tc.expr, TemplateOf: tc.load})
		}
		if !more {
			break
		}
	}
	if dropped > 0 {
		r.overTotal(gvr, dropped)
	}
	return out
}

// overTotal logs, once per kind and count, that the plugins together want
// more template cells for gvr than MaxTemplateCellsPerKindTotal.
func (r *Registry) overTotal(gvr string, dropped int) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if r.overLogged == nil {
		r.overLogged = map[string]int{}
	}
	if r.overLogged[gvr] == dropped {
		return
	}
	r.overLogged[gvr] = dropped
	slox.Warn(r.ctx, "plugin template cells over the limit for a kind; the rest show as unavailable", "gvr", gvr,
		"limit", MaxTemplateCellsPerKindTotal, "left_out", dropped)
}
