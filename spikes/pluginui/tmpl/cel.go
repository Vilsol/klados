package tmpl

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/ext"
	"github.com/google/cel-go/interpreter"
)

// Cost limits. Scalar expressions get the Projector's limit
// (projection.DefaultCostLimit), so every object-scope expression can become
// a `cel:` cell id unchanged. A rows expression builds a list and gets more.
const (
	CostLimit     = 1_000
	RowsCostLimit = 100_000
	// MaxRows is the cap on a rows table and on chips.
	MaxRows = 200
	// ViewWindow is how many rows of a view table one evaluation resolves:
	// the window a renderer shows (a real renderer asks for windows as it
	// scrolls, as the list does).
	ViewWindow = 200
)

// The names the host binds. Every other free identifier is a top-level
// field of the object, as in descriptor expressions.
const (
	varHost    = "host"
	varResult  = "result"
	varRow     = "row"
	varItem    = "item"
	varTotal   = "total"
	varPlugins = "plugins"
)

type scope uint8

const (
	// A per-object slot: the object's fields, plugins, host, result.
	scopeObject scope = iota
	// A global slot: host and result only.
	scopeGlobal
	// A view table column, filter or sort: the row object's fields and
	// plugins, as a descriptor column (it becomes a cell of the View).
	scopeViewRow
)

// binds is what an expression may read beyond its scope.
type binds struct {
	scope  scope
	result bool
	row    bool
	item   bool
	total  bool
}

func (b binds) allows(name string) error {
	switch name {
	case varHost:
		if b.scope == scopeViewRow {
			return fmt.Errorf("a view table expression reads only the row object (it is computed as a cell of the View), not %q", name)
		}
	case varResult:
		if b.scope == scopeViewRow {
			return fmt.Errorf("a view table expression reads only the row object (it is computed as a cell of the View), not %q", name)
		}
		if !b.result {
			return fmt.Errorf("%q is only bound when the template declares data: {fn: ...}", name)
		}
	case varRow:
		if !b.row {
			return fmt.Errorf("%q is only bound in the columns of a rows table", name)
		}
	case varItem:
		if !b.item {
			return fmt.Errorf("%q is only bound in a chips item", name)
		}
	case varTotal:
		if !b.total {
			return fmt.Errorf("%q is only bound in a table footer", name)
		}
	default:
		if b.scope == scopeGlobal {
			return fmt.Errorf("undeclared reference to %q: a %s has no object; it can read host and result", name, "global slot")
		}
	}
	return nil
}

var baseEnv = sync.OnceValue(func() *cel.Env {
	// The Projector's base environment (internal/realtime/projection,
	// compile.go) minus its two klados functions, which templates do not
	// need: the same libraries, so an object-scope expression compiles there
	// too (checked in tests with projection.CheckExpr).
	env, err := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes())
	if err != nil {
		panic(err)
	}
	return env
})

// prog is one compiled expression.
type prog struct {
	src  string
	prg  cel.Program
	free []string
	// Reads the object (or plugins): in the product it can be a cell id.
	readsObject bool
}

func compileExpr(src string, b binds, limit uint64) (*prog, error) {
	env := baseEnv()
	parsed, iss := env.Parse(src)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	free := freeIdentifiers(parsed)
	p := &prog{src: src, free: free}
	opts := make([]cel.EnvOption, 0, len(free))
	for _, name := range free {
		if err := b.allows(name); err != nil {
			return nil, err
		}
		switch name {
		case varHost, varResult, varRow, varItem, varTotal:
		default:
			p.readsObject = true
		}
		opts = append(opts, cel.Variable(name, cel.DynType))
	}
	xenv, err := env.Extend(opts...)
	if err != nil {
		return nil, err
	}
	checked, iss := xenv.Check(parsed)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	p.prg, err = xenv.Program(checked, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(limit))
	if err != nil {
		return nil, err
	}
	return p, nil
}

// freeIdentifiers lists the identifiers no macro or comprehension binds
// (the Projector's rule).
func freeIdentifiers(parsed *cel.Ast) []string {
	free := map[string]bool{}
	bound := map[string]bool{}
	ast.PreOrderVisit(ast.NavigateAST(parsed.NativeRep()), ast.NewExprVisitor(func(e ast.Expr) {
		switch e.Kind() {
		case ast.IdentKind:
			free[e.AsIdent()] = true
		case ast.ComprehensionKind:
			comp := e.AsComprehension()
			bound[comp.IterVar()] = true
			bound[comp.AccuVar()] = true
			if comp.HasIterVar2() {
				bound[comp.IterVar2()] = true
			}
		}
	}))
	var out []string
	for name := range free {
		if !bound[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// interp is text with ${expr} parts.
type interp struct {
	lits  []string // len(progs)+1
	progs []*prog
}

func compileInterp(src string, b binds) (*interp, error) {
	in := &interp{}
	rest := src
	for {
		i := strings.Index(rest, "${")
		if i < 0 {
			in.lits = append(in.lits, rest)
			return in, nil
		}
		in.lits = append(in.lits, rest[:i])
		end, err := closing(rest[i+2:])
		if err != nil {
			return nil, err
		}
		expr := rest[i+2 : i+2+end]
		p, err := compileExpr(expr, b, CostLimit)
		if err != nil {
			return nil, fmt.Errorf("in ${%s}: %w", expr, err)
		}
		in.progs = append(in.progs, p)
		rest = rest[i+2+end+1:]
	}
}

// closing finds the } that ends an interpolation, skipping braces of map
// literals and string literals inside it.
func closing(s string) (int, error) {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '{':
			depth++
		case c == '}':
			if depth == 0 {
				return i, nil
			}
			depth--
		}
	}
	return 0, fmt.Errorf("unterminated ${ in %q", s)
}

// act resolves names for one evaluation: the host's bindings, then the
// object's top-level fields.
type act struct {
	obj                       map[string]any
	host                      any
	result                    any
	row                       any
	item                      any
	total                     any
	hasRow, hasItem, hasTotal bool
	// The slot's own object scope (Env.Cells may answer it).
	base bool
}

func (a *act) ResolveName(name string) (any, bool) {
	switch name {
	case varHost:
		return a.host, a.host != nil
	case varResult:
		return a.result, a.result != nil
	case varRow:
		return a.row, a.hasRow
	case varItem:
		return a.item, a.hasItem
	case varTotal:
		return a.total, a.hasTotal
	}
	v, ok := a.obj[name]
	return v, ok
}

func (a *act) Parent() interpreter.Activation { return nil }

// missing reports an evaluation error that means "no value", as the
// Projector treats a missing field.
func missing(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "no such key") || strings.Contains(msg, "no such attribute")
}

// unwrap turns a CEL value into plain Go (nil, string, int64, float64,
// bool, time.Time, []any, map[string]any).
func unwrap(v ref.Val) (any, error) {
	switch t := v.(type) {
	case *types.Optional:
		if !t.HasValue() {
			return nil, nil
		}
		return unwrap(t.GetValue())
	case types.Null:
		return nil, nil
	case types.String:
		return string(t), nil
	case types.Int:
		return int64(t), nil
	case types.Uint:
		return int64(t), nil
	case types.Double:
		return float64(t), nil
	case types.Bool:
		return bool(t), nil
	case types.Timestamp:
		return t.Time, nil
	case types.Duration:
		return t.Duration, nil
	case *types.Err:
		return nil, t
	}
	switch n := v.Value().(type) {
	case map[string]any, []any:
		return n, nil
	}
	switch t := v.(type) {
	case traits.Mapper:
		out := map[string]any{}
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			item, err := unwrap(t.Get(k))
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(k.Value())] = item
		}
		return out, nil
	case traits.Lister:
		out := []any{}
		for it := t.Iterator(); it.HasNext() == types.True; {
			item, err := unwrap(it.Next())
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	}
	return v.Value(), nil
}

// textOf is the display text of a plain value.
func textOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', 4, 64)
	case bool:
		return strconv.FormatBool(t)
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	case time.Duration:
		return t.String()
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = textOf(x)
		}
		return strings.Join(parts, ", ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}
