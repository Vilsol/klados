package resource_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

func builtin(t *testing.T, gvr string) *resource.Descriptor {
	t.Helper()
	for _, d := range resource.BuiltinDescriptors() {
		if d.GVR() == gvr {
			return d
		}
	}
	t.Fatalf("no built-in descriptor %s", gvr)
	return nil
}

func TestLoadPlanSpec_NilIsTheDefaultPlan(t *testing.T) {
	var s *resource.LoadPlanSpec
	p, err := s.Plan()
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, p.IsDefault())

	p, err = (&resource.LoadPlanSpec{MetadataFirst: resource.LoadPlanNever}).Plan()
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, p.IsDefault(), "an opt-out alone keeps one full step")
}

func TestLoadPlanSpec_FromYAML(t *testing.T) {
	var d resource.Descriptor
	testza.AssertNoError(t, yaml.Unmarshal([]byte(`
group: example.com
version: v1
resource: widgets
columns: []
loadPlan:
  metadataFirst: never
  steps:
    - fieldSelector: spec.tier!=gold
    - fieldSelector: spec.tier=gold
      fidelity: metadata
      cells: {Keys: 1, Ratio: 0.5, Tier: gold, Paid: true}
`), &d))
	testza.AssertEqual(t, resource.LoadPlanNever, d.LoadPlan.MetadataFirst)
	p, err := d.LoadPlan.Plan()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, realtime.LoadPlan{Steps: []realtime.LoadStep{
		{FieldSelector: "spec.tier!=gold", Fidelity: realtime.FidelityFull},
		{FieldSelector: "spec.tier=gold", Fidelity: realtime.FidelityMetadata, Cells: map[string]realtime.Cell{
			"Keys":  realtime.IntCell(1),
			"Ratio": realtime.DoubleCell(0.5),
			"Tier":  realtime.StringCell("gold"),
			"Paid":  realtime.BoolCell(true),
		}},
	}}, p)
	testza.AssertEqual(t, realtime.CellInt, p.Steps[1].Cells["Keys"].Kind(), "an integral number is an IntCell")
}

func TestLoadPlanSpec_Invalid(t *testing.T) {
	cases := map[string]resource.LoadPlanSpec{
		"unknown fidelity": {Steps: []resource.LoadStepSpec{{Fidelity: "partial"}}},
		"no partition": {Steps: []resource.LoadStepSpec{
			{FieldSelector: "type=a"}, {FieldSelector: "type=b", Fidelity: "metadata"},
		}},
		"cells on a full step":  {Steps: []resource.LoadStepSpec{{Cells: map[string]any{"Keys": 1.0}}}},
		"a non-scalar cell":     {Steps: []resource.LoadStepSpec{{Fidelity: "metadata", Cells: map[string]any{"Keys": []any{1.0}}}}},
		"a null cell":           {Steps: []resource.LoadStepSpec{{Fidelity: "metadata", Cells: map[string]any{"Keys": nil}}}},
		"unknown metadataFirst": {MetadataFirst: "sometimes"},
	}
	for name, spec := range cases {
		_, err := spec.Plan()
		testza.AssertNotNil(t, err, name)
	}
}

func TestBuiltinLoadPlans(t *testing.T) {
	for _, d := range resource.BuiltinDescriptors() {
		_, err := d.LoadPlan.Plan()
		testza.AssertNoError(t, err, d.GVR())
	}

	secrets := builtin(t, "core.v1.secrets")
	p, err := secrets.LoadPlan.Plan()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, realtimetest.SecretsPlan(false, realtime.FullSweepAlways), p)
	testza.AssertEqual(t, "", secrets.LoadPlan.MetadataFirst, "Secrets follow the settings")
	keys := false
	for _, c := range secrets.Columns {
		keys = keys || c.ColumnID() == "Keys"
	}
	testza.AssertTrue(t, keys, "the constant cell names a Secrets column")

	events := builtin(t, "core.v1.events")
	testza.AssertEqual(t, resource.LoadPlanNever, events.LoadPlan.MetadataFirst)
	p, err = events.LoadPlan.Plan()
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, p.IsDefault())

	for _, d := range resource.BuiltinDescriptors() {
		if d.GVR() != "core.v1.secrets" && d.GVR() != "core.v1.events" {
			testza.AssertNil(t, d.LoadPlan, d.GVR())
		}
	}
}

// The old list engine reads descriptors as JSON; only the new optional
// field is added, and only where a plan is declared.
func TestLoadPlanSerialization(t *testing.T) {
	pods := builtin(t, "core.v1.pods")
	raw, err := json.Marshal(pods)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(raw), "loadPlan"))

	secrets := builtin(t, "core.v1.secrets")
	raw, err = json.Marshal(secrets.LoadPlan)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"steps":[{"fieldSelector":"type!=helm.sh/release.v1"},{"fieldSelector":"type=helm.sh/release.v1","fidelity":"metadata","cells":{"Keys":1}}]}`, string(raw))
}
