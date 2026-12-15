package plugins

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

func find(t *testing.T, rs []Resolved, name string) tmpl.View {
	t.Helper()
	for _, r := range rs {
		if r.Name == name {
			return r.View
		}
	}
	t.Fatalf("no entry %s", name)
	return tmpl.View{}
}

func TestGalleryResolvesWithoutDiagnostics(t *testing.T) {
	rs, err := ResolveAll()
	testza.AssertNoError(t, err)
	testza.AssertLen(t, rs, 13)
	for _, r := range rs {
		testza.AssertLen(t, r.Diags, 0, r.Name)
		testza.AssertEqual(t, "", r.View.Error, r.Name)
	}

	cert := find(t, rs, "cert-manager-ui.certificate-status")
	renew := lastActions(cert)[0]
	testza.AssertEqual(t, "renew", renew.Command)
	testza.AssertTrue(t, renew.Mutates)
	testza.AssertFalse(t, renew.Disabled)
	testza.AssertContains(t, renew.Confirm, "Renew certificate shop-tls?")

	ro := lastActions(find(t, rs, "cert-manager-ui.certificate-status.read-only"))[0]
	testza.AssertEqual(t, tmpl.ReadOnlyReason, ro.DisabledReason)
	issuing := lastActions(find(t, rs, "cert-manager-ui.certificate-status.issuing"))[0]
	testza.AssertEqual(t, "A renewal is already in progress", issuing.DisabledReason)

	flux := find(t, rs, "flux-ui.kustomization-status")
	var inv *tmpl.VTable
	for _, b := range flux.Blocks {
		if b.Table != nil && strings.HasPrefix(b.Table.Title, "Inventory") {
			inv = b.Table
		}
	}
	testza.AssertEqual(t, 260, inv.Total)
	testza.AssertLen(t, inv.Rows, tmpl.MaxRows)
	testza.AssertTrue(t, inv.Truncated)
	testza.AssertEqual(t, &tmpl.VRef{Group: "apps", Kind: "Deployment", Namespace: "shop", Name: "svc-000"}, inv.Rows[0].Cells[1].Ref)

	cell := find(t, rs, "node-annotator.taints")
	testza.AssertEqual(t, tmpl.VValue{Kind: tmpl.KindBadge, Text: "2 taints", Tone: tmpl.ToneError, Tooltip: "Ready"}, *cell.Value)
}

func lastActions(v tmpl.View) []tmpl.VAction {
	for i := len(v.Blocks) - 1; i >= 0; i-- {
		if v.Blocks[i].Type == "actions" {
			return v.Blocks[i].Actions
		}
	}
	return nil
}

// Every expression a per-object template evaluates against its own object
// compiles in the realtime Projector as it stands, so the product can
// compute it at ingest as a `cel:` cell of the object watch.
func TestObjectExpressionsAreProjectorCells(t *testing.T) {
	es, err := Gallery()
	testza.AssertNoError(t, err)
	n := 0
	for _, e := range es {
		for _, expr := range e.T.ObjectExprs() {
			n++
			testza.AssertNoError(t, projection.CheckExpr(expr), e.Name+": "+expr)
		}
	}
	testza.AssertGreater(t, n, 40)
}

// BenchmarkEvaluate is the cost of one evaluation of each gallery entry.
// flux-ui.kustomization-status holds the 200-row table (inventory, 4
// columns, capped from 260) and a 2-row conditions table.
func BenchmarkEvaluate(b *testing.B) {
	es, err := Gallery()
	if err != nil {
		b.Fatal(err)
	}
	for _, e := range es {
		if e.Variant != "" {
			continue
		}
		b.Run(e.Name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				e.T.Evaluate(e.Env)
			}
		})
	}
}
