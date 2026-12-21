package celenv

import (
	"slices"
	"strings"

	"github.com/google/cel-go/cel"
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

func orderedLib() cel.EnvOption {
	return cel.Function(orderedFn, cel.Overload("klados_ordered",
		[]*cel.Type{cel.TypeParamType("T")}, cel.TypeParamType("T"), cel.UnaryBinding(ordered)))
}

// orderComprehensions wraps the range of every comprehension of a in
// orderedFn. An expression without comprehensions is not changed.
func orderComprehensions(a *cel.Ast) {
	native := a.NativeRep()
	var comps []ast.Expr
	ast.PostOrderVisit(native.Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() == ast.ComprehensionKind {
			comps = append(comps, e)
		}
	}))
	if len(comps) == 0 {
		return
	}
	fac := ast.NewExprFactory()
	next := ast.MaxID(native) + 1
	for _, e := range comps {
		c := e.AsComprehension()
		call := fac.NewCall(next, orderedFn, c.IterRange())
		next++
		if c.HasIterVar2() {
			e.SetKindCase(fac.NewComprehensionTwoVar(e.ID(), call, c.IterVar(), c.IterVar2(), c.AccuVar(), c.AccuInit(), c.LoopCondition(), c.LoopStep(), c.Result()))
		} else {
			e.SetKindCase(fac.NewComprehension(e.ID(), call, c.IterVar(), c.AccuVar(), c.AccuInit(), c.LoopCondition(), c.LoopStep(), c.Result()))
		}
	}
}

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

// keyIterator gives keys in order. It looks for the first few one by one,
// and sorts the rest only when they are asked for: exists and all often
// stop early.
type keyIterator[K any] struct {
	traits.Iterator
	keys    []K
	next    int
	sorted  bool
	compare func(a, b K) int
	val     func(K) ref.Val
}

const keysBeforeSort = 3

func newKeyIterator[K any](keys []K, compare func(a, b K) int, val func(K) ref.Val) traits.Iterator {
	return &keyIterator[K]{Iterator: types.NewRefValList(types.DefaultTypeAdapter, nil).(traits.Lister).Iterator(), keys: keys, compare: compare, val: val}
}

func (it *keyIterator[K]) HasNext() ref.Val { return types.Bool(it.next < len(it.keys)) }

func (it *keyIterator[K]) Next() ref.Val {
	if it.next >= len(it.keys) {
		return nil
	}
	if rest := it.keys[it.next:]; !it.sorted {
		if it.next < keysBeforeSort {
			least := 0
			for i := range rest {
				if it.compare(rest[i], rest[least]) < 0 {
					least = i
				}
			}
			rest[0], rest[least] = rest[least], rest[0]
		} else {
			slices.SortFunc(rest, it.compare)
			it.sorted = true
		}
	}
	k := it.keys[it.next]
	it.next++
	return it.val(k)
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
