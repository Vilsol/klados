package projection

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// The fast path for plain dot paths must give the cell CEL would.
func TestFastPathMatchesCEL(t *testing.T) {
	c := newCompiler(0)
	objects := []map[string]any{
		{},
		{"spec": nil},
		{"spec": "text"},
		{"spec": int64(3)},
		{"spec": []any{int64(1)}},
		{"spec": map[string]any{}},
		{"spec": map[string]any{"x": nil}},
		{"spec": map[string]any{"x": "s"}},
		{"spec": map[string]any{"x": int64(-4)}},
		{"spec": map[string]any{"x": 2.5}},
		{"spec": map[string]any{"x": true}},
		{"spec": map[string]any{"x": []any{"a", int64(1)}}},
		{"spec": map[string]any{"x": map[string]any{"y": "z", "a": []any{}}}},
		{"type": "Warning", "count": int64(3)},
	}
	exprs := []string{"spec", "spec.x", "spec.x.y", "type", "count"}
	for _, d := range resource.BuiltinDescriptors() {
		for _, col := range d.Columns {
			if simplePath.MatchString(col.Expr) {
				exprs = append(exprs, col.Expr)
			}
		}
	}
	l := evalLog{once: &logOnce{}}
	l.once.ctx = context.Background()
	for _, kind := range []evalKind{kindValue, kindAge, kindAction} {
		for _, expr := range exprs {
			fast, err := c.compile("g", "id", expr, kind)
			testza.AssertNoError(t, err)
			testza.AssertNotNil(t, fast.path, expr)
			slow, err := c.compileCEL(&evaluator{gvr: "g", id: "id", expr: expr, kind: kind})
			testza.AssertNoError(t, err)
			for _, obj := range objects {
				if _, ok := obj[expr]; !ok && expr == "type" {
					// CEL falls back to its type identifier when the object has
					// no "type" field; the fast path, which serves every plain
					// "type" column, gives null.
					continue
				}
				f, s := fast.eval(obj, &l), slow.eval(obj, &l)
				if f != s {
					t.Errorf("%q kind %d on %v: fast %v (%s), CEL %v (%s)", expr, kind, obj, f.Kind(), f.Str(), s.Kind(), s.Str())
				}
			}
		}
	}
}

func bigList(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = int64(i)
	}
	return out
}

// Expressions built to be expensive are cut off by the cost limit, whatever
// their source: a user column, a plugin descriptor's column, a cel: filter.
func TestCostLimit(t *testing.T) {
	hostile := []string{
		"[0,1,2,3,4,5,6,7,8,9].all(a, [0,1,2,3,4,5,6,7,8,9].all(b, [0,1,2,3,4,5,6,7,8,9].all(c, [0,1,2,3,4,5,6,7,8,9].all(d, a + b + c + d + spec.n >= 0))))",
		"spec.items.map(x, spec.items.map(y, x * y))",
		"spec.items.filter(x, x % 2 == 0).size() > 0",
		"spec.items.map(x, string(x) + metadata.name).join(',').size()",
		"metadata.name.matches('^(a+)+$')",
		"lists.range(100000).map(x, x * spec.n).size()",
		"spec.items.sortBy(x, -x)[0]",
		"spec.items.transformList(i, v, i * v).size()",
	}
	obj := func() *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"name": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab", "uid": "u"},
			"spec":     map[string]any{"n": int64(1), "items": bigList(100_000)},
		}}
	}
	var user []resource.Column
	plugin := &resource.Descriptor{Version: "v1", Resource: "things"}
	for i, expr := range hostile {
		user = append(user, resource.Column{Name: "user" + string(rune('A'+i)), Expr: expr})
		plugin.Columns = append(plugin.Columns, resource.Column{Name: "plugin" + string(rune('A'+i)), Expr: expr})
	}
	p := New(context.Background(), Options{
		Descriptor:  func(gvr string) *resource.Descriptor { return plugin },
		UserColumns: func(string) []resource.Column { return user },
	})
	release, err := p.Require("core.v1.things", []string{realtime.CELCellID(hostile[1])})
	testza.AssertNoError(t, err)
	defer release()
	cols := p.Columns("core.v1.things")

	// The 30 s are only a backstop against an evaluation that never ends:
	// wall time depends on the machine's load, so what the cost limit does is
	// asserted below on the evaluations themselves.
	done := make(chan []realtime.Cell, 1)
	go func() { done <- p.Project("", "core.v1.things", cols, obj(), nil) }()
	var cells []realtime.Cell
	select {
	case cells = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("projection with hostile expressions did not finish in 30s")
	}
	for i, id := range cols.IDs {
		if id == "Controlled By" || id == "sort:Controlled By" {
			continue
		}
		if cells[i].Kind() != realtime.CellError && id != "pluginE" && id != "userE" {
			t.Errorf("%s: %v, want CellError", id, cells[i].Kind())
		}
	}
	// RE2 has no catastrophic backtracking: the regex is cheap and answers.
	i, _ := cols.Index("userE")
	testza.AssertEqual(t, realtime.CellBool, cells[i].Kind())

	// Each of those errors is the cost limit cutting the evaluation off, in
	// the evaluators the Projector compiled for every source.
	e := p.entry("core.v1.things")
	st := e.cur.Load()
	for i, id := range cols.IDs {
		if id == "Controlled By" || id == "sort:Controlled By" || id == "pluginE" || id == "userE" || strings.HasPrefix(id, "sort:") {
			continue
		}
		ev := evaluatorAt(e, st, cols, i)
		if ev == nil || ev.prg == nil {
			t.Errorf("%s: no CEL evaluator", id)
			continue
		}
		if _, _, err := ev.prg.Eval(context.Background(), activation(obj().Object)); err == nil || !strings.Contains(err.Error(), "cost limit") {
			t.Errorf("%s: %v, want the cost limit error", id, err)
		}
	}
}

func BenchmarkHostileColumn(b *testing.B) {
	p := New(context.Background(), Options{
		UserColumns: func(string) []resource.Column {
			return []resource.Column{{Name: "x", Expr: "spec.items.map(x, spec.items.map(y, x * y))"}}
		},
	})
	cols := p.Columns("core.v1.things")
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"items": bigList(100_000)}}}
	for b.Loop() {
		p.Project("", "core.v1.things", cols, obj, nil)
	}
}

// BenchmarkCostTracking compares one non-trivial built-in expression with
// and without the cost limit every expression is compiled with.
func BenchmarkCostTracking(b *testing.B) {
	obj := map[string]any{"metadata": map[string]any{"ownerReferences": []any{
		map[string]any{"apiVersion": "apps/v1", "kind": "ReplicaSet", "name": "web", "uid": "u", "controller": true},
	}}}
	l := evalLog{once: &logOnce{}}
	l.once.ctx = context.Background()
	for _, bc := range []struct {
		name  string
		limit uint64
	}{{"limited", 0}, {"unlimited", 1 << 62}} {
		ev, err := newCompiler(bc.limit).compileCEL(&evaluator{expr: resource.ControlledByColumn.Expr})
		if err != nil {
			b.Fatal(err)
		}
		b.Run(bc.name, func(b *testing.B) {
			for b.Loop() {
				ev.eval(obj, &l)
			}
		})
	}
}

// Library functions work in cells, and the namespace of a namespaced call is
// no field the cell reads, so a metadata object can compute it.
func TestLibraryCells(t *testing.T) {
	c := newCompiler(0)
	l := evalLog{once: &logOnce{}}
	l.once.ctx = context.Background()
	obj := map[string]any{"metadata": map[string]any{"name": "web-1"}, "spec": map[string]any{"a": int64(3), "q": "1536Mi", "items": []any{int64(2), int64(1)}}}
	cases := []struct {
		expr  string
		want  realtime.Cell
		reads []string
	}{
		{"math.greatest(spec.a, 7)", realtime.IntCell(7), []string{"spec"}},
		{"quantity(spec.q).asInteger()", realtime.IntCell(1536 << 20), []string{"spec"}},
		{"spec.items.sort()[0]", realtime.IntCell(1), []string{"spec"}},
		{"sets.contains(spec.items, [1])", realtime.BoolCell(true), []string{"spec"}},
		{"format.dns1123Label().validate(metadata.name).hasValue()", realtime.BoolCell(false), nil},
		{"strings.quote(metadata.name)", realtime.StringCell(`"web-1"`), nil},
	}
	for _, tc := range cases {
		testza.AssertNoError(t, CheckExpr(tc.expr), tc.expr)
		ev, err := c.compile("g", "id", tc.expr, kindValue)
		testza.AssertNoError(t, err, tc.expr)
		testza.AssertEqual(t, tc.want, ev.eval(obj, &l), tc.expr)
		testza.AssertEqual(t, tc.reads, ev.reads, tc.expr)
		testza.AssertTrue(t, ev.computable(nil) == (tc.reads == nil), tc.expr)
	}
}
