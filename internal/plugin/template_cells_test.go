package plugin

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

// podsPerms grants what a view of pods needs.
var podsPerms = map[string]any{"resources": []any{
	map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get", "list", "watch"}},
}}

// templatePlugin loads a plugin named name with the given ui files.
func templatePlugin(t *testing.T, name string, perms map[string]any, files map[string]string) *LoadedPlugin {
	t.Helper()
	loader, dir := makeLoader(t)
	m := validManifest()
	m["name"] = name
	if perms != nil {
		m["permissions"] = perms
	}
	m["extensions"] = map[string]any{"ui": []any{"ui/"}}
	pd := writeManifest(t, dir, name, m)
	for rel, body := range files {
		writeFile(t, pd, rel, body)
	}
	p, err := loader.LoadPlugin(pd)
	testza.AssertNoError(t, err)
	return p
}

const cellsTab = `schema: ui/1.0
slot: detailTab
id: t
gvr: apps.v1.deployments
views:
  pods: {gvr: core.v1.pods, filter: "status.phase == 'Running'", facets: {phase: status.phase}}
blocks:
  - text: "${metadata.name}"
  - fields:
      items:
        - {label: Replicas, value: {number: "spec.replicas"}}
  - table:
      view: pods
      rowKey: metadata.uid
      columns:
        - {label: Name, value: {text: metadata.name, tooltip: "self.metadata.namespace"}, sortBy: "size(metadata.name)"}
        - label: Images
          value: {chips: "self.spec.containers", item: {text: "item.image"}}
  - table:
      rows: "spec.?template.spec.containers.orValue([])"
      columns:
        - {label: Container, value: {text: row.name}}
  - include: frag
`

const cellsFrag = `schema: ui/1.0
blocks:
  - table:
      view: {gvr: core.v1.pods, filter: "has(status.podIP)"}
      columns:
        - {label: X, value: {number: "size(spec.containers)"}}
`

func cellExprs(t *testing.T, r *Registry, gvr string) []string {
	t.Helper()
	d := r.MergeDescriptor(gvr, nil)
	if d == nil {
		return nil
	}
	var out []string
	for _, c := range d.Columns {
		if c.TemplateOf != "" {
			testza.AssertEqual(t, "cel:"+c.Expr, c.ID)
			out = append(out, c.Expr)
		}
	}
	return out
}

// The cells of view tables (columns, rowKey) and views (filter, facets),
// fragments included, join their kind's set; panel expressions, rows-table
// columns and list items do not.
func TestTemplateCellsOfViewTables(t *testing.T) {
	p := templatePlugin(t, "cells", podsPerms, map[string]string{"ui/tab.yaml": cellsTab, "ui/fragments/frag.yaml": cellsFrag})
	testza.AssertEqual(t, 0, p.UI.Errors(), ui.Format(p.UI.Problems))
	reg := NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	got := cellExprs(t, reg, "core.v1.pods")
	want := []string{"status.phase == 'Running'", "status.phase", "metadata.uid", "metadata.name", "self.metadata.namespace",
		"size(metadata.name)", "self.spec.containers", "has(status.podIP)", "size(spec.containers)"}
	slices.Sort(got)
	slices.Sort(want)
	testza.AssertEqual(t, want, got)
	testza.AssertLen(t, cellExprs(t, reg, "apps.v1.deployments"), 0, "the tab's own expressions are no cells")
	testza.AssertEqual(t, []string{"core.v1.pods"}, reg.ColumnGVRs("cells"))
	load := reg.MergeDescriptor("core.v1.pods", nil).Columns[len(resource.FallbackColumns)].TemplateOf
	testza.AssertTrue(t, strings.HasPrefix(load, "cells#"))

	// Unload: gone; load again: back, as a new load.
	reg.Deactivate("cells")
	testza.AssertLen(t, cellExprs(t, reg, "core.v1.pods"), 0)
	testza.AssertLen(t, reg.ColumnGVRs("cells"), 0)
	reg.Remove("cells")
	p = templatePlugin(t, "cells", podsPerms, map[string]string{"ui/tab.yaml": cellsTab, "ui/fragments/frag.yaml": cellsFrag})
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	testza.AssertLen(t, cellExprs(t, reg, "core.v1.pods"), len(want))
	testza.AssertNotEqual(t, load, reg.MergeDescriptor("core.v1.pods", nil).Columns[len(resource.FallbackColumns)].TemplateOf)
}

// A view of a kind the manifest does not declare is refused at load, and
// adds no cell (decision 5).
func TestTemplateCellsOnlyForDeclaredKinds(t *testing.T) {
	p := templatePlugin(t, "undeclared", nil, map[string]string{"ui/tab.yaml": cellsTab, "ui/fragments/frag.yaml": cellsFrag})
	testza.AssertTrue(t, p.UI.Errors() > 0)
	reg := NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	testza.AssertLen(t, cellExprs(t, reg, "core.v1.pods"), 0)

	// Defence in depth: a loaded template whose kind lost its permission.
	ok := templatePlugin(t, "declared", podsPerms, map[string]string{"ui/tab.yaml": cellsTab, "ui/fragments/frag.yaml": cellsFrag})
	ok.Manifest.Permissions = nil
	testza.AssertLen(t, collectTemplateCells(ok, "declared#1"), 0)
}

func manyCells(n, from int) string {
	var b strings.Builder
	b.WriteString("schema: ui/1.0\nslot: page\nid: p\nlabel: P\nblocks:\n")
	for i := range n {
		if i%16 == 0 {
			b.WriteString("  - table:\n      view: {gvr: core.v1.pods}\n      columns:\n")
		}
		fmt.Fprintf(&b, "        - {label: C%d, value: {number: \"spec.n + %d\"}}\n", i, from+i)
	}
	return b.String()
}

// One plugin adds at most MaxTemplateCellsPerKind cells to a kind, with a
// warning naming the rest; all plugins together at most
// MaxTemplateCellsPerKindTotal, taken in turn.
func TestTemplateCellLimits(t *testing.T) {
	p := templatePlugin(t, "big", podsPerms, map[string]string{"ui/page.yaml": manyCells(MaxTemplateCellsPerKind+6, 0)})
	testza.AssertEqual(t, 0, p.UI.Errors(), ui.Format(p.UI.Problems))
	reg := NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	got := cellExprs(t, reg, "core.v1.pods")
	testza.AssertLen(t, got, MaxTemplateCellsPerKind)
	testza.AssertEqual(t, "spec.n + 0", got[0], "source order")
	warn := slices.IndexFunc(p.UI.Problems, func(pr ui.Problem) bool {
		return pr.Severity == ui.SeverityWarning && strings.Contains(pr.Message, "distinct cells for core.v1.pods")
	})
	testza.AssertTrue(t, warn >= 0, ui.Format(p.UI.Problems))

	reg = NewRegistry(t.Context())
	for i, name := range []string{"aa", "bb", "cc"} {
		q := templatePlugin(t, name, podsPerms, map[string]string{"ui/page.yaml": manyCells(20, 100*i)})
		testza.AssertNoError(t, reg.Register(q, newDescReg(t)))
	}
	cols := reg.MergeDescriptor("core.v1.pods", nil).Columns
	per := map[string]int{}
	n := 0
	for _, c := range cols {
		if c.TemplateOf != "" {
			name, _, _ := strings.Cut(c.TemplateOf, "#")
			per[name]++
			n++
		}
	}
	testza.AssertEqual(t, MaxTemplateCellsPerKindTotal, n)
	testza.AssertEqual(t, map[string]int{"aa": 16, "bb": 16, "cc": 16}, per, "taken in turn")
}
