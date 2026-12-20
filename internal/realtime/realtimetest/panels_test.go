package realtimetest_test

import (
	"bytes"
	"testing"

	"github.com/MarvinJWendt/testza"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Vilsol/klados/internal/plugin/schema"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// The fake's model is a valid PanelModel, so renderers and the frontend
// store can be tested against it.
func TestEchoModelIsAPanelModel(t *testing.T) {
	c, err := schema.NewCompiler()
	testza.AssertNoError(t, err)
	sch, err := c.Compile(schema.UIModelName)
	testza.AssertNoError(t, err)
	for _, req := range []realtime.PanelRequest{
		{Plugin: "p", Slot: "statusBar", TemplateID: "status", Context: "k0"},
		{Plugin: "p", Slot: "detailTab", TemplateID: "tab", Context: "k0", Target: &realtime.PanelTarget{GVR: "core.v1.pods", Namespace: "a", Name: "web"}},
	} {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(realtimetest.EchoModel(req, 3)))
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, sch.Validate(doc))
	}
}
