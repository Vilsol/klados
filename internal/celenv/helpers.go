package celenv

import (
	"math"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/checker"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"
)

// The klados helper library (docs/PLUGIN_UI.md, section 5.3). Every helper
// is pure and deterministic and reads nothing but its arguments. None
// panics: a helper that cannot do its work returns a CEL error, which puts
// the element (or the cell) in its error state, and names itself in the
// message. A helper that reads an absent thing says so in its result
// instead: an empty optional, "", false, or the Unknown state.
//
// A helper has a cost, below, and a bound of its work in works (work.go);
// without the bound the environment does not build.

// cost is a helper's declared cost: base plus per for every unit of the size
// of argument arg (string characters, list items, map entries), or of the
// conditions of an object for the condition helpers. arg < 0 is a fixed
// cost.
type cost struct {
	base uint64
	per  float64
	arg  int
	// conditions sizes the argument by its conditions list.
	conditions bool
	// result sizes the result instead of an argument (serialisers).
	result bool
}

func fixed(c uint64) cost { return cost{base: c, arg: -1} }

func linear(base uint64, per float64, arg int) cost { return cost{base: base, per: per, arg: arg} }

func (c cost) actual(args []ref.Val, result ref.Val) *uint64 {
	total := c.base
	if c.arg >= 0 || c.result {
		var size uint64
		switch {
		case c.result:
			size = sizeOf(result)
		case c.arg >= len(args):
		case c.conditions:
			size = uint64(len(conditionsOf(args[c.arg])))
		default:
			size = sizeOf(args[c.arg])
		}
		total += uint64(math.Ceil(float64(size) * c.per))
	}
	return &total
}

func sizeOf(v ref.Val) uint64 {
	if s, ok := v.(traits.Sizer); ok {
		if n, ok := s.Size().(types.Int); ok && n > 0 {
			return uint64(n)
		}
	}
	return 1
}

func (c cost) estimate(est checker.CostEstimator, target *checker.AstNode, args []checker.AstNode) *checker.CallEstimate {
	out := checker.CostEstimate{Min: c.base, Max: c.base}
	if c.arg >= 0 && c.arg < len(args) && !c.result {
		size := checker.UnknownSizeEstimate()
		if s := est.EstimateSize(args[c.arg]); s != nil {
			size = *s
		} else if s := args[c.arg].ComputedSize(); s != nil {
			size = *s
		}
		out = out.Add(checker.CostEstimate{Min: size.Min, Max: size.Max}.MultiplyByCostFactor(c.per))
	} else if c.result {
		out = out.Add(checker.UnknownCostEstimate().MultiplyByCostFactor(c.per))
	}
	return &checker.CallEstimate{CostEstimate: out}
}

type overload struct {
	id     string
	args   []*cel.Type
	result *cel.Type
	fn     func(args ...ref.Val) ref.Val
	cost   cost
}

type helper struct {
	name      string
	overloads []overload
}

var (
	dyn       = cel.DynType
	str       = cel.StringType
	strMap    = cel.MapType(cel.StringType, cel.StringType)
	dynMap    = cel.MapType(cel.StringType, cel.DynType)
	optDyn    = cel.OptionalType(cel.DynType)
	optStamp  = cel.OptionalType(cel.TimestampType)
	optDynMap = cel.OptionalType(dynMap)
)

func unary(f func(ref.Val) ref.Val) func(...ref.Val) ref.Val {
	return func(a ...ref.Val) ref.Val { return f(a[0]) }
}

func binary(f func(ref.Val, ref.Val) ref.Val) func(...ref.Val) ref.Val {
	return func(a ...ref.Val) ref.Val { return f(a[0], a[1]) }
}

// helpers is the library: names and signatures as section 5.3 gives them,
// with the deviations its "Helper notes" list.
func helpers() []helper {
	return []helper{
		// Time
		{"toTime", []overload{{"klados_toTime_dyn", []*cel.Type{dyn}, optStamp, unary(toTime), fixed(2)}}},
		{"t", []overload{{"klados_t_dyn", []*cel.Type{dyn}, cel.TimestampType, unary(toTimestamp), fixed(2)}}},
		{"fraction", []overload{{"klados_fraction_dyn_dyn_dyn", []*cel.Type{dyn, dyn, dyn}, cel.DoubleType, func(a ...ref.Val) ref.Val { return fraction(a[0], a[1], a[2]) }, fixed(6)}}},
		{"seconds", []overload{{"klados_seconds_dyn", []*cel.Type{dyn}, cel.DoubleType, unary(seconds), fixed(2)}}},
		{"formatDuration", []overload{
			{"klados_formatDuration_duration", []*cel.Type{cel.DurationType}, str, unary(func(d ref.Val) ref.Val { return formatDuration(d, types.Int(2)) }), fixed(2)},
			{"klados_formatDuration_duration_int", []*cel.Type{cel.DurationType, cel.IntType}, str, binary(formatDuration), fixed(2)},
		}},
		// Quantities
		{"cores", []overload{{"klados_cores_dyn", []*cel.Type{dyn}, cel.DoubleType, unary(cores), fixed(2)}}},
		{"byteCount", []overload{{"klados_byteCount_dyn", []*cel.Type{dyn}, cel.IntType, unary(byteCount), fixed(2)}}},
		{"ratio", []overload{{"klados_ratio_dyn_dyn", []*cel.Type{dyn, dyn}, cel.DoubleType, binary(ratio), fixed(4)}}},
		{"percent", []overload{{"klados_percent_dyn_dyn", []*cel.Type{dyn, dyn}, cel.IntType, binary(percent), fixed(4)}}},
		{"formatQuantity", []overload{
			{"klados_formatQuantity_dyn", []*cel.Type{dyn}, str, unary(func(q ref.Val) ref.Val { return formatQuantity(q, types.String("auto")) }), fixed(3)},
			{"klados_formatQuantity_dyn_string", []*cel.Type{dyn, str}, str, binary(formatQuantity), fixed(3)},
		}},
		// Conditions
		{"condition", []overload{{"klados_condition_dyn_string", []*cel.Type{dyn, str}, optDynMap, binary(condition), cost{base: 1, per: 0.1, arg: 0, conditions: true}}}},
		{"conditionStatus", []overload{{"klados_conditionStatus_dyn_string", []*cel.Type{dyn, str}, str, binary(conditionStatus), cost{base: 1, per: 0.1, arg: 0, conditions: true}}}},
		{"isTrue", []overload{{"klados_isTrue_dyn_string", []*cel.Type{dyn, str}, cel.BoolType, binary(isTrue), cost{base: 1, per: 0.1, arg: 0, conditions: true}}}},
		{"readiness", []overload{{"klados_readiness_dyn", []*cel.Type{dyn}, strMap, unary(readiness), cost{base: 4, per: 0.5, arg: 0, conditions: true}}}},
		{"conditionTone", []overload{
			{"klados_conditionTone_dyn", []*cel.Type{dyn}, str, unary(func(c ref.Val) ref.Val { return conditionTone(c, types.NullValue) }), fixed(2)},
			{"klados_conditionTone_dyn_dyn", []*cel.Type{dyn, dyn}, str, binary(conditionTone), linear(2, 0.1, 1)},
		}},
		// Tones and formatting
		{"toneOf", []overload{{"klados_toneOf_dyn", []*cel.Type{dyn}, str, unary(toneOf), fixed(2)}}},
		{"plural", []overload{
			{"klados_plural_dyn_string", []*cel.Type{dyn, str}, str, binary(func(n, one ref.Val) ref.Val { return plural(n, one, one.(types.String)+"s") }), fixed(2)},
			{"klados_plural_dyn_string_string", []*cel.Type{dyn, str, str}, str, func(a ...ref.Val) ref.Val { return plural(a[0], a[1], a[2]) }, fixed(2)},
		}},
		{"truncate", []overload{{"klados_truncate_string_int", []*cel.Type{str, cel.IntType}, str, binary(truncate), fixed(2)}}},
		{"humanize", []overload{{"klados_humanize_dyn", []*cel.Type{dyn}, str, unary(humanize), fixed(2)}}},
		// Kubernetes
		{"ref", []overload{{"klados_ref_string_string_string", []*cel.Type{str, str, str}, strMap, func(a ...ref.Val) ref.Val { return objectRef(a[0], a[1], a[2]) }, fixed(1)}}},
		{"refOf", []overload{
			{"klados_refOf_dyn", []*cel.Type{dyn}, strMap, unary(func(r ref.Val) ref.Val { return refOf(r, types.String(""), types.String("")) }), fixed(2)},
			{"klados_refOf_dyn_string", []*cel.Type{dyn, str}, strMap, binary(func(r, ns ref.Val) ref.Val { return refOf(r, ns, types.String("")) }), fixed(2)},
			{"klados_refOf_dyn_string_string", []*cel.Type{dyn, str, str}, strMap, func(a ...ref.Val) ref.Val { return refOf(a[0], a[1], a[2]) }, fixed(2)},
		}},
		{"selectorString", []overload{{"klados_selectorString_dyn", []*cel.Type{dyn}, str, unary(selectorString), linear(2, 0.5, 0)}}},
		{"matchesSelector", []overload{{"klados_matchesSelector_dyn_dyn", []*cel.Type{dyn, dyn}, cel.BoolType, binary(matchesSelector), linear(2, 0.5, 1)}}},
		{"parseImage", []overload{{"klados_parseImage_string", []*cel.Type{str}, strMap, unary(parseImage), linear(1, 0.1, 0)}}},
		{"fromJson", []overload{{"klados_fromJson_string", []*cel.Type{str}, dyn, unary(fromJSON), linear(1, 0.1, 0)}}},
		{"fromYaml", []overload{{"klados_fromYaml_string", []*cel.Type{str}, dyn, unary(fromYAML), linear(1, 0.25, 0)}}},
		{"toJson", []overload{{"klados_toJson_dyn", []*cel.Type{dyn}, str, unary(toJSON), cost{base: 1, per: 0.1, result: true}}}},
		{"toYaml", []overload{{"klados_toYaml_dyn", []*cel.Type{dyn}, str, unary(toYAML), cost{base: 1, per: 0.25, result: true}}}},
		{"dig", []overload{{"klados_dig_dyn_string", []*cel.Type{dyn, str}, optDyn, binary(dig), linear(1, 0.2, 1)}}},
		// The functions that macros expand to.
		{countByFn, []overload{{"klados_countBy_list", []*cel.Type{cel.ListType(dyn)}, cel.MapType(str, cel.IntType), unary(countBy), linear(1, 0.1, 0)}}},
		{groupByFn, []overload{{"klados_groupBy_list", []*cel.Type{cel.ListType(dyn)}, cel.MapType(str, cel.ListType(dyn)), unary(groupBy), linear(1, 0.2, 0)}}},
		{sumByFn, []overload{{"klados_sumBy_list", []*cel.Type{cel.ListType(dyn)}, cel.DoubleType, unary(sumBy), linear(1, 0.1, 0)}}},
		{agoFn, []overload{{"klados_ago", []*cel.Type{dyn, dyn}, str, binary(ago), fixed(2)}}},
		{messageFn, []overload{{"klados_message", []*cel.Type{dyn, str, dyn}, str, func(a ...ref.Val) ref.Val { return message(a[0], a[1], a[2]) }, fixed(2)}}},
	}
}

// helperLib is the helper library as a cel.Library: declarations, macros
// and both cost models (the checker's estimate, the interpreter's actual).
type helperLib struct{}

func (helperLib) LibraryName() string { return "klados.helpers" }

func (helperLib) CompileOptions() []cel.EnvOption {
	var opts []cel.EnvOption
	var estimates []checker.CostOption
	for _, h := range helpers() {
		var ols []cel.FunctionOpt
		for _, o := range h.overloads {
			ols = append(ols, cel.Overload(o.id, o.args, o.result, cel.FunctionBinding(o.fn)))
			estimates = append(estimates, checker.OverloadCostEstimate(o.id, o.cost.estimate))
		}
		opts = append(opts, cel.Function(h.name, ols...))
	}
	opts = append(opts, cel.Macros(append(append(listMacros(), messageMacros()...), agoMacro())...), cel.CostEstimatorOptions(estimates...))
	return opts
}

// ProgramOptions is empty: the helpers' actual costs are charged by the
// environment's one cost estimator (costs).
func (helperLib) ProgramOptions() []cel.ProgramOption { return nil }

// estimator charges the actual cost of every klados helper. One shared estimator, not cost tracker options: cel-go builds a
// tracker for each evaluation and applies its options to a fresh map, which
// cost a template panel about a quarter of its time with one option per
// helper overload.
type estimator map[string]interpreter.FunctionTracker

func (e estimator) CallCost(function, overloadID string, args []ref.Val, result ref.Val) *uint64 {
	if f, ok := e[overloadID]; ok {
		return f(args, result)
	}
	if function == stepFn {
		return new(uint64)
	}
	return nil
}

var costs = sync.OnceValue(func() estimator {
	e := estimator{}
	for _, h := range helpers() {
		for _, o := range h.overloads {
			e[o.id] = o.cost.actual
		}
	}
	return e
})

// unopt reads through an optional: an empty one is null.
func unopt(v ref.Val) ref.Val {
	if o, ok := v.(*types.Optional); ok {
		if !o.HasValue() {
			return types.NullValue
		}
		return o.GetValue()
	}
	return v
}

func errorf(format string, args ...any) ref.Val {
	return types.NewErr(format, args...)
}
