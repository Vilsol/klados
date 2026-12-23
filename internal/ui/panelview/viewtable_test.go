package panelview

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

type cells map[string]realtime.Cell

func jsonCell(raw string) realtime.Cell { return realtime.JSONCell([]byte(raw)) }

// read is what a column says whose parts are cells that are named like them.
func read(kind, main string, of cells, options string) Said {
	parts, ids := map[string]string{}, slices.Sorted(maps.Keys(of))
	rec := &realtime.Record{UID: "u", Name: "n", Columns: realtime.NewColumnSet(1, ids)}
	for _, id := range ids {
		parts[id] = id
		rec.Cells = append(rec.Cells, of[id])
	}
	spec := map[string]any{"t": kind, "main": main, "parts": parts}
	var opts map[string]any
	if options != "" && json.Unmarshal([]byte(options), &opts) != nil {
		panic(options)
	}
	spec["options"] = opts
	return newViewCell(spec).Read(rec)
}

// The cases of the web's column-cell.test.ts.
func TestViewCell(t *testing.T) {
	s, i, d := realtime.StringCell, realtime.IntCell, realtime.DoubleCell
	badge := read("badge", "badge", cells{"badge": s("Ready"), "tone": s("ok")}, `{"variant":"pill"}`)
	testza.AssertEqual(t, list.Cell{Kind: list.Badge, Text: "Ready", Tone: list.OK}, badge.Cell)
	testza.AssertEqual(t, list.Neutral, read("badge", "badge", cells{"badge": s("Ready"), "tone": s("purple")}, "").Tone)
	testza.AssertTrue(t, read("badge", "badge", cells{"badge": s("Ready")}, `{"variant":"dot"}`).Dot)

	for kind, want := range map[realtime.CellKind]list.Kind{realtime.CellPending: list.Pending, realtime.CellError: list.Failed, realtime.CellUnavailable: list.Unavailable} {
		testza.AssertEqual(t, want, read("text", "text", cells{"text": realtime.StateCell(kind)}, "").Kind)
	}
	for _, empty := range []realtime.Cell{s(""), jsonCell("[]"), jsonCell("null"), jsonCell("{}"), {}} {
		testza.AssertEqual(t, list.Cell{Kind: list.Unavailable, Text: "none"}, read("text", "text", cells{"text": empty}, `{"empty":"none"}`).Cell)
	}
	testza.AssertEqual(t, Said{}, read("text", "text", cells{"text": s("x"), "when": realtime.BoolCell(false)}, ""))

	for _, c := range []struct {
		kind, main, options, want string
		of                        cells
	}{
		{"text", "text", "", "1,250", cells{"text": i(1250)}},
		{"text", "text", "", "a, b", cells{"text": jsonCell(`["a","b"]`)}},
		{"number", "number", "", "1,250 pods", cells{"number": i(1250), "unit": s("pods")}},
		{"number", "number", `{"format":"percent"}`, "50%", cells{"number": d(0.5)}},
		{"number", "number", "", "0.25", cells{"number": d(0.25)}},
		{"quantity", "quantity", `{"unit":"auto"}`, "1.5 GiB", cells{"quantity": s("1536Mi")}},
		{"duration", "duration", `{"precision":2}`, "1h30m", cells{"duration": s("1h30m5s")}},
		{"bool", "bool", `{"labels":["On","Off"]}`, "Off", cells{"bool": realtime.BoolCell(false)}},
		{"progress", "value", "", "75%", cells{"value": i(3), "max": i(4)}},
		{"progress", "progress", "", "100%", cells{"progress": d(1.7)}},
		{"meter", "meter.value", `{"unit":"cpu"}`, "500m / 2 cores", cells{"meter.value": s("500m"), "meter.max": s("2")}},
		{"meter", "meter.value", `{"unit":"count"}`, "3 / 5", cells{"meter.value": i(3), "meter.min": i(1), "meter.max": i(5)}},
		{"labels", "labels", "", "app=web, tier=1", cells{"labels": jsonCell(`{"tier":"1","app":"web"}`)}},
		{"ref", "ref", `{"showKind":true}`, "Node n1", cells{"ref": jsonCell(`{"kind":"Node","name":"n1"}`)}},
		{"a-type-to-come", "x", "", "as text", cells{"x": s("as text")}},
	} {
		testza.AssertEqual(t, c.want, read(c.kind, c.main, c.of, c.options).Text, c.kind)
	}
	testza.AssertEqual(t, float32(0.5), read("meter", "meter.value", cells{"meter.value": i(3), "meter.min": i(1), "meter.max": i(5)}, "").Fraction)
	testza.AssertEqual(t, list.Bad, read("meter", "meter.value", cells{"meter.value": i(95), "meter.max": i(100)}, "").Tone)
	testza.AssertEqual(t, []string{"a", "b", "+1"}, read("chips", "chips", cells{"chips": jsonCell(`["a","b",{"name":"web"}]`)}, `{"max":2}`).Parts)

	for _, wrong := range []Said{
		read("number", "number", cells{"number": s("many")}, ""), read("quantity", "quantity", cells{"quantity": s("1 Gi")}, ""),
		read("ref", "ref", cells{"ref": jsonCell(`{"kind":"Node"}`)}, ""), read("time", "time", cells{"time": s("soon")}, ""),
	} {
		testza.AssertEqual(t, list.Failed, wrong.Kind)
	}
}

// Only what leads somewhere safe is a link, and there is something to copy only
// where the template says so.
func TestWhatACellLeadsTo(t *testing.T) {
	ref := read("ref", "ref", cells{"ref": jsonCell(`{"kind":"Node","name":"n1","gvr":"core.v1.nodes"}`)}, "")
	testza.AssertEqual(t, "n1", ref.Ref.Name)
	testza.AssertTrue(t, ref.Link)
	testza.AssertNil(t, read("ref", "ref", cells{"ref": jsonCell(`{"name":"n1","gvr":"a.v1.b","served":false}`)}, "").Ref)
	testza.AssertEqual(t, "https://klados.dev/", read("link", "link", cells{"link": realtime.StringCell("https://klados.dev/"), "text": realtime.StringCell("Home")}, "").URL)
	testza.AssertEqual(t, "", read("link", "link", cells{"link": realtime.StringCell("javascript:alert(1)")}, "").URL)
	testza.AssertEqual(t, "", read("text", "text", cells{"text": realtime.StringCell("x")}, "").Copy)
	testza.AssertEqual(t, "x", read("text", "text", cells{"text": realtime.StringCell("x")}, `{"copy":true}`).Copy)
}

func viewTableOf(t *testing.T, view, columns string) (*ViewTable, error) {
	t.Helper()
	m, err := Decode([]byte(`{"model":"model/1.0","slot":"detailTab","template":"t","label":"T","blocks":[{"t":"table","k":"0","source":"view","view":{"query":` + view + `},"columns":[` + columns + `],"defaultSort":{"column":"age","desc":true}}]}`))
	testza.AssertNoError(t, err)
	return NewViewTable(m.Blocks[0].(*Block).V.(*model.BlockTable))
}

func TestViewTable(t *testing.T) {
	const columns = `{"id":"name","label":"Name","cell":{"t":"text","main":"text","parts":{"text":"cel:name"}},"sort":"cel:name"},
		{"id":"age","label":"Age","align":"end","width":"s","cell":{"t":"time","main":"time","parts":{"time":"cel:age"}},"sort":"cel:age"},
		{"id":"tags","label":"Tags","hidden":true,"cell":{"t":"chips","main":"chips","parts":{"chips":"cel:tags"}}}`
	v, err := viewTableOf(t, `{"context":"k1","gvr":"core.v1.pods","namespaces":["shop"],"filter":{"cel":"ready","terms":[{"field":"FIELD_LABEL","value":"app=web"},{"field":"FIELD_OWNER_UID","value":"u1"}]}}`, columns)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "core.v1.pods", v.GVR)
	m := NewSession().Memory(Scope{})
	l := v.Layout(v.SortOf(m, "0"))
	testza.AssertEqual(t, realtime.Sort{ColumnID: "age", Descending: true}, l.Sort)
	testza.AssertLen(t, l.Shown, 2)
	testza.AssertTrue(t, l.Shown[0].Pinned)
	testza.AssertEqual(t, list.Column{ID: "age", Title: "Age", Align: resource.AlignRight, Width: 96, Fixed: true, From: v.Cells["age"]}, l.Shown[1])
	testza.AssertTrue(t, l.Hidden[0].Unsorted)

	of := []realtime.FilterTerm{{Field: realtime.FilterLabel, Value: "app=web"}, {Field: realtime.FilterOwnerUID, Value: "u1"}}
	base := backend.Query{Namespaces: []string{"shop"}, Filter: realtime.Filter{CEL: "ready", Terms: of}}
	testza.AssertEqual(t, base, v.Query)
	base.Sort = realtime.Sort{ColumnID: "cel:age", Descending: true}
	base.Filter.Terms = append(slices.Clone(of), realtime.FilterTerm{Field: realtime.FilterName, Value: "web"})
	testza.AssertEqual(t, base, v.Ask(l.Sort, realtime.Filter{Terms: base.Filter.Terms[2:]}))
	testza.AssertLen(t, v.Query.Filter.Terms, 2)

	_, err = viewTableOf(t, `{"gvr":"core.v1.pods","filter":{"terms":[{"field":"FIELD_TO_COME","value":"x"}]}}`, columns)
	testza.AssertNotNil(t, err)
}

func TestLiveTimesInAViewTable(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	text, until := Live(now.Add(-90*time.Second), now, true, 2)
	testza.AssertEqual(t, "1m30s", text)
	testza.AssertEqual(t, now.Add(time.Second), until)
	text, until = Live(now.Add(-time.Second), now, false, 2)
	testza.AssertEqual(t, "0s", text)
	testza.AssertTrue(t, until.IsZero())
}
