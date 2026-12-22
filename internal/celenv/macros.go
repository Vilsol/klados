package celenv

import (
	"math"
	"strconv"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/parser"
)

// The list macros of section 5.3 expand to a map comprehension that the
// interpreter runs and costs like any other, and one call that folds its
// result in Go:
//
//	list.countBy(x, key)    @kladosCountBy(list.map(x, key))
//	list.groupBy(x, key)    @kladosGroupBy(list.map(x, [key, x]))
//	list.sumBy(x, number)   @kladosSumBy(list.map(x, number))
//
// A name that starts with @ cannot be written in an expression.
const (
	countByFn = "@kladosCountBy"
	groupByFn = "@kladosGroupBy"
	sumByFn   = "@kladosSumBy"
)

func listMacros() []cel.Macro {
	return []cel.Macro{
		cel.ReceiverMacro("countBy", 2, func(eh parser.ExprHelper, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			return wrapMap(eh, countByFn, target, args)
		}),
		cel.ReceiverMacro("groupBy", 2, func(eh parser.ExprHelper, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			if args[0].Kind() == ast.IdentKind {
				args = []ast.Expr{args[0], eh.NewList(args[1], eh.NewIdent(args[0].AsIdent()))}
			}
			return wrapMap(eh, groupByFn, target, args)
		}),
		cel.ReceiverMacro("sumBy", 2, func(eh parser.ExprHelper, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			return wrapMap(eh, sumByFn, target, args)
		}),
	}
}

func wrapMap(eh parser.ExprHelper, fn string, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
	mapped, err := parser.MakeMap(eh, target, args)
	if err != nil {
		return nil, err
	}
	return eh.NewCall(fn, mapped), nil
}

// groupKey is a grouping key as a string: strings as they are, numbers and
// bools as written, null "".
func groupKey(name string, v ref.Val) (string, ref.Val) {
	switch k := unopt(v).(type) {
	case types.String:
		return string(k), nil
	case types.Int:
		return strconv.FormatInt(int64(k), 10), nil
	case types.Uint:
		return strconv.FormatUint(uint64(k), 10), nil
	case types.Double:
		return strconv.FormatFloat(float64(k), 'f', -1, 64), nil
	case types.Bool:
		return strconv.FormatBool(bool(k)), nil
	case types.Null:
		return "", nil
	}
	return "", errorf("%s: a key must be a string, number, bool or null, not %s", name, describe(v))
}

func countBy(v ref.Val) ref.Val {
	out := map[string]int64{}
	for it := v.(traits.Lister).Iterator(); it.HasNext() == types.True; {
		k, err := groupKey("countBy", it.Next())
		if err != nil {
			return err
		}
		out[k]++
	}
	return types.DefaultTypeAdapter.NativeToValue(out)
}

func groupBy(v ref.Val) ref.Val {
	groups := map[string][]ref.Val{}
	for it := v.(traits.Lister).Iterator(); it.HasNext() == types.True; {
		// The macro makes pairs; nothing else can call this.
		pair, ok := it.Next().(traits.Lister)
		if !ok {
			return errorf("groupBy: not a list of pairs")
		}
		k, err := groupKey("groupBy", pair.Get(types.Int(0)))
		if err != nil {
			return err
		}
		groups[k] = append(groups[k], pair.Get(types.Int(1)))
	}
	out := make(map[ref.Val]ref.Val, len(groups))
	for k, items := range groups {
		out[types.String(k)] = types.NewRefValList(types.DefaultTypeAdapter, items)
	}
	return types.NewRefValMap(types.DefaultTypeAdapter, out)
}

func sumBy(v ref.Val) ref.Val {
	var sum float64
	for it := v.(traits.Lister).Iterator(); it.HasNext() == types.True; {
		switch n := unopt(it.Next()).(type) {
		case types.Int:
			sum += float64(n)
		case types.Uint:
			sum += float64(n)
		case types.Double:
			sum += float64(n)
		default:
			return errorf("sumBy: %s is no number", describe(n))
		}
	}
	if math.IsInf(sum, 0) || math.IsNaN(sum) {
		return errorf("sumBy: out of range")
	}
	return types.Double(sum)
}

// optionalMacros replace cel-go's optMap and optFlatMap, which copy the
// expression they are called on: a chain of them doubles at every link.
// These bind it once.
//
//	target.optMap(x, e)     cel.bind(@opt, target, @opt.hasValue() ? optional.of(cel.bind(x, @opt.value(), e)) : optional.none())
//	target.optFlatMap(x, e) the same without optional.of
func optionalMacros() []cel.Macro {
	bind := func(name string, wrap bool) cel.Macro {
		return cel.ReceiverMacro(name, 2, func(eh parser.ExprHelper, target ast.Expr, args []ast.Expr) (ast.Expr, *common.Error) {
			if args[0].Kind() != ast.IdentKind {
				return nil, eh.NewError(args[0].ID(), name+"() variable name must be a simple identifier")
			}
			const opt = "@opt"
			mapped := bindVar(eh, args[0].AsIdent(), eh.NewMemberCall("value", eh.NewIdent(opt)), args[1])
			if wrap {
				mapped = eh.NewCall("optional.of", mapped)
			}
			return bindVar(eh, opt, target, eh.NewCall(operators.Conditional,
				eh.NewMemberCall("hasValue", eh.NewIdent(opt)), mapped, eh.NewCall("optional.none"))), nil
		})
	}
	return []cel.Macro{bind("optMap", true), bind("optFlatMap", false)}
}

// bindVar is cel.bind(name, value, result).
func bindVar(eh parser.ExprHelper, name string, value, result ast.Expr) ast.Expr {
	return eh.NewComprehension(eh.NewList(), "#unused", name, value, eh.NewLiteral(types.False), eh.NewIdent(name), result)
}
