package server

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
)

// G1. What the contract calls malformed (package comment of
// internal/realtime/panels.go: CodeInvalidArgument) must not reach the manager.
func TestReviewGateRefusesMalformedRequests(t *testing.T) {
	g, fake, _, _ := gateFixture()
	cases := map[string]realtime.PanelRequest{}
	r := nodeTab("p", "k1")
	r.Target = &realtime.PanelTarget{GVR: "core.v1.nodes"}
	cases["a detail tab about no object"] = r
	r = nodeTab("p", "k1")
	r.Params = []byte(`{"a":`)
	cases["params that are not JSON"] = r
	r = nodeTab("p", "k1")
	r.Params = []byte(`{"a":1}`)
	cases["params on a detail tab"] = r
	r = nodeTab("p", "k1")
	r.Slot, r.TemplateID, r.Target = "contextMenu", "any", &realtime.PanelTarget{GVR: "not a gvr", Name: "x"}
	cases["a kind that is not a GVR"] = r
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := g.Open(t.Context(), req, func() {})
			if err == nil {
				p.Close()
			}
			testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err))
		})
	}
	opens, _ := fake.Counts()
	t.Logf("%d of %d malformed requests reached the manager", opens, len(cases))
}

// G2. A plugin whose Wasm module degrades becomes errored: a new panel of it is
// refused, so an open one must end. The service announces plugin:error then,
// not plugins:loaded, which is all gatePanels listens to; recheck itself works.
func TestReviewGateRecheckEndsADegradedPluginsPanels(t *testing.T) {
	g, _, _, plugins := gateFixture()
	p, err := g.Open(t.Context(), nodeTab("p", "k1"), func() {})
	testza.AssertNoError(t, err)
	plugins.setStatus("p", plugin.StatusErrored)
	_, err = g.Open(t.Context(), nodeTab("p", "k1"), func() {})
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(err), "a new panel is refused")
	g.recheck()
	testza.AssertNotNil(t, p.Current().Ended)
}
