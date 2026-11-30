package realtime_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

func step(sel string, f realtime.Fidelity) realtime.LoadStep {
	return realtime.LoadStep{FieldSelector: sel, Fidelity: f}
}

func TestValidatePlan(t *testing.T) {
	full, meta := realtime.FidelityFull, realtime.FidelityMetadata
	first := &realtime.LoadStep{Fidelity: meta}
	keys := map[string]realtime.Cell{"Keys": realtime.IntCell(1)}
	valid := []realtime.LoadPlan{
		realtime.DefaultPlan(),
		{Steps: []realtime.LoadStep{step("", meta)}},
		{Steps: []realtime.LoadStep{step("type!=h", full), {FieldSelector: "type=h", Fidelity: meta, Cells: keys}}},
		{Steps: []realtime.LoadStep{step("type=a", full), step("type!=a,type!=b", full), step("type=b", meta)}},
		{First: first, Steps: []realtime.LoadStep{step("", full)}, FullSweep: realtime.FullSweepOnDemand},
		{First: first, Steps: []realtime.LoadStep{step("type!=h", full), step("type=h", meta)}, FullSweep: realtime.FullSweepAuto},
	}
	for _, p := range valid {
		testza.AssertNoError(t, realtime.ValidatePlan(p), p)
	}
	invalid := map[string]realtime.LoadPlan{
		"no steps":              {},
		"too many steps":        {Steps: make([]realtime.LoadStep, realtime.MaxLoadSteps+1)},
		"no fidelity":           {Steps: []realtime.LoadStep{step("", realtime.FidelityNone)}},
		"one step, a selector":  {Steps: []realtime.LoadStep{step("type=a", full)}},
		"overlap":               {Steps: []realtime.LoadStep{step("", full), step("type=a", meta)}},
		"no != step":            {Steps: []realtime.LoadStep{step("type=a", full), step("type=b", meta)}},
		"two != steps":          {Steps: []realtime.LoadStep{step("type!=a", full), step("type=a", meta), step("type!=b", full)}},
		"!= misses a value":     {Steps: []realtime.LoadStep{step("type=a", full), step("type=b", full), step("type!=a", meta)}},
		"!= excludes extra":     {Steps: []realtime.LoadStep{step("type=a", full), step("type!=a,type!=c", meta)}},
		"two fields":            {Steps: []realtime.LoadStep{step("type=a", full), step("spec.x!=a", meta)}},
		"repeated value":        {Steps: []realtime.LoadStep{step("type=a", full), step("type=a", meta), step("type!=a", full)}},
		"==":                    {Steps: []realtime.LoadStep{step("type==a", full), step("type!=a", meta)}},
		"escapes":               {Steps: []realtime.LoadStep{step(`type=a\,b`, full), step(`type!=a\,b`, meta)}},
		"cells on a full step":  {Steps: []realtime.LoadStep{{Fidelity: full, Cells: keys}}},
		"derived cell id":       {Steps: []realtime.LoadStep{{Fidelity: meta, Cells: map[string]realtime.Cell{"sort:Keys": realtime.IntCell(1)}}}},
		"state cell":            {Steps: []realtime.LoadStep{{Fidelity: meta, Cells: map[string]realtime.Cell{"Keys": realtime.StateCell(realtime.CellPending)}}}},
		"first without full":    {First: first, Steps: []realtime.LoadStep{step("", meta)}},
		"first with a selector": {First: &realtime.LoadStep{FieldSelector: "type=a", Fidelity: meta}, Steps: []realtime.LoadStep{step("", full)}},
		"full first":            {First: &realtime.LoadStep{Fidelity: full}, Steps: []realtime.LoadStep{step("", full)}},
		"on demand, no first":   {Steps: []realtime.LoadStep{step("", full)}, FullSweep: realtime.FullSweepOnDemand},
	}
	for name, p := range invalid {
		testza.AssertNotNil(t, realtime.ValidatePlan(p), name)
	}
	cells := map[string]realtime.Cell{}
	for i := range realtime.MaxStepCells + 1 {
		cells[string(rune('a'+i))] = realtime.IntCell(1)
	}
	testza.AssertNotNil(t, realtime.ValidatePlan(realtime.LoadPlan{Steps: []realtime.LoadStep{{Fidelity: meta, Cells: cells}}}))
}

func TestSelectorFillsAndPartial(t *testing.T) {
	testza.AssertEqual(t, map[string]string{"type": "helm.sh/release.v1"}, realtime.SelectorFills("type=helm.sh/release.v1"))
	testza.AssertEqual(t, map[string]string{"type": "a"}, realtime.SelectorFills("type=a,metadata.name=x,phase!=b"))
	testza.AssertEqual(t, map[string]string{}, realtime.SelectorFills("type!=a"))
	testza.AssertEqual(t, map[string]string{}, realtime.SelectorFills("bad"))
	testza.AssertNil(t, realtime.PartialFor(step("type=a", realtime.FidelityFull), true))
	p := realtime.PartialFor(realtime.LoadStep{FieldSelector: "type=a", Fidelity: realtime.FidelityMetadata, Cells: map[string]realtime.Cell{"Keys": realtime.IntCell(1)}}, false)
	testza.AssertEqual(t, []string{"type"}, p.Fields)
	testza.AssertEqual(t, realtime.IntCell(1), p.Cells["Keys"])
	testza.AssertFalse(t, p.Upgrades)
}

func TestVisible(t *testing.T) {
	full, meta := realtime.FidelityFull, realtime.FidelityMetadata
	e := func(role realtime.StepRole, f realtime.Fidelity, rv string, seq uint64) realtime.Entry {
		return realtime.Entry{Role: role, Fidelity: f, ResourceVersion: rv, Seq: seq}
	}
	cases := []struct {
		name    string
		entries []realtime.Entry
		want    int
	}{
		{"none", nil, -1},
		{"higher fidelity beats a newer version", []realtime.Entry{e(realtime.RoleFirst, meta, "9", 1), e(realtime.RoleStep, full, "5", 2)}, 1},
		{"a step beats the first sweep", []realtime.Entry{e(realtime.RoleFirst, meta, "9", 2), e(realtime.RoleStep, meta, "5", 1)}, 1},
		{"the first sweep beats a retiring step", []realtime.Entry{e(realtime.RoleRetiring, meta, "9", 3), e(realtime.RoleFirst, meta, "5", 1)}, 1},
		{"then the newer version", []realtime.Entry{e(realtime.RoleStep, full, "10", 1), e(realtime.RoleStep, full, "9", 2)}, 0},
		{"unparsable versions tie, the later step wins", []realtime.Entry{e(realtime.RoleStep, full, "x", 2), e(realtime.RoleStep, full, "9", 1)}, 0},
		{"hidden entries are skipped", []realtime.Entry{{Role: realtime.RoleStep, Fidelity: full, ResourceVersion: "5", Hidden: true}, e(realtime.RoleFirst, meta, "9", 1)}, 1},
		{"all hidden", []realtime.Entry{{Fidelity: full, Hidden: true}}, -1},
	}
	for _, tc := range cases {
		testza.AssertEqual(t, tc.want, realtime.Visible(tc.entries), tc.name)
	}
	testza.AssertEqual(t, -1, realtime.CompareResourceVersions("9", "10"))
	testza.AssertEqual(t, 0, realtime.CompareResourceVersions("9", ""))
}

func TestCombineSteps(t *testing.T) {
	one := realtime.Status{State: realtime.StateSyncing, Message: "m", Synced: 3, Loaded: 3, Expected: 10}
	testza.AssertEqual(t, one, realtime.CombineSteps([]realtime.Status{one}, []realtime.Status{one}))
	live := realtime.Status{State: realtime.StateLive}
	got := realtime.CombineSteps([]realtime.Status{live, one}, []realtime.Status{{Loaded: 4}, one})
	testza.AssertEqual(t, realtime.Status{State: realtime.StateSyncing, Message: "m", Synced: 3, Loaded: 7, Expected: 14}, got)
	testza.AssertEqual(t, realtime.Status{State: realtime.StateForbidden, Message: "no"},
		realtime.CombineSteps([]realtime.Status{live, {State: realtime.StateForbidden, Message: "no"}}, nil))
	testza.AssertTrue(t, realtime.StepDone(realtime.StateForbidden))
	testza.AssertFalse(t, realtime.StepDone(realtime.StateError))
}
