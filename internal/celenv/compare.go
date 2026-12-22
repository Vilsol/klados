package celenv

import (
	"slices"
	"strings"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

// Comparisons. cel-go compares two values to their end or their first
// difference and tells nobody how far it went; measuring them beforehand is
// itself work, as large as the larger value, for a comparison that may end at
// once. So the comparisons of klados are its own: they charge each pair of
// parts before looking at it, and a program that runs out of budget or time
// ends in the middle of one. The answers are cel-go's.
//
// Maps are compared in the order of their keys: what a comparison costs, and
// so whether a budget covers it, is the same every time.

const (
	// pairWork is the work of comparing two values, beside their text, and
	// boxWork that of taking an item out of a CEL list or map.
	pairWork = 32
	boxWork  = 48
	// keyWork is the work of listing or passing over one key of a map, and
	// keySortWork that of sorting it.
	keyWork     = 12
	keySortWork = 100
)

// equal is types.Equal of two values, each a CEL value or a plain value of an
// input.
func (m *meter) equal(a, b any, depth int) bool {
	m.charge(pairWork, "a comparison")
	if x, ok := textOf(a); ok {
		if y, ok := textOf(b); ok {
			return m.equalText(x, y)
		}
	}
	a, b = inputOf(a), inputOf(b)
	switch x := a.(type) {
	case bool:
		if y, ok := b.(bool); ok {
			return x == y
		}
	case int64:
		if y, ok := b.(int64); ok {
			return x == y
		}
	case nil:
		if b == nil {
			return true
		}
	case map[string]any:
		switch y := b.(type) {
		case map[string]any:
			return m.equalObjects(x, y, depth)
		case []any:
			return false
		}
	case []any:
		switch y := b.(type) {
		case map[string]any:
			return false
		case []any:
			if len(x) != len(y) {
				return false
			}
			for i := range x {
				if !m.equal(x[i], y[i], depth+1) {
					return false
				}
			}
			return true
		}
	}
	return m.equalVals(types.DefaultTypeAdapter.NativeToValue(a), types.DefaultTypeAdapter.NativeToValue(b), depth)
}

func textOf(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case types.String:
		return string(t), true
	}
	return "", false
}

// inputOf is the plain value behind v when v is a list or map of an input
// object; anything else is v.
func inputOf(v any) any {
	switch t := v.(type) {
	case traits.MutableLister, traits.MutableMapper:
		return v
	case traits.Mapper:
		if n, ok := t.Value().(map[string]any); ok {
			return n
		}
	case traits.Lister:
		if n, ok := t.Value().([]any); ok {
			return n
		}
	}
	return v
}

func (m *meter) equalText(x, y string) bool {
	if len(x) != len(y) {
		return false
	}
	if n := int64(len(x)) / 8; n > 0 {
		m.charge(n, "a comparison")
	}
	return x == y
}

func (m *meter) equalObjects(x, y map[string]any, depth int) bool {
	if len(x) != len(y) {
		return false
	}
	if len(x) == 0 {
		return true
	}
	m.charge(int64(len(x))*2*keyWork, "a comparison")
	var few [8]string
	keys := keyOrder[string]{keys: few[:0], compare: strings.Compare}
	if len(x) > len(few) {
		keys.keys = make([]string, 0, len(x))
	}
	// Keys that differ are found before any value is looked into. The loop
	// goes on after the first, so that it costs the same in every order.
	same := true
	for k := range x {
		if n := int64(len(k)); n > freeWork {
			m.charge(n, "a comparison")
		}
		if same {
			_, same = y[k]
		}
		keys.keys = append(keys.keys, k)
	}
	if !same {
		return false
	}
	for keys.more() {
		m.charge(keys.work(), "a comparison")
		if k := keys.take(); !m.equal(x[k], y[k], depth+1) {
			return false
		}
	}
	return true
}

// equalVals compares two CEL values of which not both are of an input.
func (m *meter) equalVals(a, b ref.Val, depth int) bool {
	if isScalar(a) || isScalar(b) {
		return types.Equal(a, b) != types.False
	}
	if depth > MaxValueDepth {
		panic(tooMuchWork("a comparison"))
	}
	switch x := a.(type) {
	case *types.Optional:
		y, ok := b.(*types.Optional)
		if !ok || !x.HasValue() || !y.HasValue() {
			return ok && x.HasValue() == y.HasValue()
		}
		return m.equal(x.GetValue(), y.GetValue(), depth+1)
	case traits.Mapper:
		y, ok := b.(traits.Mapper)
		n := sizeOfList(x)
		if !ok || n != sizeOfList(y) {
			return false
		}
		m.charge(n*(keyWork+boxWork), "a comparison")
		keys := keyOrder[ref.Val]{keys: make([]ref.Val, 0, n), compare: compareKeys}
		for it := x.Iterator(); it.HasNext() == types.True; {
			keys.keys = append(keys.keys, it.Next())
		}
		for keys.more() {
			m.charge(keys.work()+2*boxWork, "a comparison")
			k := keys.take()
			if n := length(k); n > freeWork {
				m.charge(3*n, "a comparison")
			}
			xv, _ := x.Find(k)
			yv, found := y.Find(k)
			if !found || !m.equal(xv, yv, depth+1) {
				return false
			}
		}
		return true
	case traits.Lister:
		y, ok := b.(traits.Lister)
		n := sizeOfList(x)
		if !ok || n != sizeOfList(y) {
			return false
		}
		for i := types.Int(0); i < types.Int(n); i++ {
			m.charge(2*boxWork, "a comparison")
			if !m.equal(x.Get(i), y.Get(i), depth+1) {
				return false
			}
		}
		return true
	}
	m.charge(int64(opaqueSize(a)+opaqueSize(b)), "a comparison")
	return types.Equal(a, b) != types.False
}

// contains is whether an item of l equals v.
func (m *meter) contains(l traits.Lister, v ref.Val, what string) bool {
	if in, ok := inputOf(l).([]any); ok {
		for _, x := range in {
			m.charge(itemWork-pairWork, what)
			if m.equal(v, x, 0) {
				return true
			}
		}
		return false
	}
	for i, n := types.Int(0), types.Int(sizeOfList(l)); i < n; i++ {
		m.charge(boxWork, what)
		if m.equal(v, l.Get(i), 0) {
			return true
		}
	}
	return false
}

func runEquals(m *meter, c call, _ *regexCache) ref.Val {
	if !bothContainers(c) {
		return nil
	}
	return types.Bool(m.equal(c.a, c.b, 0))
}

func runNotEquals(m *meter, c call, _ *regexCache) ref.Val {
	if !bothContainers(c) {
		return nil
	}
	return types.Bool(!m.equal(c.a, c.b, 0))
}

func runIn(m *meter, c call, _ *regexCache) ref.Val {
	l, ok := c.b.(traits.Lister)
	if !ok {
		return nil
	}
	return types.Bool(m.contains(l, c.a, "in"))
}

// containsAll is whether every item of sub is in l.
func (m *meter) containsAll(l, sub traits.Lister, what string) bool {
	for i, n := types.Int(0), types.Int(sizeOfList(sub)); i < n; i++ {
		m.charge(boxWork, what)
		if !m.contains(l, sub.Get(i), what) {
			return false
		}
	}
	return true
}

func runSetsContains(m *meter, c call, _ *regexCache) ref.Val {
	return types.Bool(m.containsAll(c.a.(traits.Lister), c.b.(traits.Lister), "sets.contains"))
}

func runSetsEquivalent(m *meter, c call, _ *regexCache) ref.Val {
	a, b := c.a.(traits.Lister), c.b.(traits.Lister)
	return types.Bool(m.containsAll(a, b, "sets.equivalent") && m.containsAll(b, a, "sets.equivalent"))
}

func runSetsIntersects(m *meter, c call, _ *regexCache) ref.Val {
	a, b := c.a.(traits.Lister), c.b.(traits.Lister)
	for i, n := types.Int(0), types.Int(sizeOfList(a)); i < n; i++ {
		m.charge(boxWork, "sets.intersects")
		if m.contains(b, a.Get(i), "sets.intersects") {
			return types.True
		}
	}
	return types.False
}

func runDistinct(m *meter, c call, _ *regexCache) ref.Val {
	l := c.a.(traits.Lister)
	n := sizeOfList(l)
	if n == 0 {
		return l
	}
	var unique []ref.Val
	for i := types.Int(0); i < types.Int(n); i++ {
		m.charge(boxWork, "distinct")
		v := l.Get(i)
		if !slices.ContainsFunc(unique, func(u ref.Val) bool { return m.equal(v, u, 0) }) {
			unique = append(unique, v)
		}
	}
	return types.DefaultTypeAdapter.NativeToValue(unique)
}

// sortWork: only scalars are sorted, and comparing two reads at most the
// shorter one, so no comparison reads more than the second longest key.
func sortWork(c call, _ int64) int64 {
	keys := c.a.(traits.Lister)
	if c.n > 1 {
		keys = c.b.(traits.Lister)
	}
	n := sizeOfList(keys)
	return plus(saturate(n+sizeOfList(c.a), 64), itemWork)
}

func runSort(m *meter, c call, _ *regexCache) ref.Val {
	keys := c.a.(traits.Lister)
	if c.n > 1 {
		keys = c.b.(traits.Lister)
	}
	n := sizeOfList(keys)
	var first, second int64
	for i := types.Int(0); i < types.Int(n); i++ {
		if s := length(keys.Get(i)); s > first {
			first, second = s, first
		} else if s > second {
			second = s
		}
	}
	m.charge(saturate(n*log2(n), itemWork+pairWork+second/8), "sort")
	return nil
}
