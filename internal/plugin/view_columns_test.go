package plugin

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

const viewColumnsPage = `schema: ui/1.0
slot: page
id: t
label: T
blocks:
  - table:
      view: {gvr: core.v1.pods}
      columns:
        - {label: Name, value: metadata.name}
        - {label: State, value: {badge: status.phase, tooltip: status.message}, sortBy: "size(status.phase)"}
        - {label: Use, value: {meter: {value: status.a, max: status.b}, markers: [{at: status.c, label: want}]}}
        - {label: Memory, value: {quantity: status.mem}}
        - {label: Life, value: {timeRange: {start: status.a, end: status.b}}}
  - include: frag
`

const viewColumnsFrag = `schema: ui/1.0
blocks:
  - table: {view: {gvr: core.v1.pods}, columns: [{label: Phase, value: {badge: status.reason}}]}
`

// Every cell the model of a view table names is one the plugin gives the
// engine when it loads, so opening the table costs no pass over the kind.
func TestViewTableCellsAreComputedFromTheLoad(t *testing.T) {
	p := templatePlugin(t, "cells", podsPerms, map[string]string{"ui/page.yaml": viewColumnsPage, "ui/fragments/frag.yaml": viewColumnsFrag})
	testza.AssertEqual(t, 0, p.UI.Errors(), ui.Format(p.UI.Problems))
	reg := NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	cells := cellExprs(t, reg, "core.v1.pods")

	r := ui.Evaluate(t.Context(), p.UI.Templates[0], &ui.Bindings{Host: ui.Host{ClusterID: "k1", Plugin: "cells"}})
	testza.AssertEqual(t, 2, len(r.Model.Blocks), r.Message)
	var ids []string
	ids = append(ids, r.Model.Blocks[0].View.ColumnIDs...)
	ids = append(ids, r.Model.Blocks[1].Blocks[0].View.ColumnIDs...)
	testza.AssertTrue(t, slices.Contains(ids, "cel:toneOf(status.reason)"), ids)
	testza.AssertTrue(t, slices.Contains(ids, "cel:cores(status.mem)"), ids)
	for _, id := range ids {
		testza.AssertTrue(t, slices.Contains(cells, id[len("cel:"):]), id+" is not among the plugin's cells")
	}
}
