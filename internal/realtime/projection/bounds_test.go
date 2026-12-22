package projection

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/ext"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/realtime"
)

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
	v, det, err := prg.Eval(obj)
	return outcomeOf(v, *det.ActualCost(), err)
}

func outcomeOf(v ref.Val, cost uint64, err error) outcome {
	o := outcome{cost: min(cost, DefaultCostLimit)}
	if err != nil {
		o.err = err.Error()
		return o
	}
	js, _ := json.Marshal(plain(v))
	o.val = v.Type().TypeName() + string(js)
	return o
}

// plain converts v item by item: cel-go's own Value of two lists added gives
// an empty list among their items as null.
func plain(v ref.Val) any {
	switch l := v.(type) {
	case traits.Mapper:
		out := map[string]any{}
		for it := l.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			out[fmt.Sprint(k.Value())] = plain(l.Get(k))
		}
		return out
	case traits.Lister:
		out := []any{}
		for it := l.Iterator(); it.HasNext() == types.True; {
			out = append(out, plain(it.Next()))
		}
		return out
	}
	return v.Value()
}

func now(t testing.TB, c *compiler, expr string, obj map[string]any) outcome {
	ev, err := c.compile("", "", expr, kindValue)
	if err != nil {
		return outcome{err: "compile: " + err.Error()}
	}
	if ev.prg == nil {
		return outcome{val: "path"}
	}
	v, used, err := ev.prg.EvalFields(obj)
	val, valErr := ev.prg.Value(obj)
	testza.AssertEqual(t, fmt.Sprint(err), fmt.Sprint(valErr), expr)
	if err == nil {
		testza.AssertEqual(t, plain(v), plain(val), expr)
	}
	return outcomeOf(v, used.Cost, err)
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

// The Projector's expressions give the value, the error and the cost cel-go
// gives them, whatever this package adds: random expressions against the
// environment as it was before celenv.
func TestExpressionsEvaluateAsInPlainCEL(t *testing.T) {
	base, err := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes())
	if err != nil {
		t.Fatal(err)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "web-1"}, "x": int64(7),
		"spec": map[string]any{"n": int64(3), "zero": int64(0), "s": "x-y", "b": true, "l": []any{int64(1), int64(2), int64(3)}, "m": map[string]any{"a": int64(1), "b": int64(2), "c": int64(3)}, "one": map[string]any{"k": int64(1)}}}
	c := newCompiler(0)
	g := gen{rand.New(rand.NewSource(20261221))}
	bad, ran, failed := 0, 0, 0
	for i := range 2_400 {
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
	if ran < 1_500 || failed < 100 {
		t.Errorf("only %d expressions compared, %d of them failing ones", ran, failed)
	}
}

// Long strings in a list column cost what cel-go says, within the work a
// cell may do.
func TestLongStringsInCells(t *testing.T) {
	base, _ := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes())
	hosts := make([]any, 600)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("host-%04d.example.com", i)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a", "annotations": map[string]any{"note": strings.Repeat("aaaaaaa\n", 100_000)}}, "spec": map[string]any{"hosts": hosts, "note": strings.Repeat("line\n", 2500)}}
	for _, expr := range []string{"metadata.annotations.note.substring(0, 80)", "metadata.annotations.note.charAt(0)", "spec.hosts.join(', ')", "spec.note.replace('\\n', ' ').substring(0, 80)", "'%s'.format([spec.note])", "spec.note.split('\\n').size()"} {
		a, b := before(t, base, expr, []string{"metadata", "spec"}, obj), now(t, newCompiler(0), expr, obj)
		testza.AssertEqual(t, "", b.err, expr)
		testza.AssertEqual(t, a, b, expr)
	}
}

// A cell cannot do more for an object than the work of a cell, whatever it
// calls and however often it holds the same list; its cost says what it did.
func TestCostlyCellsAreCutOff(t *testing.T) {
	list := func(n int, width int) string {
		s, prev := "", "[1]"
		for i := range n {
			s += fmt.Sprintf("cel.bind(a%d, [%s], ", i, strings.TrimSuffix(strings.Repeat(prev+", ", width), ", "))
			prev = fmt.Sprintf("a%d", i)
		}
		return s + prev + strings.Repeat(")", n)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{
		"big": strings.Repeat("a", 3000), "cpu": "1e10000000", "huge": strings.Repeat("a", 100_000), "sub": strings.Repeat("a", 50_000) + "b"}}
	c := newCompiler(0)
	for _, expr := range []string{
		list(6, 10), list(9, 10), list(9, 4) + " == " + list(9, 4), list(20, 2),
		"spec.big.matches('(.?){1000}b')", "spec.huge.indexOf(spec.sub)",
		"byteCount(spec.cpu)", "quantity(spec.cpu).isGreaterThan(quantity('1'))",
	} {
		ev, err := c.compile("", "", expr, kindValue)
		testza.AssertNoError(t, err)
		cell, cost := ev.evalCost(obj, testLog())
		name := expr[max(0, len(expr)-60):]
		testza.AssertEqual(t, realtime.CellError, cell.Kind(), name)
		testza.AssertTrue(t, cost <= DefaultCostLimit+celenv.CellWorkLimit/celenv.WorkPerCost, name, cost)
	}
	ev, err := c.compile("", "", "[spec.big.lowerAscii(), spec.huge.lowerAscii().size()]", kindValue)
	testza.AssertNoError(t, err)
	_, cost := ev.evalCost(obj, testLog())
	testza.AssertGreater(t, cost, int64(DefaultCostLimit), "the governor sees the work of a cell, not only its steps")
}

// The governor sees the comparisons of a cell: each of these compares a list
// that is large only when it is expanded over and over, for a cost of its
// steps alone.
func TestComparisonsInACellAreInItsCost(t *testing.T) {
	tree := "[1, 1, 1, 1, 1, 1, 1, 1]"
	for i := range 5 {
		tree = fmt.Sprintf("cel.bind(x%d, %s, [x%d, x%d, x%d, x%d, x%d, x%d, x%d, x%d])", i, tree, i, i, i, i, i, i, i, i)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{}}
	cost := func(expr string) int64 {
		ev, err := newCompiler(0).compile("", "cel:x", "cel.bind(b, dyn("+tree+"), "+expr+")", kindValue)
		testza.AssertNoError(t, err)
		_, cost := ev.evalCost(obj, testLog())
		return cost
	}
	testza.AssertTrue(t, cost("lists.range(50).filter(i, b == []).size()") < 500, "a comparison that ends at once")
	testza.AssertTrue(t, cost("lists.range(50).filter(i, b == b).size()") > 10*TemplateCellBudget, "a comparison of everything")
	testza.AssertTrue(t, cost("lists.range(50).filter(i, [b, b].distinct().size() == 2).size()") > 10*TemplateCellBudget, "distinct")
}

// A chain of optMap doubled at every link and never compiled.
func TestLongMacroChainsCompile(t *testing.T) {
	testza.AssertNoError(t, CheckExpr("spec.?a"+strings.Repeat(".optMap(x, x)", 100)))
}

// A cell's self and row hold no plugin output, in any way an expression can
// look for it; plugins.<own> is how a template names its own.
func TestCellsDoNotReadPluginOutputThroughSelf(t *testing.T) {
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "plugins": map[string]any{"mine": map[string]any{"x": "own"}, "other": map[string]any{"token": "s3cret"}}}
	for _, expr := range []string{"self.plugins.other.token", "row.plugins.other.token", "self", "toJson(self)", "self[?'plug' + 'ins'].hasValue()", "self.map(k, k)", "[row]"} {
		ev, err := newCompiler(0).compile("", "cel:"+expr, expr, kindValue)
		testza.AssertNoError(t, err, expr)
		c := ev.eval(obj, testLog())
		text := c.Str() + string(c.JSON())
		testza.AssertFalse(t, strings.Contains(text, "s3cret") || strings.Contains(text, "plugins") || c.Kind() == realtime.CellBool && c.Bool(), expr+": "+text)
	}
	ev, err := newCompiler(0).compile("", "cel:plugins.mine.x", "plugins.mine.x", kindValue)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "own", ev.eval(obj, testLog()).Str())
	testza.AssertNotNil(t, obj["plugins"], "the object itself keeps them")
}

// Two keys that read the same as text gave one or the other.
func TestCellWithCollidingKeysIsAnError(t *testing.T) {
	for range 20 {
		ev, err := newCompiler(0).compile("", "", "{1: 'int', '1': 'string'}", kindValue)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, realtime.CellError, ev.eval(map[string]any{}, testLog()).Kind())
	}
}

// BenchmarkMapExists sorts a map's keys for a loop that stops at the first.
func BenchmarkMapExists(b *testing.B) {
	m := map[string]any{}
	for i := range 1000 {
		m[fmt.Sprintf("key-%d", i)] = "v"
	}
	obj := map[string]any{"data": m}
	for _, expr := range []string{"data.exists(k, true)", "data.all(k, k != 'x') || size(data) > 0"} {
		ev, err := newCompiler(0).compile("", "", expr, kindValue)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(expr, func(b *testing.B) {
			for b.Loop() {
				ev.eval(obj, testLog())
			}
		})
	}
}

func testLog() *evalLog { return &evalLog{once: &logOnce{ctx: context.Background()}} }
