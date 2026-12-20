package celenv

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"
)

// Bounds against hostile expressions (docs/PLUGIN_UI.md, sections 5.6 and
// 7.5). cel-go charges a call's cost after the call returns, and charges the
// ext libraries' string functions 1 whatever they build. So one call could
// allocate without limit before any cost limit stopped it:
// lists.range(100000000) took 10 GB and 4.5 s under a limit of 1,000, and
// four nested replace calls of a 100-character string build 100 MB at a cost
// of 6. Plugin list columns run in the Projector's environment, so both
// layers are bounded.
const (
	// MaxRange is the longest list lists.range builds. No limit of section
	// 5.6 lets an expression use more elements of a range.
	MaxRange = ListCostLimit
	// MaxStringBytes is the longest string one call of a growing string
	// function builds (replace, join, format, strings.quote, regex.replace,
	// base64.encode). The longest string a model may carry is 1 MiB (code).
	MaxStringBytes = 1 << 20
)

// stringCostFactor is cel-go's charge per character of a string it walks
// or builds (common.StringTraversalCostFactor): what string + costs.
const stringCostFactor = 0.1

// guard bounds one overload: bound gives, before the call, the most bytes
// its result can have.
type guard struct {
	fn, id string
	bound  func(args []ref.Val) int64
}

var coreGuards = []guard{
	{"replace", "string_replace_string_string", replaceBound},
	{"replace", "string_replace_string_string_int", replaceBound},
	{"join", "list_join", joinBound},
	{"join", "list_join_string", joinBound},
	{"format", "string_format", formatBound},
	{"strings.quote", "strings_quote", quoteBound},
}

var fullGuards = []guard{
	{"regex.replace", "regex_replace_string_string_string", regexReplaceBound},
	{"regex.replace", "regex_replace_string_string_string_int", regexReplaceBound},
	{"base64.encode", "base64_encode_bytes", base64Bound},
}

// boundsLib redefines the implementations of guarded overloads (same ids,
// same signatures, so checking and cost estimates are the originals') to
// refuse a result over MaxStringBytes before building it, and charges their
// results by size, as string + is charged.
type boundsLib struct {
	env    *cel.Env
	guards []guard
	// rangeBound adds the bounded lists.range (full layer only).
	rangeBound bool
}

// LibraryName differs per layer: cel-go registers a library name once.
func (l boundsLib) LibraryName() string {
	if l.rangeBound {
		return "klados.bounds.full"
	}
	return "klados.bounds.core"
}

func (l boundsLib) CompileOptions() []cel.EnvOption {
	var opts []cel.EnvOption
	fns := l.env.Functions()
	for _, g := range l.guards {
		decl, ok := fns[g.fn]
		if !ok {
			panic(fmt.Sprintf("celenv: guarded function %s is not declared", g.fn))
		}
		bindings, err := decl.Bindings()
		if err != nil {
			panic(fmt.Sprintf("celenv: %s: %v", g.fn, err))
		}
		var orig func(args ...ref.Val) ref.Val
		for _, b := range bindings {
			if b.Operator == g.id {
				orig = callOf(b.Unary, b.Binary, b.Function)
			}
		}
		for _, o := range decl.OverloadDecls() {
			if o.ID() != g.id || orig == nil {
				continue
			}
			bound, name, call := g.bound, g.fn, orig
			fn := cel.FunctionBinding(func(args ...ref.Val) ref.Val {
				for _, a := range args {
					if types.IsUnknownOrError(a) {
						return call(args...)
					}
				}
				if n := bound(args); n > MaxStringBytes {
					return errorf("%s: the result would be %d bytes, more than %d", name, n, MaxStringBytes)
				}
				return call(args...)
			})
			if o.IsMemberFunction() {
				opts = append(opts, cel.Function(g.fn, cel.MemberOverload(g.id, o.ArgTypes(), o.ResultType(), fn)))
			} else {
				opts = append(opts, cel.Function(g.fn, cel.Overload(g.id, o.ArgTypes(), o.ResultType(), fn)))
			}
		}
	}
	if l.rangeBound {
		opts = append(opts, boundedRange())
	}
	return opts
}

// ProgramOptions installs the environment's cost estimator and the planning
// of ordered comprehension ranges (order.go), once, from the core layer,
// which the full layer extends.
func (l boundsLib) ProgramOptions() []cel.ProgramOption {
	if l.rangeBound {
		return nil
	}
	return []cel.ProgramOption{cel.CostTracking(costs()), cel.CustomDecorator(orderDecorator)}
}

// estimator charges the actual cost of every klados helper and guarded
// overload. One shared estimator, not cost tracker options: cel-go builds a
// tracker for each evaluation and applies its options to a fresh map, which
// cost a template panel about a quarter of its time with one option per
// helper overload.
type estimator map[string]interpreter.FunctionTracker

func (e estimator) CallCost(_, overloadID string, args []ref.Val, result ref.Val) *uint64 {
	if f, ok := e[overloadID]; ok {
		return f(args, result)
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
	for _, g := range append(append([]guard(nil), coreGuards...), fullGuards...) {
		e[g.id] = sizeCost
	}
	return e
})

func callOf(u func(ref.Val) ref.Val, b func(ref.Val, ref.Val) ref.Val, f func(...ref.Val) ref.Val) func(args ...ref.Val) ref.Val {
	switch {
	case f != nil:
		return f
	case b != nil:
		return func(args ...ref.Val) ref.Val { return b(args[0], args[1]) }
	case u != nil:
		return func(args ...ref.Val) ref.Val { return u(args[0]) }
	}
	return nil
}

// sizeCost charges a built string by its size.
func sizeCost(_ []ref.Val, result ref.Val) *uint64 {
	c := uint64(1)
	if s, ok := result.(types.String); ok {
		c += uint64(math.Ceil(float64(len(s)) * stringCostFactor))
	}
	return &c
}

func strArg(v ref.Val) string {
	s, _ := v.(types.String)
	return string(s)
}

func replaceBound(args []ref.Val) int64 {
	s, old, repl := strArg(args[0]), strArg(args[1]), strArg(args[2])
	var count int64
	if old == "" {
		count = int64(utf8.RuneCountInString(s)) + 1
	} else {
		count = int64(strings.Count(s, old))
	}
	if len(args) > 3 {
		if n, ok := args[3].(types.Int); ok && n >= 0 && int64(n) < count {
			count = int64(n)
		}
	}
	return int64(len(s)) + count*max(0, int64(len(repl)-len(old)))
}

func joinBound(args []ref.Val) int64 {
	l, ok := args[0].(traits.Lister)
	if !ok {
		return 0
	}
	sep := int64(0)
	if len(args) > 1 {
		sep = int64(len(strArg(args[1])))
	}
	n, _ := l.Size().(types.Int)
	total := sep * max(0, int64(n)-1)
	for i := types.Int(0); i < n; i++ {
		total += int64(len(strArg(l.Get(i))))
	}
	return total
}

var precision = regexp.MustCompile(`%[^a-zA-Z%]*\.([0-9]+)`)

func formatBound(args []ref.Val) int64 {
	f := strArg(args[0])
	total := int64(len(f))
	for _, m := range precision.FindAllStringSubmatch(f, -1) {
		if len(m[1]) > 9 {
			return math.MaxInt64
		}
		var p int64
		fmt.Sscan(m[1], &p)
		total += p
	}
	if l, ok := args[1].(traits.Lister); ok {
		total += valueBound(l, 0)
	}
	return total
}

// valueBound is the most bytes format writes for v.
func valueBound(v ref.Val, depth int) int64 {
	if depth > 64 {
		return math.MaxInt32
	}
	switch t := v.(type) {
	case types.String:
		return int64(len(t)) + 2
	case types.Bytes:
		return 2*int64(len(t)) + 2
	case traits.Lister:
		n, _ := t.Size().(types.Int)
		total := int64(2)
		for i := types.Int(0); i < n; i++ {
			total += valueBound(t.Get(i), depth+1) + 2
		}
		return total
	case traits.Mapper:
		total := int64(2)
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			total += valueBound(k, depth+1) + valueBound(t.Get(k), depth+1) + 4
		}
		return total
	}
	return 64
}

func quoteBound(args []ref.Val) int64 {
	total := int64(2)
	for _, r := range strArg(args[0]) {
		switch {
		case r == utf8.RuneError:
			total += 6
		case r == '"' || r == '\\' || r < 0x20 || r == 0x7f:
			total += 6
		case unicode.IsPrint(r):
			total += int64(utf8.RuneLen(r))
		default:
			total += 10
		}
	}
	return total
}

// regexReplaceBound assumes a match at every position: counting the real
// matches would cost a regexp call per match, which the cost tracker does
// not see. A group reference copies at most its match, and matches do not
// overlap, so each reference adds at most len(s) over all matches.
func regexReplaceBound(args []ref.Val) int64 {
	s, repl := strArg(args[0]), strArg(args[2])
	matches := int64(len(s)) + 1
	if len(args) > 3 {
		if n, ok := args[3].(types.Int); ok && n >= 0 && int64(n) < matches {
			matches = int64(n)
		}
	}
	refs := int64(strings.Count(repl, "\\"))
	return int64(len(s)) + matches*int64(len(repl)) + refs*int64(len(s))
}

func base64Bound(args []ref.Val) int64 {
	b, _ := args[0].(types.Bytes)
	return 4 * ((int64(len(b)) + 2) / 3)
}

// boundedRange redefines lists.range (same overload, same signature) to
// refuse a list longer than MaxRange before allocating it.
func boundedRange() cel.EnvOption {
	return cel.Function("lists.range",
		cel.Overload("lists_range", []*cel.Type{cel.IntType}, cel.ListType(cel.IntType),
			cel.UnaryBinding(func(v ref.Val) ref.Val {
				n, ok := v.(types.Int)
				if !ok {
					return types.MaybeNoSuchOverloadErr(v)
				}
				if n > MaxRange {
					return errorf("lists.range: %d is more than %d items", int64(n), MaxRange)
				}
				out := make([]ref.Val, max(0, int64(n)))
				for i := range out {
					out[i] = types.Int(i)
				}
				return types.DefaultTypeAdapter.NativeToValue(out)
			})))
}
