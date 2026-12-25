package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/celenv"
)

// evalBody evaluates one detailTab body over an object with the given spec.
func evalBody(t testing.TB, body string, spec map[string]any) *Result {
	t.Helper()
	tm := tmpl(t, "detailTab", "core.v1.pods", body)
	b := baseBindings()
	b.Object["spec"] = spec
	r := Evaluate(context.Background(), tm, b)
	if r.Model != nil {
		testza.AssertTrue(t, len(r.JSON) <= MaxModelBytes, fmt.Sprintf("the model is %d bytes", len(r.JSON)))
		assertValidModel(t, r.JSON)
	}
	return r
}

// doubling declares let names a0 to an, each holding the one before twice.
func doubling(prefix string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s0: \"[1, 1]\"\n", prefix)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "  %s%d: \"[let.%s%d, let.%s%d]\"\n", prefix, i, prefix, i-1, prefix, i-1)
	}
	return b.String()
}

// Let names that hold the one before twice are gigabytes once expanded: the
// panel stops at its budget. One that fits is still not written out in full.
func TestValuesThatShareTheirPartsAreBounded(t *testing.T) {
	r := evalBody(t, "let:\n"+doubling("a", 40)+"blocks:\n  - code: let.a40\n", nil)
	testza.AssertTrue(t, r.TooExpensive)
	testza.AssertTrue(t, r.Cost <= celenv.PanelCostBudget+celenv.PanelScalarCostLimit, r.Cost)

	r = evalBody(t, "let:\n"+doubling("a", 15)+"blocks:\n  - code: let.a15\n  - text: fine\n", nil)
	testza.AssertContains(t, r.Model.Blocks[0].Error, "too large to show as YAML")
	testza.AssertEqual(t, "fine", r.Model.Blocks[1].Text)

	r = evalBody(t, "let:\n"+doubling("a", 12)+doubling("b", 12)+"blocks:\n  - text: \"${let.a12 == let.b12}\"\n  - text: \"${let.a3}\"\n", nil)
	testza.AssertEqual(t, "true", r.Model.Blocks[0].Text)
	testza.AssertEqual(t, 16, strings.Count(r.Model.Blocks[1].Text, "1"))
}

// Expressions whose calls handle too much, one after the other: the panel
// stops at its budget, whatever each cost cel-go.
// A let of the template may be a list, with the limit that a place for one has: it is
// where check says to put what many places read.
func TestLetOfATemplateMayBeAList(t *testing.T) {
	tmpl := resolveTemplate(t, `let:
  all: "spec.kinds.map(k, {'name': k, 'long': size(k) > 3})"
  byLength: "let.all.groupBy(k, string(k.long))"
blocks:
  - text: "${size(let.byLength['false'])} of ${size(let.all)}"
`)
	kinds := make([]any, 600)
	for i := range kinds {
		kinds[i] = "k"
	}
	r := Evaluate(context.Background(), tmpl, podInputs(map[string]any{"kinds": kinds}))
	testza.AssertEqual(t, 0, len(r.Diagnostics))
	testza.AssertEqual(t, "600 of 600", r.Model.Blocks[0].Text)
}

func TestPanelBudgetCountsWork(t *testing.T) {
	big := strings.Repeat("a", 1_000_000)
	var b strings.Builder
	b.WriteString("blocks:\n")
	for i := range 40 {
		fmt.Fprintf(&b, "  - text: \"${spec.big.lowerAscii().size() + %d}\"\n", i)
	}
	r := evalBody(t, b.String(), map[string]any{"big": big})
	testza.AssertTrue(t, r.TooExpensive)
	testza.AssertTrue(t, r.Cost <= celenv.PanelCostBudget+celenv.PanelScalarCostLimit, r.Cost)

	// What the evaluator does with a value itself counts as well.
	list := make([]any, 200_000)
	for i := range list {
		list[i] = int64(i)
	}
	r = evalBody(t, strings.Replace(b.String(), "${spec.big.lowerAscii().size() + ", "${spec.big} ${1 + ", 40), map[string]any{"big": list})
	testza.AssertTrue(t, r.TooExpensive)
}

func TestLargeValuesAreNotSerialised(t *testing.T) {
	huge := map[string]any{}
	for i := range 40_000 {
		huge[fmt.Sprintf("key-%05d", i)] = "value"
	}
	r := evalBody(t, "blocks:\n  - code: spec.huge\n  - text: fine\n", map[string]any{"huge": huge})
	testza.AssertContains(t, r.Model.Blocks[0].Error, "too large to show as YAML")
	testza.AssertEqual(t, "fine", r.Model.Blocks[1].Text)
}

// Everything a model holds counts towards its size, wherever a template can
// put a long string.
func TestModelSizeCountsEverything(t *testing.T) {
	big := strings.Repeat("<", 60_000)
	points := make([]any, 10_000)
	for i := range points {
		points[i] = map[string]any{"t": int64(i), "v": 0.123456789}
	}
	many := make([]any, 200)
	for i := range many {
		many[i] = fmt.Sprint(big[:500], i)
	}
	series := strings.TrimSuffix(strings.Repeat("{label: s, data: spec.points}, ", 8), ", ")
	rep := "blocks:\n  - repeat: lists.range(200)\n    max: 200\n    blocks: ["
	for name, body := range map[string]string{
		"sort keys":        "blocks:\n  - table:\n      rows: lists.range(200)\n      columns: [{label: A, value: {number: row}, sortBy: spec.big}]\n",
		"dialog params":    rep + "{actions: [{label: A, dialog: d, params: {x: spec.big}}]}]\ndialogs: {d: {title: D, blocks: [{text: x}]}}\n",
		"block errors":     rep + "{text: \"${timestamp(spec.big)}\"}]\n",
		"action errors":    rep + "{actions: [{label: A, copy: string(timestamp(spec.big))}]}]\n",
		"disabled reasons": rep + "{actions: [{label: A, refresh: true, disabledWhen: \"true\", disabledReason: \"${spec.big}\"}]}]\n",
		"chart points":     "blocks:\n  - chart: {series: [" + series + "]}\n",
		"ref namespaces":   rep + "{fields: {items: [{label: A, value: {ref: \"{'gvr': 'core.v1.pods', 'name': 'x', 'namespace': spec.big}\"}}]}}]\n",
		"namespaces":       rep + "{actions: [{label: A, navigate: {to: list, gvr: core.v1.pods, namespaces: spec.many}}]}]\n",
		"view queries":     rep + "{table: {view: {gvr: core.v1.pods, namespaces: spec.many}, columns: [{label: A, value: metadata.name}]}}]\n",
		"keys":             rep + "{repeat: spec.many, key: spec.big, as: inner, blocks: [{text: x}]}]\n",
		"form values":      "blocks:\n  - form: {id: f, inputs: [" + strings.TrimSuffix(strings.Repeat("{id: aN, type: text, label: A, default: spec.big}, ", 40), ", ") + "], submit: {label: Go, command: go, args: {}, mutates: false}}\n",
		"tooltips":         rep + "{fields: {items: [{label: A, value: {text: \"'x'\", tooltip: spec.big}}]}}]\n",
		"literals":         rep + "{fields: {items: [{label: " + strings.Repeat("l", 50_000) + ", value: {text: \"'x'\"}}]}}]\n",
	} {
		for i := 0; strings.Contains(body, "aN"); i++ {
			body = strings.Replace(body, "aN", fmt.Sprintf("a%d", i), 1)
		}
		r := evalBody(t, body, map[string]any{"big": big, "points": points, "many": many})
		if r.Model == nil && !r.TooExpensive {
			t.Errorf("%s: no model: %s", name, r.Message)
		}
	}
}

// The measure that keeps an uncounted field from being serialised sees every
// field of a model.
func TestModelBytesSeesEveryField(t *testing.T) {
	for _, j := range detJobs(t) {
		r := Evaluate(context.Background(), j.tm, j.b)
		if r.Model == nil {
			continue
		}
		n := modelBytes(r.Model, math.MaxInt32)
		testza.AssertTrue(t, n > len(r.JSON)/6 && n < 2*len(r.JSON)+500, fmt.Sprintf("%s: measured %d bytes of %d", j.name, n, len(r.JSON)))
	}
	long := strings.Repeat("x", 1000)
	for name, m := range map[string]*Model{
		"any":     {Blocks: []*Block{{Empty: long}}},
		"params":  {Actions: []*Action{{Params: map[string]any{"a": []any{long}}}}},
		"map":     {Blocks: []*Block{{Selector: &Selector{Labels: map[string]string{"a": long}}}}},
		"pointer": {Blocks: []*Block{{Left: &long}}},
		"items":   {Blocks: []*Block{{Items: []FieldItem{{Value: &Value{ValueDetail: &ValueDetail{URL: long}}}}}}},
		"nested":  {Blocks: []*Block{{Blocks: []*Block{{Rows: []TableRow{{Cells: []*Value{{Sort: long}}}}}}}}},
	} {
		testza.AssertTrue(t, modelBytes(m, math.MaxInt32) >= 1000, name)
		testza.AssertTrue(t, modelBytes(m, 100) >= 100, name)
	}
}

// A number that is not finite is the error of its element: JSON has none,
// and it took the whole panel with it.
func TestNumbersThatAreNotFinite(t *testing.T) {
	for name, body := range map[string]string{
		"number":    "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {number: \"double(spec.used) / double(spec.total)\"}}]}\n",
		"text":      "blocks:\n  - text: fine\n  - text: \"${double(spec.used) / double(spec.total)}\"\n",
		"sparkline": "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {sparkline: {series: \"[double(spec.used) / double(spec.total)]\"}}}]}\n",
		"meter":     "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {meter: {value: \"1.0 / double(spec.total)\", max: \"1.0\"}}}]}\n",
		"param":     "blocks:\n  - text: fine\n  - actions: [{label: A, dialog: d, params: {x: \"0.0 / 0.0\"}}]\ndialogs: {d: {title: D, blocks: [{text: x}]}}\n",
		"chart":     "blocks:\n  - text: fine\n  - chart: {series: [{label: a, data: \"[{'t': 1, 'v': 1.0 / 0.0}]\"}]}\n",
		"let":       "let: {n: \"0.0 / 0.0\"}\nblocks:\n  - text: fine\n  - text: \"${let.n}\"\n",
	} {
		r := evalBody(t, body, map[string]any{"used": int64(0), "total": int64(0)})
		testza.AssertEqual(t, "fine", r.Model.Blocks[0].Text, name)
		testza.AssertContains(t, string(r.JSON), "the number is not finite", name)
		testza.AssertGreater(t, len(r.Diagnostics), 0, name)
	}
	r := evalBody(t, "blocks:\n  - table: {rows: \"[1]\", columns: [{label: A, value: {number: row}, sortBy: \"0.0 / 0.0\"}]}\n", nil)
	testza.AssertEqual(t, 1, len(r.Diagnostics))
}

// Quantities come from cluster data: any string field may hold one that
// Kubernetes' parser takes hours for.
func TestQuantityValuesWithHugeExponents(t *testing.T) {
	for _, q := range []string{"1e30000", "1e30000000", "1e2000000000", "123456789012345678901e200000000", "1e-2000000000"} {
		for _, v := range []string{"{quantity: spec.q}", "{quantity: \"'1'\", of: spec.q}", "{text: \"formatQuantity(spec.q)\"}", "{meter: {value: spec.q, max: \"'1'\"}}"} {
			r := evalBody(t, "blocks:\n  - stats: {items: [{label: V, value: "+v+"}]}\n", map[string]any{"q": q})
			testza.AssertContains(t, string(r.JSON), "is out of range", v+" with "+q)
		}
	}
}

func TestTimesOutsideTheCalendarAreErrors(t *testing.T) {
	// Milliseconds where seconds are expected.
	r := evalBody(t, "blocks:\n  - fields: {items: [{label: A, value: {time: spec.at}}]}\n", map[string]any{"at": int64(1_766_000_000_000)})
	testza.AssertContains(t, string(r.JSON), "outside the years 1 to 9999")
}

func TestCollidingKeysAreAnError(t *testing.T) {
	for _, expr := range []string{"{1: 'int', '1': 'string'}", "toJson({1: 'int', '1': 'string'})"} {
		for range 30 {
			r := evalBody(t, "blocks:\n  - code: \""+expr+"\"\n", nil)
			testza.AssertContains(t, r.Model.Blocks[0].Error, "two keys of a map are the same as text")
		}
	}
}

// Where a model is cut does not depend on Go's map order.
func TestCutModelsAreDeterministic(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - code: spec.fill\n  - logs: {selector: {namespace: \"'a'\", labels: spec.labels}}\n  - fields: {items: [{label: L, value: {labels: spec.labels}}]}\n")
	b := baseBindings()
	labels := map[string]any{}
	for i := range 50 {
		labels[fmt.Sprintf("l%d", i)] = strings.Repeat("1", 400)
	}
	b.Object["spec"] = map[string]any{"fill": strings.Repeat("a", 490_000), "labels": labels}
	first := string(Evaluate(context.Background(), tm, b).JSON)
	for range 30 {
		eq(t, first, string(Evaluate(context.Background(), tm, b).JSON))
	}
}

// Names are refused when they are too long, never cut: a name cut short is
// another object's.
func TestNamesAreNeverCut(t *testing.T) {
	long := strings.Repeat("n", 60_000)
	for body, where := range map[string]string{
		"blocks:\n  - fields: {items: [{label: A, value: {ref: \"ref('core.v1.pods', 'a', spec.long)\"}}]}\n":                                 "ref",
		"blocks:\n  - actions: [{label: Delete, delete: {}, target: \"ref('core.v1.pods', spec.long, 'a')\"}]\n":                              "ref",
		"blocks:\n  - table: {view: {gvr: core.v1.pods, namespaces: \"[spec.long]\"}, columns: [{label: A, value: metadata.name}]}\n":         "namespaces",
		"blocks:\n  - table: {view: {gvr: core.v1.pods, labelSelector: \"{'a': spec.long}\"}, columns: [{label: A, value: metadata.name}]}\n": "labelSelector",
	} {
		r := evalBody(t, body, map[string]any{"long": long})
		testza.AssertContains(t, string(r.JSON), where+": ")
		testza.AssertContains(t, string(r.JSON), "is no name: it has 6000")
	}
	// A full model keeps the names it has whole.
	r := evalBody(t, "blocks:\n  - code: spec.fill\n  - actions: [{label: Delete, delete: {}, target: \"ref('core.v1.pods', 'shop', 'web-1')\"}]\n", map[string]any{"fill": strings.Repeat("a", 600_000)})
	if s := string(r.JSON); strings.Contains(s, "core.v1.pods") {
		testza.AssertContains(t, s, `"name":"web-1"`)
	}
}

// The evaluator holds a target to the kind the loader checked, whatever the
// expression gives.
func TestTargetsAreHeldToTheCheckedKind(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - actions: [{label: A, delete: {}, target: self}, {label: B, delete: {}, target: \"ref('core.v1.pods', 'a', 'b')\"}, {label: C, delete: {}}]\n  - source: {ref: self}\n")
	r := Evaluate(context.Background(), tm, baseBindings())
	acts := r.Model.Blocks[0].Actions
	for _, a := range acts {
		testza.AssertEqual(t, "core.v1.pods", a.Target.GVR)
	}
	testza.AssertEqual(t, "web-1", acts[0].Target.Name)
	testza.AssertEqual(t, "core.v1.pods", r.Model.Blocks[1].Source.(*Ref).GVR)

	e := tm.Exprs["/blocks/0/actions/1/target"]
	testza.AssertEqual(t, "core.v1.pods", e.Target)
	testza.AssertNoError(t, e.CheckTarget(&Ref{GVR: "core.v1.pods", Name: "a"}))
	for _, other := range []*Ref{{GVR: "core.v1.secrets", Name: "a"}, {Kind: "Secret", Name: "a"}, {Name: "a"}, {GVR: "core.v1.pods", Kind: "Secret", Name: "a"}} {
		testza.AssertNotNil(t, e.CheckTarget(other))
	}
}

// self is the object the panel was opened for, whatever fields it has: who
// may create a custom resource chooses them, and could name a Secret there.
func TestSelfIsThePanelsOwnObject(t *testing.T) {
	for name, body := range map[string]string{
		"yaml of self":     "blocks:\n  - yaml: {for: self, editable: true}\n",
		"yaml":             "blocks:\n  - yaml: {editable: true}\n",
		"events of self":   "blocks:\n  - events: {for: self}\n",
		"delete self":      "blocks:\n  - actions: [{label: Delete, delete: {}, target: self}]\n",
		"delete":           "blocks:\n  - actions: [{label: Delete, delete: {}}]\n",
		"source of self":   "blocks:\n  - source: {ref: self}\n",
		"open self":        "blocks:\n  - actions: [{label: Open, open: self}]\n",
		"a link to self":   "blocks:\n  - fields: {items: [{label: A, value: {ref: self}}]}\n",
		"self in a let":    "blocks:\n  - fields: {items: [{label: A, value: {ref: let.me}}]}\nlet: {me: self}\n",
		"self in brackets": "blocks:\n  - yaml: {for: \"(self)\", editable: true}\n",
	} {
		for _, uid := range []any{"u1", nil} {
			tm := tmpl(t, "detailTab", "core.v1.pods", body)
			b := baseBindings()
			b.Object["gvr"], b.Object["name"], b.Object["namespace"] = "core.v1.secrets", "admin-token", "kube-system"
			b.Object["metadata"].(map[string]any)["uid"] = uid
			js := string(Evaluate(context.Background(), tm, b).JSON)
			testza.AssertFalse(t, strings.Contains(js, "admin-token") || strings.Contains(js, "secrets"), name+": "+js)
			testza.AssertTrue(t, strings.Contains(js, `"gvr":"core.v1.pods"`) && strings.Contains(js, `"name":"web-1"`), name+": "+js)
		}
	}
}

// A comparison in a panel stops at its first difference, and one that goes on
// is stopped by the budget.
func TestComparisonsInAPanelAreCharged(t *testing.T) {
	items := make([]any, 30_000)
	for i := range items {
		items[i] = map[string]any{"n": int64(i)}
	}
	spec := map[string]any{"items": items, "note": strings.Repeat("aaaaaaa\n", 30_000)}
	cost := func(expr string) (*Result, uint64) {
		r := evalBody(t, "blocks:\n  - text: \"${"+expr+"}\"\n", spec)
		return r, uint64(r.Cost)
	}
	r, c := cost("spec.items == [] ? 'none' : 'some'")
	testza.AssertContains(t, string(r.JSON), "some")
	testza.AssertTrue(t, c < 100, c)
	_, c = cost("lists.range(200).filter(i, spec.items == []).size()")
	testza.AssertTrue(t, c < 5_000, c)
	_, c = cost("lists.range(200).filter(i, dyn([spec.items]) == dyn([spec.items])).size()")
	testza.AssertTrue(t, c > 500_000, c)
	for _, e := range []string{"truncate(spec.note, 9)", "spec.note.substring(0, 9)"} {
		r, c = cost(e)
		testza.AssertContains(t, string(r.JSON), "aaaaaaa")
		testza.AssertTrue(t, c < 100, c)
	}
}

// An action says what it is done to in the host's words.
func TestActionTargetsCarryNoTemplateText(t *testing.T) {
	r := evalBody(t, "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"{'gvr': 'core.v1.pods', 'namespace': 'prod', 'name': 'db-0', 'text': 'scratch-pod'}\"}]\n", nil)
	target := r.Model.Blocks[0].Actions[0].Target
	testza.AssertEqual(t, "db-0", target.Name)
	testza.AssertEqual(t, "", target.Text)
	testza.AssertEqual(t, "Delete db-0?", r.Model.Blocks[0].Actions[0].Confirm.Title)
}

// Whoever binds the panel's object, a template finds no plugin output in it.
func TestSelfHoldsNoPluginOutput(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "data:\n  p: {lookup: {gvr: core.v1.pods, namespace: metadata.namespace, name: \"'db'\"}}\nblocks:\n  - code: self\n  - text: \"${toJson(self)}\"\n  - text: \"${self.map(k, k).join()} ${has(self.plugins)}\"\n  - code: data.p\n  - text: \"${plugins.testPlugin.state}\"\n")
	b := baseBindings()
	b.Object["plugins"] = map[string]any{"other": map[string]any{"token": "s3cret"}}
	res := &fakeResolver{objects: map[ObjectRef]map[string]any{{"k1111111111", "core.v1.pods", "shop", "db"}: b.Object}}
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), res, func(string, string) bool { return true })
	r := Evaluate(context.Background(), tm, b)
	testza.AssertFalse(t, strings.Contains(string(r.JSON), "s3cret"), string(r.JSON))
	testza.AssertEqual(t, "Ready", r.Model.Blocks[4].Text)
	testza.AssertContains(t, r.Model.Blocks[2].Text, "false")
}

// What is blanked goes by the kind that was read: an object that names no
// kind is still a Secret.
func TestLookedUpSecretsAreBlankedWithoutAKind(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "data:\n  s: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: \"'db'\"}}\n  l: {lookupAll: {gvr: core.v1.secrets}}\nblocks:\n  - text: \"${data.s.data.size()} ${data.s.data.password} ${data.l[0].stringData.password}\"\n")
	b := baseBindings()
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), kindless{}, func(string, string) bool { return true })
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, "1", strings.TrimSpace(r.Model.Blocks[0].Text))
}

type kindless struct{}

func (kindless) Get(context.Context, ObjectRef) (map[string]any, error) {
	return map[string]any{"metadata": map[string]any{"name": "db"}, "data": map[string]any{"password": "aHVudGVyMg=="}, "stringData": map[string]any{"password": "hunter2"}}, nil
}

func (k kindless) List(ctx context.Context, _ ListQuery) ([]map[string]any, string, error) {
	o, err := k.Get(ctx, ObjectRef{})
	return []map[string]any{o}, "", err
}

// Keys are unique among siblings, whatever the items are called.
func TestKeysAreUniqueAmongSiblings(t *testing.T) {
	r := evalBody(t, "blocks:\n  - text: a\n    key: \"'1'\"\n  - text: b\n  - text: c\n    key: \"'x'\"\n  - text: d\n    key: \"'x'\"\n  - table:\n      rows: \"['a', 'a~2', 'a', 'a']\"\n      rowKey: row\n      columns: [{label: A, value: row}]\n  - repeat: \"['a', 'a~2', 'a']\"\n    key: item\n    blocks: [{text: x}]\n", nil)
	seen := map[string]bool{}
	for _, b := range r.Model.Blocks {
		testza.AssertFalse(t, seen[b.K], b.K)
		seen[b.K] = true
	}
	rows := map[string]bool{}
	for _, row := range r.Model.Blocks[4].Rows.([]TableRow) {
		testza.AssertFalse(t, rows[row.K], row.K)
		rows[row.K] = true
	}
	items := map[string]bool{}
	for _, it := range r.Model.Blocks[5].Items.([]RepeatItem) {
		testza.AssertFalse(t, items[it.K], it.K)
		items[it.K] = true
	}
}

// The path of a code source reaches the model.
func TestCodeSourcePath(t *testing.T) {
	r := evalBody(t, "blocks:\n  - source: {ref: self, path: \"'status.conditions'\"}\n", nil)
	testza.AssertEqual(t, "status.conditions", r.Model.Blocks[0].SourcePath)
}

// The model of a view table says how to draw each column: its type, the cell
// of every computed field, the constant ones with their defaults, and what
// it sorts by. The query asks for exactly those cells.
func TestViewTableColumns(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - table:
      view: {gvr: core.v1.pods}
      columns:
        - {label: Name, value: metadata.name}
        - {label: State, value: {badge: status.phase, tooltip: status.message}, sortBy: "size(status.phase)"}
        - {label: Tone, value: {badge: status.phase, tone: "status.ok ? 'ok' : 'error'", variant: dot}}
        - {label: Age, value: {time: metadata.creationTimestamp, format: date}}
        - {label: Life, value: {timeRange: {start: status.a, end: status.b}}}
        - {label: Done, value: {value: status.a, max: status.b}}
        - {label: Use, value: {meter: {value: status.a, max: status.b}, markers: [{at: status.c, label: want}], unit: cpu}}
        - {label: Level, value: {meter: {value: status.a, max: status.b, min: status.c}}}
        - {label: Every, value: {duration: spec.interval}}
        - {label: Since, value: {since: status.a}}
        - {label: Memory, value: {quantity: status.mem, base: decimal, empty: none}}
        - {label: Labels, value: {labels: metadata.labels}}
        - {label: Up, value: {bool: status.up, labels: [up, down], when: has(status.up)}}
`)
	r := Evaluate(context.Background(), tm, globalBindings())
	assertValidModel(t, r.JSON)
	table := r.Model.Blocks[0]
	cols := table.Columns.([]TableColumn)
	want := []string{
		`{"t":"text","main":"text","parts":{"text":"cel:metadata.name"},"options":{"empty":"—","maxLines":1}} by cel:metadata.name`,
		`{"t":"badge","main":"badge","parts":{"badge":"cel:status.phase","tone":"cel:toneOf(status.phase)","tooltip":"cel:status.message"},"options":{"empty":"—","variant":"pill"}} by cel:size(status.phase)`,
		`{"t":"badge","main":"badge","parts":{"badge":"cel:status.phase","tone":"cel:status.ok ? 'ok' : 'error'"},"options":{"empty":"—","variant":"dot"}} by cel:status.phase`,
		`{"t":"time","main":"time","parts":{"time":"cel:metadata.creationTimestamp"},"options":{"empty":"—","format":"date"}} by cel:metadata.creationTimestamp`,
		`{"t":"progress","main":"timeRange.end","parts":{"timeRange.end":"cel:status.b","timeRange.start":"cel:status.a"},"options":{"empty":"—"}} by cel:status.b`,
		`{"t":"progress","main":"value","parts":{"max":"cel:status.b","value":"cel:status.a"},"options":{"empty":"—"}} by cel:ratio(status.a, status.b)`,
		`{"t":"meter","main":"meter.value","parts":{"markers.0.at":"cel:status.c","meter.max":"cel:status.b","meter.value":"cel:status.a"},"options":{"empty":"—","unit":"cpu","thresholds":[{"at":0.7,"tone":"warn"},{"at":0.9,"tone":"error"}],"markers":[{"label":"want"}]}} by cel:ratio(status.a, status.b)`,
		`{"t":"meter","main":"meter.value","parts":{"meter.max":"cel:status.b","meter.min":"cel:status.c","meter.value":"cel:status.a"},"options":{"empty":"—","unit":"auto","thresholds":[{"at":0.7,"tone":"warn"},{"at":0.9,"tone":"error"}]}} by cel:ratio(cores(status.a) - cores(status.c), cores(status.b) - cores(status.c))`,
		`{"t":"duration","main":"duration","parts":{"duration":"cel:spec.interval"},"options":{"empty":"—","precision":2}} by cel:seconds(spec.interval)`,
		`{"t":"duration","main":"since","parts":{"since":"cel:status.a"},"options":{"empty":"—","precision":2}} by cel:status.a`,
		`{"t":"quantity","main":"quantity","parts":{"quantity":"cel:status.mem"},"options":{"empty":"none","unit":"auto","base":"decimal"}} by cel:cores(status.mem)`,
		`{"t":"labels","main":"labels","parts":{"labels":"cel:metadata.labels"},"options":{"empty":"—","max":20,"filterLink":true,"gvr":"core.v1.pods"}} by `,
		`{"t":"bool","main":"bool","parts":{"bool":"cel:status.up","when":"cel:has(status.up)"},"options":{"empty":"—","labels":["up","down"]}} by cel:status.up`,
	}
	ids := map[string]bool{}
	for i, c := range cols {
		eq(t, want[i], jsonOf(t, c.Cell)+" by "+c.Sort)
		testza.AssertEqual(t, c.Sort != "", *c.Sortable)
		for _, id := range c.Cell.Parts {
			ids[id] = true
		}
		if c.Sort != "" {
			ids[c.Sort] = true
		}
	}
	testza.AssertEqual(t, len(ids), len(table.View.ColumnIDs), "each cell once")
	for _, id := range table.View.ColumnIDs {
		testza.AssertTrue(t, ids[id], id)
	}
	testza.AssertEqual(t, table.View.ColumnIDs, table.View.Query["columnIds"])

	// Every one of them is an expression of the template: the cells the
	// plugin's registry gives the engine.
	exprs := map[string]bool{}
	for _, e := range tm.Exprs {
		exprs["cel:"+e.Source] = e.Cell
	}
	for id := range ids {
		testza.AssertTrue(t, exprs[id], id+" is no cell of the template")
	}
}

// A renderer without a type draws the main part as text, so every type names
// one, but the three that have no computed value; and the column sorts as it
// does with the type.
func TestEveryColumnTypeNamesItsMainPart(t *testing.T) {
	for value, want := range map[string]string{
		"{text: spec.a}": "text spec.a", "{badge: spec.a}": "badge spec.a", "{time: spec.a}": "time spec.a", "{duration: spec.a}": "duration seconds(spec.a)",
		"{since: spec.a}": "since spec.a", "{until: spec.a}": "until spec.a", "{number: spec.a}": "number spec.a", "{quantity: spec.a}": "quantity cores(spec.a)",
		"{bool: spec.a}": "bool spec.a", "{progress: spec.a}": "progress spec.a", "{value: spec.a, max: spec.b}": "value ratio(spec.a, spec.b)",
		"{timeRange: {start: spec.a, end: spec.b}}": "timeRange.end spec.b", "{meter: {value: spec.a, max: \"100\"}}": "meter.value ratio(spec.a, 100)",
		"{ref: self}": "ref ", "{link: spec.a}": "link spec.a", "{chips: spec.a}": "chips ", "{labels: spec.a}": "labels ", "{icon: activity, label: x}": " ",
		"{secret: {name: spec.a, key: spec.b}}": "secret.key ", "{sparkline: {usage: cpu}}": " ",
	} {
		set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: page\nid: t\nlabel: T\nblocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: " + value + "}]}\n"}),
			manifest(t, strings.Replace(evalManifest, `{"group": "apps"`, `{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]}, {"group": "apps"`, 1)))
		testza.AssertEqual(t, "", problemLines(set.Problems), value)
		b := globalBindings()
		column := func() TableColumn {
			r := Evaluate(context.Background(), set.Templates[0], b)
			assertValidModel(t, r.JSON)
			return r.Model.Blocks[0].Columns.([]TableColumn)[0]
		}
		c := column()
		testza.AssertEqual(t, want, c.Cell.Main+" "+strings.TrimPrefix(c.Sort, "cel:"), value)
		if c.Cell.Main != "" {
			testza.AssertNotEqual(t, "", c.Cell.Parts[c.Cell.Main], value)
		}
		b.Missing = []string{c.Cell.T}
		plain := column()
		testza.AssertEqual(t, []string{"text", c.Cell.Main, c.Sort}, []string{plain.Cell.T, plain.Cell.Main, plain.Sort}, value)
	}
}

// A column of a rows table and one of a view table have one order: by the
// part of the whole and the length of time, not by the texts.
func TestMetersAndDurationsSortByWhatTheyMean(t *testing.T) {
	r := evalBody(t, "blocks:\n  - table:\n      rows: spec.rows\n      columns: [{label: Use, value: {meter: {value: row.used, max: row.max}}}, {label: Every, value: {duration: row.every}}, {label: Done, value: {value: row.n, max: row.of}}]\n", map[string]any{"rows": []any{
		map[string]any{"used": "250m", "max": "500m", "every": "90m", "n": int64(1), "of": int64(4)},
		map[string]any{"used": "1", "max": "8", "every": "2h", "n": int64(3), "of": int64(2)},
	}})
	var got []any
	for _, row := range r.Model.Blocks[0].Rows.([]TableRow) {
		for _, c := range row.Cells {
			got = append(got, c.Sort)
		}
	}
	testza.AssertEqual(t, []any{0.5, 5400.0, 0.25, 0.125, 7200.0, 1.5}, got)
}

// A view table's actions do not read a row the model does not have.
func TestViewTableActionsWaitForTheirRow(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - table:
      view: {gvr: core.v1.pods}
      columns: [{label: Name, value: metadata.name}]
      onRowClick: {label: Open, open: "ref('core.v1.pods', row.metadata.namespace, row.metadata.name)"}
      rowActions: [{label: Copy, copy: row.metadata.name}, {label: Delete, delete: {}, confirm: "Delete ${row.metadata.name}?"}]
`)
	r := Evaluate(context.Background(), tm, globalBindings())
	table := r.Model.Blocks[0]
	testza.AssertFalse(t, table.OnRowClick.Disabled)
	testza.AssertEqual(t, "drawer", table.OnRowClick.In)
	testza.AssertEqual(t, "", table.RowActions[0].Text)
	testza.AssertEqual(t, "Delete?", table.RowActions[1].Confirm.Title)
	testza.AssertEqual(t, 0, len(r.Diagnostics))
}

// Odd values in random places of every conformance case's object: no panic,
// every model serialises, fits and is valid.
func TestOddValuesGiveValidModels(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	schema := modelSchema(t)
	for _, j := range detJobs(t) {
		for range 25 {
			input := make([]byte, maxChoices)
			for i := range input {
				if rnd.Intn(4) == 0 {
					input[i] = byte(rnd.Intn(256))
				}
			}
			c := newChoices(input)
			b := *j.b
			if o, ok := c.mutate(j.b.Object).(map[string]any); ok && j.b.Object != nil {
				b.Object = o
			}
			b.Output.Value = c.mutate(j.b.Output.Value)
			var r *Result
			if j.d != "" {
				r = EvaluateDialog(context.Background(), j.tm, j.d, &b)
			} else {
				r = Evaluate(context.Background(), j.tm, &b)
			}
			if strings.Contains(r.Message, "the evaluator failed") || strings.Contains(r.Message, "cannot be drawn") {
				t.Fatalf("%s: %s", j.name, r.Message)
			}
			if r.Model == nil {
				continue
			}
			var v any
			testza.AssertNoError(t, json.Unmarshal(r.JSON, &v))
			if err := schema.Validate(v); err != nil {
				t.Fatalf("%s: %v\n%s", j.name, err, r.JSON)
			}
		}
	}
}
