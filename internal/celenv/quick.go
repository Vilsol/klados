package celenv

import (
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/interpreter"
)

// Quick programs. cel-go's cost tracker takes a third of the time of a small
// expression, and most cells are small: no loop, a few steps. The cost of
// such an expression is known before it runs, but for the length of the
// strings its calls get; while those are short it cannot reach the limit, so
// it is planned without the tracker. A call that gets a longer one ends the
// quick program, and the value comes from the tracked one, as does every
// value whose cost somebody asks for.

// quickCalls are the functions whose cost is quickCallCost at most while
// their strings are freeWork bytes together.
var quickCalls = map[string]bool{
	operators.LogicalAnd: true, operators.LogicalOr: true, operators.LogicalNot: true, operators.Conditional: true,
	operators.Equals: true, operators.NotEquals: true, operators.Less: true, operators.LessEquals: true, operators.Greater: true, operators.GreaterEquals: true,
	operators.Add: true, operators.Subtract: true, operators.Multiply: true, operators.Divide: true, operators.Modulo: true, operators.Negate: true,
	operators.Index: true, operators.OptIndex: true, operators.OptSelect: true, optionalFn: true, keyFn: true,
	"or": true, "orValue": true, "hasValue": true, "value": true, "optional.none": true, "optional.of": true, "optional.ofNonZeroValue": true,
	"size": true, "string": true, "int": true, "double": true, "bool": true, "dyn": true, "contains": true, "startsWith": true, "endsWith": true,
	"controllerRef": true, "health": true,
}

const (
	quickCallCost = 20
	unbounded     = 1 << 40
)

// costBound is the most e can cost, by cel-go's count, in a quick program.
func costBound(e ast.Expr) uint64 {
	switch e.Kind() {
	case ast.LiteralKind:
		return 0
	case ast.IdentKind:
		return 1
	case ast.SelectKind:
		return 2 + costBound(e.AsSelect().Operand())
	case ast.ListKind:
		n := uint64(10)
		for _, x := range e.AsList().Elements() {
			n += costBound(x)
		}
		return n
	case ast.MapKind:
		n := uint64(30)
		for _, x := range e.AsMap().Entries() {
			n += costBound(x.AsMapEntry().Key()) + costBound(x.AsMapEntry().Value())
		}
		return n
	case ast.CallKind:
		c := e.AsCall()
		fn, args := c.FunctionName(), c.Args()
		if !quickCalls[fn] {
			return unbounded
		}
		n := uint64(quickCallCost)
		if fn == operators.Equals || fn == operators.NotEquals {
			// A tenth of the size of the smaller side, whatever it is.
			size := min(literalSize(args[0]), literalSize(args[1]))
			if size == unbounded {
				return unbounded
			}
			n += size
		}
		if c.IsMemberFunction() {
			n += costBound(c.Target())
		}
		for _, x := range args {
			n += costBound(x)
		}
		return n
	}
	return unbounded
}

// literalSize is the size of a value that is written out.
func literalSize(e ast.Expr) uint64 {
	switch e.Kind() {
	case ast.LiteralKind:
		return max(1, uint64(length(e.AsLiteral())))
	case ast.ListKind:
		return uint64(e.AsList().Size())
	case ast.MapKind:
		return uint64(e.AsMap().Size())
	}
	return unbounded
}

// planQuick plans checked without the cost tracker, or not at all.
func planQuick(env *cel.Env, checked *cel.Ast, lim Limits) (cel.Program, error) {
	if lim.Interruptible || costBound(checked.NativeRep().Expr()) > lim.Cost {
		return nil, nil
	}
	return env.Program(checked, cel.EvalOptions(cel.OptOptimize))
}

// tooLongForQuick ends a quick program.
var tooLongForQuick = interpreter.EvalCancelledError{Message: "a string is too long for a quick program", Cause: interpreter.CostLimitExceeded}

// Value is the value of an expression whose variables are the fields of obj,
// as EvalFields gives it, without what it cost.
func (p *Program) Value(obj map[string]any) (ref.Val, error) {
	if p.quick != nil {
		m := meters.Get().(*meter)
		*m = meter{vars: interpreter.EmptyActivation(), fields: obj, left: p.limits.Work, quick: true}
		val, _, err := p.quick.Eval(m)
		if err == nil {
			err = m.chargeResult(val)
		}
		done := m.quick
		m.release()
		if done {
			return val, err
		}
	}
	val, _, err := p.EvalFields(obj)
	return val, err
}
