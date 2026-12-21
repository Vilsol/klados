package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/ext"

	"github.com/Vilsol/klados/internal/celenv"
)

// Reproductions and checks of docs/audit/plugin-ui-review-loader-evaluator.md;
// they run only with KLADOS_REVIEW=1.
func review(t testing.TB) {
	t.Helper()
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("from the loader and evaluator review; set KLADOS_REVIEW=1")
	}
}

type outcome struct {
	val, err string
	cost     uint64
}

// before runs expr in the environment the Projector had before celenv
// (commit 0d98aee^).
func before(t testing.TB, base *cel.Env, expr string, free []string, obj map[string]any) outcome {
	opts := make([]cel.EnvOption, len(free))
	for i, n := range free {
		opts[i] = cel.Variable(n, cel.DynType)
	}
	env, err := base.Extend(opts...)
	if err != nil {
		t.Fatal(err)
	}
	a, iss := env.Compile(expr)
	if iss.Err() != nil {
		return outcome{err: "compile: " + iss.Err().Error()}
	}
	prg, err := env.Program(a, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(DefaultCostLimit))
	if err != nil {
		return outcome{err: err.Error()}
	}
	return outcomeOf(prg, obj)
}

func outcomeOf(prg cel.Program, obj map[string]any) outcome {
	v, det, err := prg.Eval(activation(obj))
	var o outcome
	if det != nil && det.ActualCost() != nil {
		o.cost = *det.ActualCost()
	}
	if err != nil {
		o.err = err.Error()
		return o
	}
	n, err := toJSONValue(v)
	if err != nil {
		o.err = err.Error()
		return o
	}
	js, _ := json.Marshal(n)
	o.val = v.Type().TypeName() + string(js)
	return o
}

func now(t testing.TB, c *compiler, expr string, obj map[string]any) outcome {
	ev, err := c.compile("", "", expr, kindValue)
	if err != nil {
		return outcome{err: "compile: " + err.Error()}
	}
	if ev.prg == nil {
		return outcome{val: "path"}
	}
	return outcomeOf(ev.prg, obj)
}

type gen struct{ r *rand.Rand }

func (g gen) pick(s ...string) string { return s[g.r.Intn(len(s))] }

func (g gen) num(d int) string {
	if d == 0 {
		return g.pick("1", "2", "spec.n", "spec.zero", "x", "size(spec.l)")
	}
	return g.pick(g.num(d-1)+" + "+g.num(d-1), "("+g.num(d-1)+" * "+g.num(d-1)+")", "size("+g.list(d-1)+")", "size("+g.str(d-1)+")", "("+g.boolean(d-1)+" ? "+g.num(d-1)+" : "+g.num(d-1)+")", "size("+g.list(d-1)+".filter(x, "+g.boolean(d-1)+"))", "spec.m.map(k, spec.m[k]).size()", "cel.bind(x, "+g.num(d-1)+", x + "+g.num(d-1)+")")
}

func (g gen) str(d int) string {
	if d == 0 {
		return g.pick("'a'", "spec.s", "metadata.name", "'a-b-c'", "spec.missing", "string(spec.n)")
	}
	return g.pick(g.str(d-1)+" + "+g.str(d-1), g.str(d-1)+".upperAscii()", g.str(d-1)+".substring(1)", g.str(d-1)+".charAt(0)", "string("+g.num(d-1)+")", g.str(d-1)+".trim()", "("+g.boolean(d-1)+" ? "+g.str(d-1)+" : "+g.str(d-1)+")")
}

func (g gen) boolean(d int) string {
	if d == 0 {
		return g.pick("true", "false", "spec.b", "x == 1", "has(spec.missing)", "has(spec.n)", "'a' in spec.m")
	}
	return g.pick(g.boolean(d-1)+" && "+g.boolean(d-1), g.boolean(d-1)+" || "+g.boolean(d-1), "!("+g.boolean(d-1)+")", g.num(d-1)+" < "+g.num(d-1), g.str(d-1)+" == "+g.str(d-1), g.list(d-1)+".exists(x, "+g.boolean(d-1)+")", g.list(d-1)+".all(x, "+g.boolean(d-1)+")", g.list(d-1)+".exists_one(x, "+g.boolean(d-1)+")", g.str(d-1)+".contains("+g.str(d-1)+")", "spec.one.exists(k, "+g.boolean(d-1)+")")
}

func (g gen) list(d int) string {
	if d == 0 {
		return g.pick("spec.l", "[1, 2, 3]", "[]", "spec.missing", "[x]", "spec.one.map(k, k)")
	}
	return g.pick(g.list(d-1)+" + "+g.list(d-1), g.list(d-1)+".map(x, "+g.num(d-1)+")", g.list(d-1)+".filter(x, "+g.boolean(d-1)+")", "["+g.num(d-1)+", "+g.num(d-1)+"]", g.str(d-1)+".split('-')", g.list(d-1)+".map(x, "+g.list(d-1)+".map(x, "+g.num(d-1)+"))")
}

// The Projector's expressions give the value, the error and the cost they
// gave before the shared environment (functions T8 bounds are left out).
func TestReviewSameAsBefore(t *testing.T) {
	review(t)
	base, err := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes())
	if err != nil {
		t.Fatal(err)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "web-1"}, "x": int64(7),
		"spec": map[string]any{"n": int64(3), "zero": int64(0), "s": "x-y", "b": true, "l": []any{int64(1), int64(2), int64(3)}, "m": map[string]any{"a": int64(1), "b": int64(2), "c": int64(3)}, "one": map[string]any{"k": int64(1)}}}
	c := newCompiler(0)
	g := gen{rand.New(rand.NewSource(20261221))}
	bad, ran, failed := 0, 0, 0
	for i := range 20_000 {
		d := 1 + i%3
		expr := []func(int) string{g.num, g.str, g.boolean, g.list}[i%4](d)
		p, err := celenv.Default().Parse(expr)
		if err != nil {
			continue
		}
		a, b := before(t, base, expr, p.Free, obj), now(t, c, expr, obj)
		if b.val == "path" {
			continue
		}
		ran++
		if a.err != "" {
			failed++
		}
		if a != b {
			if bad++; bad < 6 {
				t.Errorf("%s\n before %+v\n now    %+v", expr, a, b)
			}
		}
	}
	t.Logf("%d expressions compared, %d of them failing ones, %d differ", ran, failed, bad)
}

// Expressions whose cost T8 changed: what a list column shows.
func TestReviewBoundedCosts(t *testing.T) {
	review(t)
	base, _ := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes())
	hosts := make([]any, 600)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("host-%04d.example.com", i)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{"hosts": hosts, "note": strings.Repeat("line\n", 2500)}}
	for _, expr := range []string{"spec.hosts.join(', ')", "spec.note.replace('\\n', ' ').substring(0, 80)", "'%s'.format([spec.note])"} {
		a, b := before(t, base, expr, []string{"spec"}, obj), now(t, newCompiler(0), expr, obj)
		if (a.err == "") != (b.err == "") {
			t.Errorf("%s: before cost %d error %q; now cost %d error %q", expr, a.cost, a.err, b.cost, b.err)
		}
	}
}

// One cell of one object, under DefaultCostLimit.
func TestReviewHostileCells(t *testing.T) {
	review(t)
	list := func(n int, width int) string {
		s, prev := "", "[1]"
		for i := range n {
			s += fmt.Sprintf("cel.bind(a%d, [%s], ", i, strings.TrimSuffix(strings.Repeat(prev+", ", width), ", "))
			prev = fmt.Sprintf("a%d", i)
		}
		return s + prev + strings.Repeat(")", n)
	}
	eq := func(n int) string {
		return list(n, 4) + " == " + list(n, 4)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{"big": strings.Repeat("a", 3000), "cpu": "1e10000000", "huge": strings.Repeat("a", 100_000), "sub": strings.Repeat("a", 50_000) + "b"}}
	c := newCompiler(0)
	for name, expr := range map[string]string{
		"shared list, 5 levels of 10": list(5, 10),
		"shared list, 6 levels of 10": list(6, 10),
		"equality, 9 levels of 4":     eq(9),
		"equality, 11 levels of 4":    eq(11),
		"matches":                     "spec.big.matches('(.?){1000}b')",
		"indexOf":                     "spec.huge.indexOf(spec.sub)",
		"byteCount":                   "byteCount(spec.cpu)",
		"quantity":                    "quantity(spec.cpu).isGreaterThan(quantity('1'))",
	} {
		ev, err := c.compile("", "", expr, kindValue)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		start := time.Now()
		cell, cost := ev.evalCost(obj, testLog())
		t.Logf("%s: %s, cost %d, cell state %v, %d bytes", name, time.Since(start), cost, cell.Kind(), len(cell.Str()))
	}
}

func TestReviewOptMapColumn(t *testing.T) {
	review(t)
	for _, n := range []int{6, 8, 10} {
		start := time.Now()
		err := CheckExpr("spec.?a" + strings.Repeat(".optMap(x, x)", n))
		t.Logf("%d links: CheckExpr took %s, %v", n, time.Since(start), err)
	}
}

// A cell reads another plugin's output through self.
func TestReviewCellReadsOtherPlugin(t *testing.T) {
	review(t)
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "plugins": map[string]any{"mine": map[string]any{}, "other": map[string]any{"token": "s3cret"}}}
	ev, err := newCompiler(0).compile("", "cel:self.plugins.other.token", "self.plugins.other.token", kindValue)
	if err != nil {
		t.Fatal(err)
	}
	if c := ev.eval(obj, testLog()); c.Str() == "s3cret" {
		t.Errorf("the cell holds the other plugin's %q", c.Str())
	}
}

// Sorting a map's keys for a loop that stops at the first one.
func BenchmarkReviewMapExists(b *testing.B) {
	m := map[string]any{}
	for i := range 1000 {
		m[fmt.Sprintf("key-%d", i)] = "v"
	}
	obj := map[string]any{"data": m}
	base, _ := cel.NewEnv(ext.Strings(), cel.Variable("data", cel.DynType))
	a, _ := base.Compile("data.exists(k, true)")
	old, _ := base.Program(a, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(DefaultCostLimit))
	ev, err := newCompiler(0).compile("", "", "data.exists(k, true)", kindValue)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("before", func(b *testing.B) {
		for b.Loop() {
			_, _, _ = old.Eval(activation(obj))
		}
	})
	b.Run("now", func(b *testing.B) {
		for b.Loop() {
			_, _, _ = ev.prg.Eval(activation(obj))
		}
	})
	_ = types.True
}

func testLog() *evalLog { return &evalLog{once: &logOnce{ctx: context.Background()}} }
