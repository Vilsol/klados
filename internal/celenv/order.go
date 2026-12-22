package celenv

import (
	"slices"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/checker"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"
)

// Map iteration order. Go iterates a map in a random order, and so did
// every comprehension over a CEL map (input maps and maps an expression
// builds alike): m.map(k, k) gave its keys in a different order from one
// evaluation to the next, so a template's model and a Projector cell could
// change with no change to their input. Parse wraps the range of every
// comprehension, which is what every macro over a map (map, filter, all,
// exists, exists_one, the two-variable forms, transformList, transformMap,
// countBy, groupBy, sumBy) expands to, in orderedFn: a map is iterated in
// the order of its keys sorted, anything else is returned as it is. The
// other ways a map becomes ordered output already sort: string formatting
// of a map (ext.Strings), toJson and toYaml, selectorString.
const orderedFn = "@ordered"

func identity(name, id string, f func(ref.Val) ref.Val) cel.EnvOption {
	return cel.Function(name, cel.Overload(id, []*cel.Type{cel.TypeParamType("T")}, cel.TypeParamType("T"), cel.UnaryBinding(f)))
}

// plannedNodes are the functions Parse writes into expressions; meterCalls
// plans each as a plain node, not a call.
func plannedNodes() []cel.EnvOption {
	return []cel.EnvOption{
		identity(orderedFn, "klados_ordered", ordered),
		identity(stepFn, "klados_step", func(v ref.Val) ref.Val { return v }),
		cel.CostEstimatorOptions(checker.OverloadCostEstimate("klados_step", func(checker.CostEstimator, *checker.AstNode, []checker.AstNode) *checker.CallEstimate {
			return &checker.CallEstimate{}
		})),
		identity(optionalFn, "klados_optional", optionalItem),
		// The key's type is not told: a literal {x: x} has a type twice as
		// large as x's, so a chain of them doubles at every link, and the type
		// checker with it.
		cel.Function(keyFn, cel.Overload("klados_key", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(mapKey))),
	}
}

// prepare rewrites a parsed expression: it orders its comprehensions and
// checks what list and map literals are made of. An expression that has
// neither is not changed.
func prepare(a *cel.Ast) {
	native := a.NativeRep()
	var changed []ast.Expr
	ast.PostOrderVisit(native.Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		switch e.Kind() {
		case ast.ComprehensionKind, ast.ListKind, ast.MapKind:
			changed = append(changed, e)
		}
	}))
	if len(changed) == 0 {
		return
	}
	fac := ast.NewExprFactory()
	next := ast.MaxID(native)
	wrap := func(fn string, e ast.Expr) ast.Expr {
		next++
		return fac.NewCall(next, fn, e)
	}
	for _, e := range changed {
		switch e.Kind() {
		case ast.ComprehensionKind:
			c := e.AsComprehension()
			call, step := wrap(orderedFn, c.IterRange()), wrap(stepFn, c.LoopStep())
			if c.HasIterVar2() {
				e.SetKindCase(fac.NewComprehensionTwoVar(e.ID(), call, c.IterVar(), c.IterVar2(), c.AccuVar(), c.AccuInit(), c.LoopCondition(), step, c.Result()))
			} else {
				e.SetKindCase(fac.NewComprehension(e.ID(), call, c.IterVar(), c.AccuVar(), c.AccuInit(), c.LoopCondition(), step, c.Result()))
			}
		case ast.ListKind:
			l := e.AsList()
			if len(l.OptionalIndices()) == 0 {
				continue
			}
			elems := slices.Clone(l.Elements())
			for _, i := range l.OptionalIndices() {
				elems[i] = wrap(optionalFn, elems[i])
			}
			e.SetKindCase(fac.NewList(e.ID(), elems, l.OptionalIndices()))
		case ast.MapKind:
			entries, rewrite := slices.Clone(e.AsMap().Entries()), false
			for i, ent := range entries {
				me := ent.AsMapEntry()
				k, v := me.Key(), me.Value()
				if k.Kind() != ast.LiteralKind {
					k = wrap(keyFn, k)
				}
				if me.IsOptional() {
					v = wrap(optionalFn, v)
				}
				if k != me.Key() || v != me.Value() {
					entries[i], rewrite = fac.NewMapEntry(ent.ID(), k, v, me.IsOptional()), true
				}
			}
			if rewrite {
				e.SetKindCase(fac.NewMap(e.ID(), entries))
			}
		}
	}
}

// optionalFn wraps what an optional entry of a literal ({?'a': x}, [?x]) is
// given, and keyFn a computed key. cel-go puts a value that does not belong
// there into its error message, whole, and a list or map is written in Go's
// map order and expanded; the check names its type instead.
const (
	optionalFn = "@optional"
	keyFn      = "@key"
)

func optionalItem(v ref.Val) ref.Val {
	if _, ok := v.(*types.Optional); !ok && !isScalar(v) && !types.IsUnknownOrError(v) {
		return errorf("cannot initialize an optional entry from a non-optional %s", v.Type().TypeName())
	}
	return v
}

func mapKey(v ref.Val) ref.Val {
	if !isScalar(v) && !types.IsUnknownOrError(v) {
		return errorf("a map key must be a string, a number or a bool, not a %s", v.Type().TypeName())
	}
	return v
}

// stepFn wraps the step of every comprehension. cel-go's cost tracker keeps
// the values of an iteration on its stack to the end of the loop, and looks
// through the whole stack at every step: a loop took time in proportion to
// the square of its length, 0.6 s for a filter of 20,000 items. The tracker
// drops from its stack everything above the arguments of a call; stepEval is
// a call whose argument is its own value of the iteration before.
const stepFn = "@step"

type stepEval struct {
	id   int64
	step interpreter.Interpretable
}

func (s stepEval) ID() int64                             { return s.id }
func (s stepEval) Eval(a interpreter.Activation) ref.Val { return s.step.Eval(a) }
func (s stepEval) Function() string                      { return stepFn }
func (s stepEval) OverloadID() string                    { return stepFn }
func (s stepEval) Args() []interpreter.Interpretable     { return []interpreter.Interpretable{s} }

// checkedEval is what meterCalls plans a call of optionalFn or keyFn as.
type checkedEval struct {
	id    int64
	arg   interpreter.Interpretable
	check func(ref.Val) ref.Val
}

func (c checkedEval) ID() int64 { return c.id }

func (c checkedEval) Eval(a interpreter.Activation) ref.Val { return c.check(c.arg.Eval(a)) }

// orderedEval is what meterCalls plans an orderedFn call as. It is no
// function call to the cost tracker: as a call, every comprehension of the
// Projector's cells cost two allocations per evaluation for the tracker's
// argument bookkeeping (cel-go's evalUnary.Args and dropArgs), lists
// included. orderedEval costs nothing and allocates nothing for a list; the
// sort of a map's keys is charged as work.
type orderedEval struct {
	id  int64
	arg interpreter.Interpretable
}

func (o orderedEval) ID() int64 { return o.id }

func (o orderedEval) Eval(a interpreter.Activation) ref.Val {
	v := o.arg.Eval(a)
	m, ok := v.(traits.Mapper)
	if !ok {
		return v
	}
	n, _ := m.Size().(types.Int)
	if n < 2 {
		return v
	}
	if work := int64(n) * sortKeyWork; work > freeWork {
		meterOf(a).charge(work, "iterating a map")
	}
	return orderedMap{m}
}

// sortKeyWork is the work of taking one key of a map in order.
const sortKeyWork = 128

func ordered(v ref.Val) ref.Val {
	m, ok := v.(traits.Mapper)
	if !ok {
		return v
	}
	return orderedMap{m}
}

// orderedMap is a map whose iteration gives its keys sorted: strings by
// bytes, numbers by value, bools false first; mixed kinds by kind.
type orderedMap struct{ traits.Mapper }

func (m orderedMap) Iterator() traits.Iterator {
	if n, ok := m.Mapper.Value().(map[string]any); ok {
		keys := make([]string, 0, len(n))
		for k := range n {
			keys = append(keys, k)
		}
		return newKeyIterator(keys, strings.Compare, func(k string) ref.Val { return types.String(k) })
	}
	var keys []ref.Val
	for it := m.Mapper.Iterator(); it.HasNext() == types.True; {
		keys = append(keys, it.Next())
	}
	return newKeyIterator(keys, compareKeys, func(k ref.Val) ref.Val { return k })
}

// keyOrder gives keys in order. It looks for the first few one by one, and
// sorts the rest only when they are asked for: exists, all and a comparison
// often stop early.
type keyOrder[K any] struct {
	keys    []K
	next    int
	compare func(a, b K) int
}

const keysBeforeSort = 3

func (o *keyOrder[K]) more() bool { return o.next < len(o.keys) }

// work is the work of the next take.
func (o *keyOrder[K]) work() int64 {
	rest := int64(len(o.keys) - o.next)
	switch {
	case o.next < keysBeforeSort:
		return rest * keyWork
	case o.next == keysBeforeSort:
		return rest * keySortWork
	}
	return 0
}

func (o *keyOrder[K]) take() K {
	rest := o.keys[o.next:]
	if o.next < keysBeforeSort {
		least := 0
		for i := range rest {
			if o.compare(rest[i], rest[least]) < 0 {
				least = i
			}
		}
		rest[0], rest[least] = rest[least], rest[0]
	} else if o.next == keysBeforeSort {
		slices.SortFunc(rest, o.compare)
	}
	o.next++
	return rest[0]
}

// keyIterator is a keyOrder as a CEL iterator.
type keyIterator[K any] struct {
	traits.Iterator
	keyOrder[K]
	val func(K) ref.Val
}

func newKeyIterator[K any](keys []K, compare func(a, b K) int, val func(K) ref.Val) traits.Iterator {
	return &keyIterator[K]{
		Iterator: types.NewRefValList(types.DefaultTypeAdapter, nil).(traits.Lister).Iterator(),
		keyOrder: keyOrder[K]{keys: keys, compare: compare}, val: val,
	}
}

func (it *keyIterator[K]) HasNext() ref.Val { return types.Bool(it.more()) }

func (it *keyIterator[K]) Next() ref.Val {
	if !it.more() {
		return nil
	}
	return it.val(it.take())
}

func compareKeys(a, b ref.Val) int {
	switch {
	case keyLess(a, b):
		return -1
	case keyLess(b, a):
		return 1
	}
	return 0
}

func keyLess(a, b ref.Val) bool {
	ka, kb := keyRank(a), keyRank(b)
	if ka != kb {
		return ka < kb
	}
	switch x := a.(type) {
	case types.String:
		return strings.Compare(string(x), string(b.(types.String))) < 0
	case types.Int:
		return x < b.(types.Int)
	case types.Uint:
		return x < b.(types.Uint)
	case types.Bool:
		return !bool(x) && bool(b.(types.Bool))
	case types.Double:
		return x < b.(types.Double)
	}
	return false
}

func keyRank(v ref.Val) int {
	switch v.(type) {
	case types.Bool:
		return 0
	case types.Int:
		return 1
	case types.Uint:
		return 2
	case types.Double:
		return 3
	case types.String:
		return 4
	}
	return 5
}
