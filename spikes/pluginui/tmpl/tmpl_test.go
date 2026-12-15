package tmpl

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func load(t *testing.T, y string) *Compiled {
	t.Helper()
	c, err := Load("p", "t.yaml", []byte(y))
	testza.AssertNoError(t, err)
	return c
}

func problems(t *testing.T, y string) []Problem {
	t.Helper()
	_, err := Load("p", "t.yaml", []byte(y))
	var le *LoadError
	if !errors.As(err, &le) {
		t.Fatalf("want a LoadError, got %v", err)
	}
	return le.Problems
}

func TestLoadRejects(t *testing.T) {
	tab := "schema: ui.v1\nslot: detailTab\nid: t\ngvr: core.v1.pods\n"
	cases := []struct {
		name, yaml, path, msg string
	}{
		{"value without kind", tab + "blocks:\n- fields: {items: [{label: A, value: {tone: \"'ok'\"}}]}\n",
			"/blocks/0/fields/items/0/value", "needs exactly one of: age, badge, chips, progress, ref, text"},
		{"two kinds", tab + "blocks:\n- fields: {items: [{label: A, value: {text: a, badge: b}}]}\n",
			"/blocks/0/fields/items/0/value", "more than one"},
		{"unknown key", tab + "blocks:\n- text: hi\n  colour: red\n", "/blocks/0", "colour"},
		{"wrong slot content", "schema: ui.v1\nslot: detailTab\nid: t\ngvr: core.v1.pods\nvalue: {text: a}\n", "/", ""},
		{"global slot with gvr", "schema: ui.v1\nslot: statusBar\nid: t\ngvr: core.v1.pods\nvalue: {text: a}\n", "/", ""},
		{"command without mutates", tab + "blocks:\n- actions: [{label: Go, command: go}]\n", "/blocks/0/actions/0", "mutates"},
		{"bad CEL", tab + "blocks:\n- fields: {items: [{label: A, value: {text: 'metadata.name +'}}]}\n",
			"/blocks/0/fields/items/0/value/text", "Syntax error"},
		{"row outside a rows table", tab + "blocks:\n- fields: {items: [{label: A, value: {text: row.x}}]}\n",
			"/blocks/0/fields/items/0/value/text", `"row" is only bound in the columns of a rows table`},
		{"item outside chips", tab + "blocks:\n- text: \"${item}\"\n", "/blocks/0/text", `"item" is only bound in a chips item`},
		{"total outside a table", tab + "blocks:\n- section: {title: \"${total}\", blocks: [{text: x}]}\n",
			"/blocks/0/section/title", `"total" is only bound in a table footer`},
		{"result without data", tab + "blocks:\n- text: \"${result.x}\"\n", "/blocks/0/text", "data: {fn: ...}"},
		{"global slot reads an object", "schema: ui.v1\nslot: statusBar\nid: t\nvalue: {text: metadata.name}\n",
			"/value/text", "has no object"},
		{"view column reads host", tab + "blocks:\n- table:\n    view: {gvr: core.v1.pods}\n    columns: [{label: A, value: {text: host.cluster}}]\n",
			"/blocks/0/table/columns/0/value/text", "reads only the row object"},
		{"unterminated interpolation", tab + "blocks:\n- text: \"a ${metadata.name\"\n", "/blocks/0/text", "unterminated"},
		{"rows and view", tab + "blocks:\n- table:\n    rows: spec.x\n    view: {gvr: core.v1.pods}\n    columns: [{label: A, value: {text: row}}]\n",
			"/blocks/0/table", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ps := problems(t, c.yaml)
			found := false
			for _, p := range ps {
				if p.Path == c.path && strings.Contains(p.Msg, c.msg) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no problem at %s containing %q in %+v", c.path, c.msg, ps)
			}
		})
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	ps := problems(t, "schema: ui.v1\nslot: detailTab\nid: t\ngvr: core.v1.pods\nblocks:\n- text: \"${row}\"\n- text: \"${item}\"\n")
	testza.AssertLen(t, ps, 2)
}

func eval(t *testing.T, c *Compiled, env *Env) (View, []Diag) {
	t.Helper()
	if env.Host.Now.IsZero() {
		env.Host.Now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	}
	return c.Evaluate(env)
}

func TestValues(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: detailTab
id: t
gvr: core.v1.pods
blocks:
- fields:
    items:
    - {label: missing, value: {text: spec.nothing.here}}
    - {label: error, value: {text: "1 / 0"}}
    - {label: tone, value: {badge: "'x'", tone: "'loud'"}}
    - {label: age, value: {age: metadata.creationTimestamp}}
    - {label: progress, value: {progress: "3.0 / 4.0", label: "${75}%"}}
    - {label: ref, value: {ref: "{'kind': 'Node', 'name': spec.nodeName}"}}
    - {label: chips, value: {chips: "metadata.labels.map(k, k + '=' + metadata.labels[k])"}}
    - {label: hidden, when: "false", value: {text: "'no'"}}
`)
	obj := map[string]any{
		"metadata": map[string]any{"name": "p", "creationTimestamp": "2026-12-10T12:00:00Z", "labels": map[string]any{"app": "a"}},
		"spec":     map[string]any{"nodeName": "n1"},
	}
	v, diags := eval(t, c, &Env{Object: obj})
	fs := v.Blocks[0].Fields
	testza.AssertLen(t, fs, 7)
	testza.AssertEqual(t, VValue{Kind: KindText}, fs[0].Value)
	testza.AssertEqual(t, StateError, fs[1].Value.State)
	testza.AssertEqual(t, ToneNeutral, fs[2].Value.Tone)
	testza.AssertEqual(t, "2026-12-10T12:00:00Z", fs[3].Value.Time)
	testza.AssertEqual(t, 0.75, *fs[4].Value.Fraction)
	testza.AssertEqual(t, "75%", fs[4].Value.Text)
	testza.AssertEqual(t, &VRef{Kind: "Node", Name: "n1"}, fs[5].Value.Ref)
	testza.AssertEqual(t, "app=a", fs[6].Value.Chips[0].Text)
	// The division by zero and the unknown tone; the missing field is none.
	testza.AssertLen(t, diags, 2)
}

func TestCostLimit(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: overviewField
id: t
gvr: core.v1.pods
value: {text: "spec.xs.map(a, spec.xs.map(b, a * b)).size()"}
`)
	xs := make([]any, 100)
	for i := range xs {
		xs[i] = int64(i)
	}
	v, diags := eval(t, c, &Env{Object: map[string]any{"spec": map[string]any{"xs": xs}}})
	testza.AssertEqual(t, StateError, v.Value.State)
	testza.AssertContains(t, diags[0].Err, "cost limit")
}

func TestRowsCapAndFooter(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: detailTab
id: t
gvr: core.v1.pods
blocks:
- table:
    title: "${total} rows"
    rows: spec.items
    columns: [{label: Num, value: {text: row}}]
    footer: "of ${total}"
`)
	items := make([]any, 250)
	for i := range items {
		items[i] = int64(i)
	}
	v, _ := eval(t, c, &Env{Object: map[string]any{"spec": map[string]any{"items": items}}})
	tb := v.Blocks[0].Table
	testza.AssertLen(t, tb.Rows, MaxRows)
	testza.AssertTrue(t, tb.Truncated)
	testza.AssertEqual(t, 250, tb.Total)
	testza.AssertEqual(t, "250 rows", tb.Title)
	testza.AssertEqual(t, "of 250", tb.Footer)
}

func TestActions(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: detailTab
id: t
gvr: core.v1.pods
blocks:
- actions:
  - {label: "Restart ${metadata.name}", command: restart, mutates: true, confirm: "Restart ${metadata.name}?",
     disabledWhen: "status.phase != 'Running'", disabledReason: "Only a running pod (it is ${status.phase})"}
  - {label: Inspect, command: inspect, mutates: false}
  - {label: Hidden, copy: metadata.name, when: "false"}
`)
	obj := map[string]any{"metadata": map[string]any{"name": "p"}, "status": map[string]any{"phase": "Pending"}}
	v, _ := eval(t, c, &Env{Object: obj})
	as := v.Blocks[0].Actions
	testza.AssertLen(t, as, 2)
	testza.AssertEqual(t, "Restart p", as[0].Label)
	testza.AssertEqual(t, "Restart p?", as[0].Confirm)
	testza.AssertTrue(t, as[0].Disabled)
	testza.AssertEqual(t, "Only a running pod (it is Pending)", as[0].DisabledReason)
	testza.AssertFalse(t, as[1].Disabled)

	v, _ = eval(t, c, &Env{Object: obj, Host: Host{ReadOnly: true}})
	as = v.Blocks[0].Actions
	testza.AssertEqual(t, ReadOnlyReason, as[0].DisabledReason)
	// A command that declares it does not mutate stays usable.
	testza.AssertFalse(t, as[1].Disabled)
}

func TestCellsAnswerObjectScopeOnly(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: detailTab
id: t
gvr: core.v1.pods
blocks:
- fields: {items: [{label: A, value: {text: metadata.name}}]}
- table:
    view: {gvr: core.v1.pods}
    columns: [{label: Name, value: {text: metadata.name}}]
`)
	testza.AssertEqual(t, []string{"metadata.name"}, c.ObjectExprs())
	views := FixtureViews{"core.v1.pods": {{"metadata": map[string]any{"name": "row"}}}}
	v, _ := eval(t, c, &Env{Object: map[string]any{}, Views: views, Cells: map[string]any{"metadata.name": "from-cell"}})
	testza.AssertEqual(t, "from-cell", v.Blocks[0].Fields[0].Value.Text)
	testza.AssertEqual(t, "row", v.Blocks[1].Table.Rows[0].Cells[0].Text)
}

func TestDataPending(t *testing.T) {
	c := load(t, "schema: ui.v1\nslot: commandOverlay\nid: t\ndata: {fn: f}\nblocks:\n- text: \"${result.n}\"\n")
	v, _ := eval(t, c, &Env{})
	testza.AssertEqual(t, "pending", v.Error)
	v, _ = eval(t, c, &Env{ResultErr: errors.New("boom")})
	testza.AssertContains(t, v.Error, "boom")
	v, _ = eval(t, c, &Env{Result: map[string]any{"n": int64(3)}})
	testza.AssertEqual(t, "3", v.Blocks[0].Text.Text)
}

// One Compiled is shared by every window and client: evaluation must be
// safe for concurrent use.
func TestConcurrentEvaluate(t *testing.T) {
	c := load(t, `schema: ui.v1
slot: detailTab
id: t
gvr: core.v1.pods
blocks:
- fields: {items: [{label: A, value: {text: "metadata.name + '!'"}}]}
- table: {rows: spec.items, columns: [{label: Double, value: {text: "row * 2"}}]}
`)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 200 {
				obj := map[string]any{"metadata": map[string]any{"name": "p"}, "spec": map[string]any{"items": []any{int64(g), int64(i)}}}
				v, _ := c.Evaluate(&Env{Object: obj})
				if v.Blocks[1].Table.Rows[1].Cells[0].Text != textOf(int64(2*i)) {
					t.Error("wrong row")
				}
			}
		})
	}
	wg.Wait()
}
