package celenv

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"

	"github.com/Vilsol/klados/internal/testenv"
)

// randomValue is a value of an input, or with cel one an expression built:
// few different ones, so that two are often equal.
func randomValue(r *rand.Rand, depth int, built bool) any {
	n := 9
	if depth == 0 {
		n = 7
	}
	switch k := r.Intn(n); k {
	case 0:
		return nil
	case 1:
		return r.Intn(2) == 0
	case 2:
		return int64(r.Intn(2))
	case 3:
		return []float64{0, 1, 1.5, math.NaN()}[r.Intn(4)]
	case 4, 5:
		return []string{"", "a", "b", "aa"}[r.Intn(4)]
	case 6:
		if built {
			return []ref.Val{types.Uint(1), types.OptionalNone, types.OptionalOf(types.Int(1)), types.Timestamp{Time: time.Unix(1, 0)}, types.Duration{Duration: 1}, types.Bytes("a"), types.IntType}[r.Intn(7)]
		}
		return int64(1)
	case 7:
		l := make([]any, r.Intn(3))
		vals := make([]ref.Val, len(l))
		for i := range l {
			l[i] = randomValue(r, depth-1, built)
			vals[i] = types.DefaultTypeAdapter.NativeToValue(l[i])
		}
		if built && r.Intn(2) == 0 {
			return types.NewRefValList(types.DefaultTypeAdapter, vals)
		}
		return l
	}
	m, vals := map[string]any{}, map[ref.Val]ref.Val{}
	for range r.Intn(4) {
		k := []string{"a", "b", "c"}[r.Intn(3)]
		m[k] = randomValue(r, depth-1, built)
		vals[types.String(k)] = types.DefaultTypeAdapter.NativeToValue(m[k])
		if r.Intn(4) == 0 {
			vals[types.Int(1)] = types.String("x")
		}
	}
	if built && r.Intn(2) == 0 {
		return types.NewRefValMap(types.DefaultTypeAdapter, vals)
	}
	return m
}

// The comparisons of klados answer as cel-go's do, for values of inputs,
// values an expression built, and one of each.
func TestComparisonsAnswerAsCELDoes(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	r := rand.New(rand.NewSource(11))
	value := func() ref.Val { return types.DefaultTypeAdapter.NativeToValue(randomValue(r, 3, r.Intn(2) == 0)) }
	list := func() ref.Val {
		items := make([]ref.Val, r.Intn(5))
		for i := range items {
			items[i] = value()
		}
		return types.NewRefValList(types.DefaultTypeAdapter, items)
	}
	describe := func(v ref.Val) string { return fmt.Sprintf("%#v", v.Value()) }
	equal := 0
	for range 100_000 {
		m := &meter{left: math.MaxInt64}
		a, b := value(), value()
		want := types.Equal(a, b) == types.True
		if want {
			equal++
		}
		if got := m.equal(a, b, 0); got != want {
			t.Fatalf("%s == %s: %v, cel-go says %v", describe(a), describe(b), got, want)
		}
		la, lb := list(), list()
		for _, f := range []struct {
			name string
			run  func(*meter, call, *regexCache) ref.Val
			args call
		}{
			{"@in", runIn, call{a: a, b: lb, n: 2}},
			{"list_sets_contains_list", runSetsContains, call{a: la, b: lb, n: 2}},
			{"list_sets_equivalent_list", runSetsEquivalent, call{a: la, b: lb, n: 2}},
			{"list_sets_intersects_list", runSetsIntersects, call{a: la, b: lb, n: 2}},
			{"list_distinct", runDistinct, call{a: la, n: 1}},
		} {
			impl := impls[f.name]
			var want ref.Val
			switch {
			case impl.Binary != nil:
				want = impl.Binary(f.args.a, f.args.b)
			case impl.Unary != nil:
				want = impl.Unary(f.args.a)
			default:
				want = impl.Function(f.args.args()...)
			}
			if got := f.run(m, f.args, nil); describe(got) != describe(want) {
				t.Fatalf("%s of %s, %s: %v, cel-go says %v", f.name, describe(f.args.a), describe(la), got, want)
			}
		}
	}
	testza.AssertGreater(t, equal, 5_000)
}

func rules(n int, last string) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"host": fmt.Sprintf("h%d.example.com", i), "paths": []any{map[string]any{"path": "/", "type": "Prefix"}}}
	}
	out[n-1].(map[string]any)["host"] = last
	return out
}

// A comparison pays for what it looks at, to its first difference: what an
// ordinary spec == {} costs has nothing to do with how large spec is.
func TestAComparisonPaysToItsFirstDifference(t *testing.T) {
	spec := map[string]any{"rules": rules(600, "x"), "tls": rules(600, "x")}
	first := rules(600, "x")
	first[0] = map[string]any{"host": "other"}
	vars := map[string]any{
		"spec": spec, "status": map[string]any{"loadBalancer": map[string]any{}, "rules": rules(600, "x")},
		"same": map[string]any{"rules": rules(600, "x"), "tls": rules(600, "x")}, "first": first, "last": rules(600, "y"),
	}
	work := func(expr string, want bool) int64 {
		v, used, err := evaluate(t, expr, CellLimits(CellCostLimit), vars)
		testza.AssertNoError(t, err, expr)
		testza.AssertEqual(t, types.Bool(want), v, expr)
		return used.Work
	}
	for _, expr := range []string{
		"spec == {}", "{} == spec", "spec == {'a': 1, 'b': 2}", "spec.rules == []", "spec == status", "spec.rules == first", "spec in [status, {}]",
		"sets.contains([spec], [{}])", "sets.intersects([spec], [{}, status])",
	} {
		testza.AssertTrue(t, work(expr, false) < 1_000, expr)
	}
	testza.AssertTrue(t, work("spec != {}", true) < 1_000)
	testza.AssertTrue(t, work("[spec, {}, spec].distinct() != []", true) > 100_000)
	whole := work("spec == same", true)
	testza.AssertTrue(t, whole > 100_000 && whole < CellWorkLimit, whole)
	testza.AssertTrue(t, work("spec.rules == last", false) > 50_000)
	// The same every time, in whatever order Go gives the keys of a map.
	for range 20 {
		testza.AssertEqual(t, whole, work("spec == same", true))
		testza.AssertEqual(t, work("spec.tls[0] == first[0]", false), work("spec.tls[0] == first[0]", false))
	}
}

// touched is a list that counts how often an item of it is taken.
type touched struct {
	traits.Lister
	n *int
}

func (l touched) Get(i ref.Val) ref.Val { *l.n++; return l.Lister.Get(i) }
func (l touched) Value() any            { return l }

// Every item a comparison takes out of a list is charged, however little of
// it the answer needed.
func TestEveryItemACallTakesIsCharged(t *testing.T) {
	n := 0
	list := func(size int, item func(i int) ref.Val) ref.Val {
		items := make([]ref.Val, size)
		for i := range items {
			items[i] = item(i)
		}
		return touched{types.NewRefValList(types.DefaultTypeAdapter, items).(traits.Lister), &n}
	}
	number := func(i int) ref.Val { return types.Int(i * 7919 % 400) }
	numbers, nested := list(400, number), list(20, func(int) ref.Val { return list(20, number) })
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	seen := 0
	var each func(c hostileCall, rest []*cel.Type)
	each = func(c hostileCall, rest []*cel.Type) {
		if len(rest) > 0 {
			var xs []any
			switch rest[0].Kind() {
			case types.ListKind:
				xs = []any{numbers, nested}
			case types.DynKind, types.TypeParamKind:
				xs = []any{numbers, nested, int64(-1)}
			case types.StringKind:
				xs = []any{"%s"}
			case types.IntKind:
				xs = []any{int64(3)}
			}
			for _, x := range xs {
				each(hostileCall{name: c.name, id: c.id, args: append(slices.Clone(c.args), x), in: append(slices.Clone(c.in), constValue(len(c.args), x))}, rest[1:])
			}
			return
		}
		node, ok := c.planned(impls)
		if !ok {
			return
		}
		n = 0
		work := evalWork(t, node, PanelWorkLimit)
		seen += n
		if int64(n) > work/16+10 {
			t.Errorf("%s took %d items for %d units of work", c.id, n, work)
		}
	}
	for name, fn := range Default().Full().Functions() {
		if works[name].free || strings.HasPrefix(name, "cel.") {
			continue
		}
		for _, o := range fn.OverloadDecls() {
			each(hostileCall{name: name, id: o.ID()}, o.ArgTypes())
		}
	}
	testza.AssertGreater(t, seen, 100_000)
}

// What an expression makes the host do is what it is charged, also when each
// single call is small. Each of these took hundreds of times more.
func TestExpressionsAreChargedWhatTheyDo(t *testing.T) {
	tree := "[1, 1, 1, 1, 1, 1, 1, 1, 1, 1]"
	for i := range 5 {
		tree = fmt.Sprintf("cel.bind(x%d, %s, [x%d, x%d, x%d, x%d, x%d, x%d, x%d, x%d])", i, tree, i, i, i, i, i, i, i, i)
	}
	numbers := make([]any, 40_000)
	for i := range numbers {
		numbers[i] = int64(i)
	}
	items := make([]any, 30_000)
	for i := range items {
		items[i] = map[string]any{"n": int64(i)}
	}
	vars := map[string]any{"self": map[string]any{"items": items}, "l": numbers[:300], "long": numbers}
	per := cpuPerUnit(t)
	check := func(expr string, lim Limits) {
		t.Helper()
		prg, err := program(Default(), expr, lim)
		if err != nil {
			t.Fatalf("%.60s: %v", expr, err)
		}
		var used Usage
		best := time.Duration(math.MaxInt64)
		for range 3 {
			best = min(best, testenv.CPU(t, func() { _, used, _ = run(prg, vars) }))
		}
		if best > allowed(per, used) {
			t.Errorf("%s took %v of CPU time, charged %+v", expr[max(0, len(expr)-60):], best, used)
		}
	}
	for _, body := range []string{
		"self == {}", "self != {'a': 1}", "self in []", "self in [1]", "[self].distinct().size() == 1", "sets.contains([self], [])", "sets.contains([self], [1])",
		"b == []", "b in []", "b in [1]", "[b].distinct().size() == 1", "sets.intersects([b], [])", "[b, 1].distinct().size() == 1", "b == b", "self == self",
	} {
		check("cel.bind(b, dyn("+tree+"), l.filter(i, "+body+").size())", CellLimits(CellCostLimit))
	}
	// A loop is as long as its list, not as the square of it.
	for _, loop := range []string{"long.filter(x, x > 3).size()", "long.map(x, x).size()", "long.exists(x, x < 0)", "long.transformMap(i, x, x + 1).size()", "long.map(x, [x].filter(y, y > 1)).size()"} {
		check(loop, Limits{Cost: PanelCostBudget, Work: PanelWorkLimit, Interruptible: true})
	}
}

// The quick program of an expression gives what the tracked one gives, and
// leaves what may reach the cost limit to it.
func TestQuickProgramsGiveTheSameValues(t *testing.T) {
	long := strings.Repeat("a", 20_000)
	objs := []map[string]any{
		{"s": "ab", "t": "ab", "n": int64(3), "l": []any{int64(1), "x"}, "m": map[string]any{"k": "v"}, "status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}},
		{"s": strings.Repeat("a", 60), "t": strings.Repeat("a", 60), "n": int64(0), "l": []any{}, "m": map[string]any{}},
		{"s": long, "t": long, "n": 1.5, "l": []any{long}, "m": map[string]any{"k": long}},
		{},
	}
	quick, failed := 0, 0
	for _, expr := range []string{
		"s + t", "s + 'x' == 'abx'", "s == 'ab' && t != 'cd'", "s < t", "s.contains('b')", "s.contains(t)", "s.startsWith(t) || n > 2", "has(m.k) ? m.k : 'none'", "m.?k.orValue('d')", "m.?k.orValue('d') + s",
		"[s, t]", "{'a': s, 'b': n}", "l == []", "[1, 'x'] == l", "m == {'k': 'v'}", "m[s]", "l[n]", "string(n) + '/' + string(size(l))", "int(s)", "health(status)", "size(s) + size(m)", "!has(m.none)", "-n", "n / 0", "zz.a", "l != [] && l[0] == 1",
	} {
		prg, err := program(Default(), expr, CellLimits(CellCostLimit))
		testza.AssertNoError(t, err, expr)
		if prg.quick == nil {
			t.Errorf("%s has no quick program", expr)
			continue
		}
		for i, obj := range objs {
			v, err := prg.Value(obj)
			want, used, wantErr := prg.EvalFields(obj)
			if fmt.Sprint(err) != fmt.Sprint(wantErr) || err == nil && !(&meter{left: math.MaxInt64}).equal(v, want, 0) {
				t.Errorf("%s of object %d: %v, %v; the tracked program gives %v, %v (%+v)", expr, i, v, err, want, wantErr, used)
			}
			if quick++; err != nil {
				failed++
			}
		}
	}
	testza.AssertTrue(t, quick > 80 && failed > 20, quick, failed)
	for _, expr := range []string{"s == t", "l.exists(x, x == 1)", "1 in l", "s.matches('a')", "[" + strings.Repeat("s + t, ", 60) + "1]"} {
		prg, err := program(Default(), expr, CellLimits(CellCostLimit))
		testza.AssertNoError(t, err, expr)
		testza.AssertTrue(t, prg.quick == nil, expr)
	}
}

// allowed is the CPU time an evaluation that was charged used may take: a
// wide margin over what it stands for.
func allowed(per1000 time.Duration, used Usage) time.Duration {
	return 20 * per1000 * time.Duration(used.Cost*WorkPerCost+uint64(used.Work)+20_000) / 1000
}

// A deadline ends a comparison in its middle.
func TestDeadlineInterruptsAComparison(t *testing.T) {
	prg, err := program(Default(), "a == b", PanelLimits(PanelScalarCostLimit))
	testza.AssertNoError(t, err)
	vars, err := cel.NewActivation(map[string]any{"a": rules(5_000, "x"), "b": rules(5_000, "x")})
	testza.AssertNoError(t, err)
	_, whole, err := prg.Eval(context.Background(), vars)
	testza.AssertNoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, used, err := prg.Eval(ctx, vars)
	testza.AssertTrue(t, Interrupted(err), err)
	testza.AssertTrue(t, used.Work <= 2*interruptWork && whole.Work > 10*interruptWork, used, whole)
}

// Any expression is charged about what it makes the host do. A failure here
// is work nobody pays for: a call that measures, or loops, before it charges.
func FuzzExpressionsAreChargedWhatTheyDo(f *testing.F) {
	for _, expr := range []string{
		"self == {}", "self.items.filter(i, i == self).size()", "[self, self].distinct()", "self.items.map(i, i.n).sort()", "sets.contains([self], [1])",
		"cel.bind(a, [self, self], cel.bind(b, [a, a, a], [b, b] == [b, b]))", "self.items.transformMap(i, v, {i: v})", "text.substring(1, 9)", "text.split('').size()",
		"toJson(self.items)", "text.indexOf('ab')", "text.matches('(a|b)*c')", "'%s'.format([self])", "self.items.map(i, [i, i]).flatten().size()", "text.replace('a', text)",
		"self.items.groupBy(i, string(i.n)).size()", "l.sortBy(i, -i)", "l.exists(i, l.exists(j, i + j == 1))", "truncate(text, 3) + text.charAt(2)", "format.dns1123Label().validate(text)",
	} {
		f.Add(expr)
	}
	items, numbers := make([]any, 5_000), make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"n": int64(i)}
	}
	for i := range numbers {
		numbers[i] = int64(i)
	}
	vars := map[string]any{"self": map[string]any{"items": items}, "l": numbers, "text": strings.Repeat("a", 50_000)}
	per := cpuPerUnit(f)
	f.Fuzz(func(t *testing.T, expr string) {
		if len(expr) > 500 {
			return
		}
		prg, err := program(Default(), expr, CellLimits(CellCostLimit))
		if err != nil {
			return
		}
		var used Usage
		var took time.Duration
		for range 5 {
			// Coverage instrumentation slows cel-go more than the yardstick.
			if took = testenv.CPU(t, func() { _, used, _ = run(prg, vars) }); took <= 5*allowed(per, used) {
				return
			}
		}
		t.Errorf("%s took %v of CPU time, charged %+v", expr, took, used)
	})
}
