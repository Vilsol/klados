package celenv

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"

	"github.com/Vilsol/klados/internal/testenv"
)

// An environment with a function nobody bounded is refused, so a new helper
// cannot be forgotten.
func TestAFunctionWithoutAWorkBoundIsRefused(t *testing.T) {
	testza.AssertNoError(t, checkWorks(Default().Full()))
	env, err := Default().Full().Extend(cel.Function("shiny", cel.Overload("shiny_dyn", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(func(v ref.Val) ref.Val { return v }))))
	testza.AssertNoError(t, err)
	err = checkWorks(env)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "shiny")
	checked, iss := env.Compile("shiny(1)")
	testza.AssertNil(t, iss.Err())
	_, err = Plan(env, checked, CellLimits(CellCostLimit))
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "shiny has no work bound")

	declared := Default().Functions()
	for name := range works {
		testza.AssertTrue(t, slices.Contains(declared, name), name+" is bounded but no longer declared")
	}
}

// hostileArgs are values of a type that a call may have trouble with, of
// about n bytes.
func hostileArgs(ty *cel.Type, n int) []any {
	long := strings.Repeat("a", n)
	strs, nested := make([]any, n/16), map[string]any{}
	for i := range strs {
		strs[i] = fmt.Sprintf("key-%012d", i*7919%len(strs)) // not in order
	}
	for i := range n / 64 {
		nested[fmt.Sprintf("key-%d", i)] = map[string]any{"type": "Ready", "status": "True", "x": []any{int64(i)}}
	}
	if v, ok := opaqueValues()[ty.TypeName()]; ok {
		return []any{v}
	}
	switch ty.Kind() {
	case types.StringKind:
		return []any{long, strings.Repeat("a", n/2) + "b", strings.Repeat("a: [1]\n", n/7), "[" + strings.TrimSuffix(strings.Repeat("1,", n/2), ",") + "]", strings.Repeat("a,", n/2), "", ",", "(a|b)*c", "%s%s", "1e30000000"}
	case types.BytesKind:
		return []any{[]byte(long)}
	case types.IntKind:
		return []any{int64(2), int64(n), int64(1 << 40)}
	case types.UintKind:
		return []any{uint64(2)}
	case types.DoubleKind:
		return []any{1.5}
	case types.BoolKind:
		return []any{true}
	case types.TimestampKind:
		return []any{time.Unix(0, 0)}
	case types.DurationKind:
		return []any{time.Hour}
	case types.ListKind:
		return []any{strs, []any{long, long}, []any{strs, strs}}
	case types.MapKind:
		return []any{nested}
	case types.OpaqueKind:
		return []any{types.OptionalOf(types.String(long))}
	}
	return []any{long, strs, nested, map[string]any{"status": map[string]any{"conditions": strs}}, map[string]any{"matchLabels": nested}, "1Gi", "1e30000000", int64(3)}
}

// opaqueValues are values of the Kubernetes types by type name.
var opaqueValues = sync.OnceValue(func() map[string]ref.Val {
	out := map[string]ref.Val{}
	for _, expr := range []string{"quantity('1Gi')", "url('https://a.example/' + long)", "semver('1.2.3-' + long)", "format.dns1123Subdomain()"} {
		prg, err := program(Default(), expr, PanelLimits(ListCostLimit))
		if err != nil {
			panic(err)
		}
		v, _, err := run(prg, map[string]any{"long": strings.Repeat("a", 30_000)})
		if err != nil {
			panic(err)
		}
		out[v.Type().TypeName()] = v
	}
	return out
})

// hostileContainers are lists and maps that are much work for a call that
// looks through them: conditions and owners by the thousand, a list whose
// parts are shared until it is large only when it is expanded, and small ones
// to go with them.
func hostileContainers() []any {
	conds := make([]any, 20_000)
	for i := range conds {
		conds[i] = map[string]any{"type": fmt.Sprintf("T%d", i), "status": "True", "name": "x", "image": "a", "ready": true, "state": map[string]any{}}
	}
	status := map[string]any{"conditions": conds, "containerStatuses": conds, "initContainerStatuses": conds, "replicas": int64(3)}
	object := map[string]any{
		"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "x", "ownerReferences": conds}, "ownerReferences": conds,
		"spec": map[string]any{"containers": conds, "initContainers": conds, "conditions": conds}, "status": status, "conditions": conds,
	}
	tree := types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{types.Int(1), types.Int(1)})
	for range 12 {
		tree = types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{tree, tree})
	}
	inMap := types.NewRefValMap(types.DefaultTypeAdapter, map[ref.Val]ref.Val{types.String("a"): tree})
	return []any{object, status, conds, tree, inMap, []any{}, map[string]any{}, []any{object}, []any{object, object}, "", "Ready"}
}

func constValue(arg int, v any) interpreter.Interpretable {
	return interpreter.NewConstValue(int64(arg+2), types.DefaultTypeAdapter.NativeToValue(v))
}

// hostileCall is one call of an overload with hostile arguments.
type hostileCall struct {
	name, id string
	args     []any
	in       []interpreter.Interpretable
}

func (c hostileCall) String() string {
	s := c.id
	for _, a := range c.args {
		s += fmt.Sprintf(" %.40q", fmt.Sprintf("%T:%.20s", a, fmt.Sprint(a)))
	}
	return s
}

// raw is the call without any metering.
func (c hostileCall) raw(impls implementations) interpreter.Interpretable {
	impl := impls[c.id]
	if impl == nil {
		impl = impls[c.name]
	}
	return &meteredCall{id: 1, function: c.name, overload: c.id, args: c.in, impl: impl, work: work{own: true}}
}

// planned is the call as a program has it; false for one that is refused
// while it is planned (a constant pattern that is no regular expression).
func (c hostileCall) planned(impls implementations) (interpreter.Interpretable, bool) {
	if works[c.name].free {
		return c.raw(impls), impls[c.id] != nil
	}
	node, err := meterCalls(impls)(interpreter.NewCall(1, c.name, c.id, c.in, func(...ref.Val) ref.Val { return types.True }))
	return node, err == nil
}

// eachHostileCall gives every overload of the named functions (all of the
// environment, without a name) hostile arguments of every type.
func eachHostileCall(impls implementations, visit func(hostileCall), names ...string) {
	if len(names) == 0 {
		names = Default().Functions()
	}
	containers := hostileContainers()
	for _, name := range names {
		if name == orderedFn || name == stepFn || name == "cel.@block" {
			continue
		}
		for _, o := range Default().Full().Functions()[name].OverloadDecls() {
			if impls[o.ID()] == nil && impls[name] == nil && name != "_==_" && name != "_!=_" {
				continue // an operator that is no call
			}
			choices := make([][]any, len(o.ArgTypes()))
			for i, ty := range o.ArgTypes() {
				xs := hostileArgs(ty, 30_000)
				for _, c := range containers {
					_, list := types.DefaultTypeAdapter.NativeToValue(c).(traits.Lister)
					_, object := types.DefaultTypeAdapter.NativeToValue(c).(traits.Mapper)
					switch ty.Kind() {
					case types.DynKind, types.TypeParamKind, types.AnyKind:
						xs = append(xs, c)
					case types.ListKind:
						if list {
							xs = append(xs, c)
						}
					case types.MapKind:
						if object {
							xs = append(xs, c)
						}
					}
				}
				if len(choices) > 2 {
					xs = append(xs[:min(len(xs), 2)], xs[len(xs)/2])
				}
				choices[i] = xs
			}
			var each func(args []any)
			each = func(args []any) {
				if len(args) < len(choices) {
					for _, x := range choices[len(args)] {
						each(append(slices.Clone(args), x))
					}
					return
				}
				in := make([]interpreter.Interpretable, len(args))
				for i, a := range args {
					in[i] = constValue(i, a)
				}
				visit(hostileCall{name: name, id: o.ID(), args: args, in: in})
			}
			each(nil)
		}
	}
}

// evalWork evaluates node within budget and returns the work it was charged.
func evalWork(t testing.TB, node interpreter.Interpretable, budget int64) (used int64) {
	m := &meter{vars: interpreter.EmptyActivation(), left: budget}
	defer func() {
		used = budget - m.left
		if r := recover(); r != nil {
			if _, ok := r.(interpreter.EvalCancelledError); !ok {
				t.Errorf("panicked: %v", r)
			}
		}
	}()
	node.Eval(m)
	return
}

// What a function allocates is within its declared work, for every overload
// of the environment and hostile arguments of every type: a helper whose
// bound is forgotten or too low fails here.
func TestEveryFunctionAllocatesWithinItsWork(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	calls := 0
	eachHostileCall(impls, func(c hostileCall) {
		node, ok := c.planned(impls)
		if !ok {
			return
		}
		calls++
		var work int64
		got := allocated1(func() { work = evalWork(t, node, PanelWorkLimit) })
		if got > 8*uint64(work)+(256<<10) {
			t.Errorf("%s allocated %d bytes for %d units of work", c, got, work)
		}
	})
	testza.AssertGreater(t, calls, 1000)
}

// cpuPerUnit is the CPU time one unit of work takes here and now: the race
// detector and a slow machine stretch it like everything else. Its measure
// is the comparison of two large values, charged part by part.
func cpuPerUnit(t testing.TB) time.Duration {
	big := hostileContainers()[1]
	a, b := types.DefaultTypeAdapter.NativeToValue(big), types.DefaultTypeAdapter.NativeToValue(big)
	per := time.Duration(math.MaxInt64)
	for range 3 {
		m := &meter{left: math.MaxInt64}
		spent := testenv.CPU(t, func() { m.equal(a, b, 0) })
		per = min(per, spent*1000/time.Duration(math.MaxInt64-m.left))
	}
	return max(per, 1000) // of 1,000 units
}

// overspent reports whether a call took far more CPU time than the work it
// was charged stands for, on the best of several runs. The margin is wide:
// what it is there to find is wrong by a factor that grows with the data.
func overspent(t testing.TB, node interpreter.Interpretable, per1000 time.Duration) (took time.Duration, work int64, over bool) {
	took = math.MaxInt64
	for range 5 {
		took = min(took, testenv.CPU(t, func() { work = evalWork(t, node, CellWorkLimit) }))
		if took <= 20*per1000*time.Duration(work+5_000)/1000 {
			return took, work, false
		}
	}
	return took, work, true
}

// No call does much more than it is charged, for every overload and hostile
// arguments of every type: allocations do not show a function that only
// computes, or one that measures its arguments for a small charge.
func TestEveryFunctionComputesWithinItsWork(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	per := cpuPerUnit(t)
	calls := 0
	eachHostileCall(impls, func(c hostileCall) {
		node, ok := c.planned(impls)
		if !ok {
			return
		}
		calls++
		if took, work, over := overspent(t, node, per); over {
			t.Errorf("%s took %v of CPU time for %d units of work", c, took, work)
		}
	})
	testza.AssertGreater(t, calls, 1000)
}

// The test above finds a function wrongly marked as free, one that only
// computes included.
func TestAFunctionWronglyMarkedFreeIsFound(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	per := cpuPerUnit(t)
	for _, name := range []string{
		"_==_", "_!=_", "@in", "distinct", "sort", "@sortByAssociatedKeys", "sets.contains", "sets.equivalent", "sets.intersects",
		"validate", "indexOf", "lastIndexOf", "toJson", "toYaml", "fromJson", "fromYaml", "condition", "readiness", "health",
	} {
		found := false
		eachHostileCall(impls, func(c hostileCall) {
			if !found {
				_, _, found = overspent(t, c.raw(impls), per)
			}
		}, name)
		if !found {
			t.Errorf("nothing shows that %s is not free", name)
		}
	}
}

// No call panics, whatever it is given: arguments of the wrong type are
// refused by the function, not by what measures them.
func TestCallsOfOddArgumentsAreErrors(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	plan := meterCalls(impls)
	odd := []any{nil, "", "a", int64(-1), int64(math.MaxInt64), uint64(1), math.NaN(), true, []byte("x"), []any{}, []any{nil, "x", []any{int64(1)}}, map[string]any{"a": nil}, time.Unix(0, 0), time.Second, types.OptionalNone, types.OptionalOf(types.String("x"))}
	for _, name := range Default().Functions() {
		arity := map[int]bool{}
		for _, o := range Default().Full().Functions()[name].OverloadDecls() {
			arity[len(o.ArgTypes())] = true
		}
		// What only macros call gets the types they give it.
		if works[name].free || strings.Contains(name, "@") || impls[name] == nil && name != "_==_" && name != "_!=_" {
			continue
		}
		for n := range arity {
			var each func(args []any)
			each = func(args []any) {
				if len(args) < n {
					for i, x := range odd {
						if n > 2 && len(args) == n-1 && i%3 != 0 {
							continue
						}
						each(append(slices.Clone(args), x))
					}
					return
				}
				in := make([]interpreter.Interpretable, n)
				for i, a := range args {
					in[i] = interpreter.NewConstValue(int64(i+2), types.DefaultTypeAdapter.NativeToValue(a))
				}
				node, err := plan(interpreter.NewCall(1, name, "", in, func(...ref.Val) ref.Val { return types.True }))
				if err != nil {
					return
				}
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(interpreter.EvalCancelledError); !ok {
							t.Errorf("%s of %v panicked: %v", name, args, r)
						}
					}
				}()
				node.Eval(&meter{vars: interpreter.EmptyActivation(), left: PanelWorkLimit})
			}
			if n <= 3 {
				each(nil)
			}
		}
	}
}

func allocated1(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// evaluate runs expr under lim and returns its value, usage and error.
func evaluate(t *testing.T, expr string, lim Limits, vars map[string]any) (ref.Val, Usage, error) {
	t.Helper()
	prg, err := program(Default(), expr, lim)
	testza.AssertNoError(t, err, expr)
	return run(prg, vars)
}

// Each of these handled megabytes to gigabytes for a cost of a few units.
// Now they stop at the work budget, before the call that would pass it.
func TestCallsAreRefusedBeforeTheyRun(t *testing.T) {
	big := strings.Repeat("a", 200_000)
	doubled := "[1, 1]"
	for i := range 20 {
		doubled = fmt.Sprintf("cel.bind(x%d, %s, [x%d, x%d, x%d])", i, doubled, i, i, i)
	}
	vars := map[string]any{"big": big, "needle": strings.Repeat("a", 100_000) + "b", "list": make([]any, 5_000), "m": map[string]any{"a": big}}
	for _, expr := range []string{
		"big.indexOf(needle)", "big.lastIndexOf(needle)",
		"big.matches('(.?){1000}b')", "regex.extract(big, '(.?){1000}b')", "regex.extractAll(big, '(.?){1000}b')", "regex.replace(big, '(.?){1000}b', '')",
		// Every match looks at the text to its end.
		"regex.extractAll(big, 'a*b|a').size()", "regex.replace(big, 'a*b|a', 'x')",
		"lists.range(60).map(i, big.split('')).size()",
		"[big, big, big, big].map(s, s.lowerAscii().upperAscii().substring(1).reverse()).size()",
		"[big, big, big, big].map(s, toYaml({'x': [s, s]})).size()",
		"list.distinct().size()",
		"sets.equivalent(list + [1], list + [2])",
		doubled, "toJson(" + doubled + ")", "'%s'.format([" + doubled + "])", "[" + doubled + "].flatten().flatten().size() + size(toYaml(" + doubled + "))",
		doubled + " == " + doubled, doubled + " in [" + doubled + "]", "sets.contains([" + doubled + "], [" + doubled + "])",
	} {
		name := expr[max(0, len(expr)-80):]
		prg, err := program(Default(), expr, CellLimits(CellCostLimit))
		testza.AssertNoError(t, err, name)
		var used Usage
		got := allocated(func() { _, used, err = run(prg, vars) })
		if err == nil {
			t.Errorf("%s: no error (%+v)", name, used)
			continue
		}
		testza.AssertTrue(t, LimitExceeded(err), name+": "+err.Error())
		testza.AssertFalse(t, Interrupted(err))
		testza.AssertTrue(t, got < 32<<20, fmt.Sprintf("%s allocated %d bytes", name, got))
		testza.AssertTrue(t, used.Work <= CellWorkLimit && used.Cost <= CellCostLimit, fmt.Sprintf("%s: %+v", name, used))
	}
}

// A list added to itself took 2^n steps to tell its size.
func TestListsAddedToThemselvesStayCheap(t *testing.T) {
	expr := "[1]"
	for i := range 12 {
		expr = fmt.Sprintf("cel.bind(x%d, %s, x%d + x%d)", i, expr, i, i)
	}
	v, used, err := evaluate(t, "size("+expr+")", CellLimits(CellCostLimit), nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, types.Int(4096), v)
	testza.AssertTrue(t, used.Work < 1<<19, used)
	runCases(t, map[string]any{"a": []any{int64(1)}, "none": []any{}}, []helperCase{
		{"a + [2, 'x'] + none + a", []any{int64(1), int64(2), "x", int64(1)}, ""},
		{"none + none", []any{}, ""},
		{"(a + a)[1]", int64(1), ""},
		{"a.map(x, x) + a", []any{int64(1), int64(1)}, ""},
		{"a + 1", nil, "no such overload"},
	})
}

// Kubernetes' parser works out every digit of a quantity like 1e30000000,
// and never ends for some; the exponent of a string field of any custom
// resource is not to be trusted.
func TestQuantitiesWithHugeExponentsAreRefused(t *testing.T) {
	for _, q := range []string{"1e30000000", "1e2000000000", "1.5e2000000000", "123456789012345678901e200000000", "1e-2000000000", "1E30000000", " 1e+0030000000 ", strings.Repeat("9", 1000)} {
		vars := map[string]any{"q": q}
		for _, expr := range []string{"byteCount(q)", "cores(q)", "ratio(q, 1)", "percent(1, q)", "formatQuantity(q)", "quantity(q).isGreaterThan(quantity('1'))"} {
			_, _, err := evaluate(t, expr, CellLimits(CellCostLimit), vars)
			if err == nil || !strings.Contains(err.Error(), "out of range") && !strings.Contains(err.Error(), "too long") {
				t.Errorf("%s with %.40s: %v", expr, q, err)
			}
		}
		v, _, err := evaluate(t, "isQuantity(q)", CellLimits(CellCostLimit), vars)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, types.False, v)
		_, err = ParseQuantity(q)
		testza.AssertNotNil(t, err)
	}
	for _, q := range []string{"1Gi", "250m", "1E", "1Ei", "1e3", "1E3", "12e-3", " 5k "} {
		_, err := ParseQuantity(q)
		testza.AssertNoError(t, err, q)
	}
}

// Any chain of macros of the environment grows with its text, not with a
// power of it: a macro that copies what it is called on fails here.
func TestMacrosDoNotCopyTheirTarget(t *testing.T) {
	size := func(expr string) int {
		p, err := Default().Parse(expr)
		testza.AssertNoError(t, err, expr)
		if err != nil {
			return 0
		}
		return nodes(p.Ast)
	}
	args := []string{"", "x", "x, x", "x, y, x", "x, y, x, x"}
	macros := 0
	for _, m := range Default().Full().Macros() {
		if m.Function() == "bind" || m.Function() == "has" || strings.HasPrefix(m.Function(), "@") {
			continue
		}
		a := args[min(m.ArgCount(), len(args)-1)]
		if !m.IsReceiverStyle() || m.ArgCount() == 0 {
			continue
		}
		link := "." + m.Function() + "(" + a + ")"
		if _, err := Default().Parse("a" + link); err != nil {
			continue // math.greatest and the like
		}
		macros++
		one, two, eight := size("a"+link), size("a"+strings.Repeat(link, 2)), size("a"+strings.Repeat(link, 8))
		testza.AssertTrue(t, eight <= one+7*(two-one)+8, fmt.Sprintf("%s: %d, %d and %d nodes for 1, 2 and 8 links", link, one, two, eight))
	}
	testza.AssertGreater(t, macros, 10)

	p, err := Default().Parse("a.?b" + strings.Repeat(".optMap(x, x)", 200))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, nodes(p.Ast) < 5_000, nodes(p.Ast))
	_, err = Default().Parse("[" + strings.Repeat("a,", MaxNodes) + "a]")
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "parts, more than")
}

func TestOptionalMacros(t *testing.T) {
	runCases(t, map[string]any{"m": map[string]any{"a": map[string]any{"b": int64(2)}, "opt": int64(7)}}, []helperCase{
		{"m.?a.optMap(x, x.b + 1).orValue(0)", int64(3), ""},
		{"m.?none.optMap(x, x.b + 1).orValue(0)", int64(0), ""},
		{"m.?none.optMap(x, x.b).hasValue()", false, ""},
		{"m.?a.optFlatMap(x, x.?b).orValue(0)", int64(2), ""},
		{"m.?a.optFlatMap(x, x.?c).orValue(0)", int64(0), ""},
		{"m.?a.optMap(x, m.?opt.optMap(y, y + x.b).orValue(0)).orValue(-1)", int64(9), ""},
		{"m.?a.optMap(x, x.b).optMap(x, x * 2).optMap(x, x * 2).orValue(0)", int64(8), ""},
	})
	_, err := Default().Parse("m.optMap(x.y, 1)")
	testza.AssertContains(t, err.Error(), "optMap() variable name must be a simple identifier")
}

// The metered find-all gives what Go's gives, whatever the pattern looks
// at before a match.
func TestMeteredRegexMatchesGo(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	atoms := []string{"a", "b", ".", "\\b", "^", "$", "(?m:^)", "(?m:$)", "\\B", "a*", "b+", "(a|b)", "[^a]", "é", "\\s", "a??", "(?i:A)", "\\Qa.b\\E", "\\n"}
	text := func() string {
		var b strings.Builder
		for range r.Intn(12) {
			b.WriteString([]string{"a", "b", " ", "\n", "é", "a.b", "\xff"}[r.Intn(7)])
		}
		return b.String()
	}
	matched := 0
	for range 20_000 {
		var p strings.Builder
		for range 1 + r.Intn(4) {
			p.WriteString(atoms[r.Intn(len(atoms))])
			if r.Intn(8) == 0 {
				p.WriteString("|")
			}
		}
		std, err := regexp.Compile(p.String())
		if err != nil {
			continue
		}
		m := &meter{left: PanelWorkLimit}
		var cache regexCache
		re, err := cache.get(m, "test", p.String())
		testza.AssertNoError(t, err)
		s := text()
		var got [][]int
		testza.AssertNoError(t, re.each(m, "test", s, func(match []int) error {
			got = append(got, match)
			return nil
		}))
		want := std.FindAllStringSubmatchIndex(s, -1)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%q in %q: %v, Go gives %v", p.String(), s, got, want)
		}
		matched += len(want)
	}
	testza.AssertGreater(t, matched, 1000)
}

// A deadline stops an evaluation between two calls and between two steps of
// a loop, and no call is longer than the budget.
func TestDeadlineInterrupts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, expr := range []string{"lists.range(50000).map(i, i).size()", "lists.range(100).map(i, big.lowerAscii()).size()"} {
		prg, err := program(Default(), expr, PanelLimits(PagedRowsCostLimit))
		testza.AssertNoError(t, err)
		vars, _ := cel.NewActivation(map[string]any{"big": strings.Repeat("a", 50_000)})
		_, used, err := prg.Eval(ctx, vars)
		testza.AssertNotNil(t, err)
		testza.AssertTrue(t, Interrupted(err), err)
		testza.AssertFalse(t, LimitExceeded(err))
		testza.AssertTrue(t, used.Cost < 2_000 && used.Work < 2<<20, used)
	}
}

// A computed map key is hashed: a long one is work too.
func TestComputedKeysAreCharged(t *testing.T) {
	vars := map[string]any{"m": map[string]any{"k": "v"}, "k": "k", "big": strings.Repeat("k", 100_000)}
	_, small, err := evaluate(t, "m[k]", CellLimits(CellCostLimit), vars)
	testza.AssertNoError(t, err)
	_, large, err := evaluate(t, "m[?big].hasValue() || m.?k[?big].hasValue() || 'x' in m", CellLimits(CellCostLimit), vars)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int64(0), small.Work)
	testza.AssertTrue(t, large.Work >= 100_000, large)
	_, _, err = evaluate(t, "lists.range(100).map(i, m[?big].hasValue()).size()", CellLimits(CellCostLimit), vars)
	testza.AssertTrue(t, LimitExceeded(err), err)
}

// Two keys that read the same as text gave one or the other, by Go's map
// order.
func TestKeysThatCollideAreAnError(t *testing.T) {
	for _, expr := range []string{"toJson({1: 'int', '1': 'string'})", "toYaml({1: 'int', '1': 'string'})"} {
		for range 50 {
			_, _, err := evaluate(t, expr, CellLimits(CellCostLimit), nil)
			testza.AssertNotNil(t, err)
			testza.AssertContains(t, err.Error(), "two keys of a map are the same as text")
		}
	}
}

// The type of a value an expression builds grows with the expression, not
// with a power of it: {x: x} had x's type twice, and a chain of 16 took the
// type checker seconds.
func TestTypesStaySmall(t *testing.T) {
	for _, link := range []string{"{x%d: x%[2]d}", "{'a': x%d, 'b': x%[2]d}", "[x%d, x%[2]d]", "{x%d: x%[2]d}.transformMap(k, v, {k: v})", "[1].transformMapEntry(i, v, {x%d: x%[2]d})", "optional.of({x%d: x%[2]d})", "[x%d].map(y, {y: y})"} {
		expr, end := "cel.bind(x0, [1], ", ")"
		links := 10
		for i := range links {
			expr += fmt.Sprintf("cel.bind(x%d, "+link+", ", i+1, i)
			end += ")"
		}
		p, err := Default().Parse(expr + fmt.Sprintf("x%d", links) + end)
		testza.AssertNoError(t, err, link)
		checked, iss := p.Env.Check(p.Ast)
		testza.AssertNoError(t, iss.Err(), link)
		testza.AssertTrue(t, len(checked.OutputType().String()) < 1_000, link)
	}
	// A longer chain is refused before the type checker sees it: its work
	// grows with the cube of the depth.
	for _, link := range []string{"[x%d]", "{'a': x%d}", "[x%d].map(y, [y])", "[x%d].transformMap(k, v, v)", "optional.of(x%d)"} {
		expr := "x"
		for i := range 60 {
			expr = fmt.Sprintf("cel.bind(x%d, %s, "+link+")", i, expr, i)
		}
		_, err := Default().Parse(expr)
		testza.AssertNotNil(t, err, link)
		testza.AssertContains(t, err.Error(), "deep, more than 24")
	}
	deployment := "{'apiVersion': 'apps/v1', 'spec': {'template': {'spec': {'containers': [{'env': [{'name': 'a', 'valueFrom': {'secretKeyRef': {'name': [[[spec.x]]]}}}]}]}}}}"
	_, err := program(Default(), deployment, CellLimits(CellCostLimit))
	testza.AssertNoError(t, err)
}

// An error message does not write out a list or map: it would be in Go's map
// order, and as large as the value is when it is expanded.
func TestErrorsDoNotWriteOutValues(t *testing.T) {
	doubled := "dyn([1, 1])"
	for i := range 20 {
		doubled = fmt.Sprintf("cel.bind(x%d, %s, dyn([x%d, x%d, x%d]))", i, doubled, i, i, i)
	}
	vars := map[string]any{"m": map[string]any{"a": int64(1), "b": int64(2), "c": int64(3)}}
	for _, v := range []string{"m", doubled} {
		for _, expr := range []string{"[%s].join()", "['a', %s].join(',')", "[?%s]", "{?'a': %s}", "{%s: 1}", "{?%s: optional.of(1)}", "optional.unwrap([%s])", "[%s].unwrapOpt()", "m[%s]", "[1][%s]", "{'a': 1}[?%s]"} {
			expr = fmt.Sprintf(expr, v)
			name := expr[:min(len(expr), 40)]
			first := ""
			for range 20 {
				_, _, err := evaluate(t, expr, CellLimits(CellCostLimit), vars)
				if err == nil {
					t.Errorf("%s: no error", name)
					break
				}
				if first == "" {
					first = err.Error()
				}
				testza.AssertEqual(t, first, err.Error(), name)
				testza.AssertTrue(t, len(first) < 200, name+": "+first[:min(len(first), 300)])
			}
		}
	}
	// Scalars are named as before.
	runCases(t, nil, []helperCase{
		{"['a', 1].join()", nil, "join: invalid input: 1"},
		{"[?dyn(1)]", nil, "cannot initialize optional list element from non-optional value 1"},
		{"{?'a': dyn(1)}", nil, "cannot initialize optional entry 'a' from non-optional value 1"},
		{"{?'a': optional.of(1), ?'b': optional.none(), 'c' + 'd': 2}", map[string]any{"a": int64(1), "cd": int64(2)}, ""},
		{"[1, ?optional.of(2), ?optional.none()]", []any{int64(1), int64(2)}, ""},
	})
}

// substring, charAt and truncate read a text no further than they must: the
// start of a long annotation is what a column shows of it.
func TestTheStartOfALongTextIsCheap(t *testing.T) {
	vars := map[string]any{"s": strings.Repeat("aaaaaaé\n", 100_000)}
	for expr, want := range map[string]string{
		"s.substring(0, 8)": "aaaaaaé\n", "s.substring(8, 10)": "aa", "s.charAt(6)": "é", "truncate(s, 3)": "aa…",
		"[s, s, s].map(x, x.substring(0, 2)).join(' ')": "aa aa aa",
	} {
		v, used, err := evaluate(t, expr, CellLimits(CellCostLimit), vars)
		testza.AssertNoError(t, err, expr)
		testza.AssertEqual(t, types.String(want), v, expr)
		testza.AssertTrue(t, used.Work < 1_000 && used.Cost < 100, expr, used)
	}
	_, _, err := evaluate(t, "lists.range(20).map(i, s.substring(1)).size()", CellLimits(CellCostLimit), vars)
	testza.AssertTrue(t, LimitExceeded(err), err)
	_, _, err = evaluate(t, "lists.range(20).map(i, s.substring(400000, 400002)).size()", CellLimits(CellCostLimit), vars)
	testza.AssertTrue(t, LimitExceeded(err), err)
}

func TestSubstringAndCharAtAnswerAsCELDoes(t *testing.T) {
	impls, err := implementationsOf(Default().Full())
	testza.AssertNoError(t, err)
	r := rand.New(rand.NewSource(3))
	for range 50_000 {
		var b strings.Builder
		for range r.Intn(8) {
			b.WriteString([]string{"a", "é", "\xff", "\xe2\x82", "🙂", "\ufffd"}[r.Intn(6)])
		}
		s, i, j := types.String(b.String()), types.Int(r.Intn(11)-1), types.Int(r.Intn(11)-1)
		m := &meter{left: math.MaxInt64}
		for _, f := range []struct {
			id   string
			run  func(*meter, call, *regexCache) ref.Val
			args call
		}{
			{"string_char_at_int", runCharAt, call{a: s, b: i, n: 2}},
			{"string_substring_int", runSubstring, call{a: s, b: i, n: 2}},
			{"string_substring_int_int", runSubstring, call{a: s, b: i, c: j, n: 3}},
		} {
			impl := impls[f.id]
			var want ref.Val
			if impl.Binary != nil && f.args.n == 2 {
				want = impl.Binary(s, i)
			} else {
				want = impl.Function(f.args.args()...)
			}
			if got := f.run(m, f.args, nil); fmt.Sprintf("%T %q", got, got) != fmt.Sprintf("%T %q", want, want) {
				t.Fatalf("%s of %q, %d, %d: %q, cel-go gives %q", f.id, string(s), i, j, got, want)
			}
		}
	}
}

// The type checker's time grows with the square of an expression. One of
// 30 KB that is all conditions compiles; one that would take many seconds
// is refused before it is checked.
func TestLongExpressionsCompileOrAreRefused(t *testing.T) {
	list := func(item string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	for _, expr := range []string{
		list("a == 'some-value' ? 'text' : 'b'", 900), strings.TrimSuffix(strings.Repeat("a == 'x' || ", 2_400), " || "), list("a.?b.orValue('')", 1_600),
		list("'abcdefgh'", 9_000), list("a['example.com/annotation']", 800), "[" + strings.Repeat("a.exists(x, x.b == 'c'),", 300) + "]",
	} {
		_, err := program(Default(), expr, CellLimits(CellCostLimit))
		testza.AssertNoError(t, err, expr[:40])
		testza.AssertTrue(t, Default().CheckWork(expr) < MaxCheckWork, expr[:40])
	}
	for _, expr := range []string{list("{}", 9_990), list("[]", 9_900), list("a in b", 2_490), list("a[b]", 2_490), list("optional.none()", 4_900), list("a in {1: a}", 1_990)} {
		_, err := Default().Parse(expr)
		testza.AssertNotNil(t, err, expr[:20])
		testza.AssertContains(t, err.Error(), "for its types to be checked")
	}
}
