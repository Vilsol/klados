package projection

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/ext"
	"github.com/google/cel-go/interpreter"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// DefaultCostLimit bounds the evaluation of one expression on one object, for
// every expression alike: built-in, plugin and user ones. Built-in columns
// cost under 20; a comprehension over a hundred-item list a few hundred. An
// expression cut off at the limit has spent about 40 µs.
const DefaultCostLimit = 1_000

type evalKind uint8

const (
	kindValue evalKind = iota
	// kindAge turns RFC 3339 strings into time cells (renderType age).
	kindAge
	// kindAction is true only when the expression yields true; anything
	// else, including a missing field, is false.
	kindAction
)

func kindFor(rt resource.RenderType) evalKind {
	if rt == resource.RenderAge {
		return kindAge
	}
	return kindValue
}

var simplePath = regexp.MustCompile(`^[a-zA-Z_]\w*(\.[a-zA-Z_]\w*)*$`)

type compiler struct {
	base  *cel.Env
	limit uint64
}

func newCompiler(limit uint64) *compiler {
	env, err := cel.NewEnv(ext.Strings(), ext.Bindings(), cel.OptionalTypes(),
		cel.Function("controllerRef", cel.Overload("controllerRef_dyn", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(controllerRef))),
		cel.Function("health", cel.Overload("health_dyn", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(health))),
	)
	if err != nil {
		panic(fmt.Sprintf("projection: base CEL environment: %v", err))
	}
	if limit == 0 {
		limit = DefaultCostLimit
	}
	return &compiler{base: env, limit: limit}
}

var checker = sync.OnceValue(func() *compiler { return newCompiler(0) })

// CheckExpr reports whether a column expression compiles as the Projector
// compiles it, without a Projector.
func CheckExpr(expr string) error {
	_, err := checker().compile("", "", expr, kindValue)
	return err
}

// controllerRef(metadata) is the owner reference with controller: true as
// {apiVersion, kind, name, uid}, or null.
func controllerRef(v ref.Val) ref.Val {
	meta, ok := v.Value().(map[string]any)
	if !ok {
		return types.NullValue
	}
	refs, _ := meta["ownerReferences"].([]any)
	for _, r := range refs {
		owner, ok := r.(map[string]any)
		if !ok || owner["controller"] != true {
			continue
		}
		out := make(map[string]any, 4)
		for _, k := range []string{"apiVersion", "kind", "name", "uid"} {
			if s, ok := owner[k].(string); ok {
				out[k] = s
			}
		}
		return types.DefaultTypeAdapter.NativeToValue(out)
	}
	return types.NullValue
}

// evaluator computes one cell id from an enriched object. Immutable after
// compile except for the log-once flags; safe for concurrent use.
type evaluator struct {
	gvr, id, expr string
	kind          evalKind
	path          []string
	prg           cel.Program
	fixed         *realtime.Cell
	// The top-level fields expr reads besides metadata, apiVersion and kind
	// (its free identifiers, a path's first segment), for metadata objects
	// (realtime.Projector.Project).
	reads []string
	// Reads plugin output, or belongs to a plugin's column (set by the
	// Projector): never computed for a metadata object.
	plugin, pluginColumn bool
	// Translated from a printer column's JSONPath, total over missing fields
	// and nulls: any other failure but the cost limit is a value of another
	// type than the path expects, for which kubectl prints nothing.
	jsonPath bool
	logged   atomic.Uint32
}

// pluginsField is the identifier plugin output lives in (plugin.PluginsField).
const pluginsField = "plugins"

// setReads keeps the identifiers of idents a metadata object may lack.
func (e *evaluator) setReads(idents []string) {
	for _, id := range idents {
		switch id {
		case "metadata", "apiVersion", "kind":
		case pluginsField:
			e.plugin = true
		default:
			e.reads = append(e.reads, id)
		}
	}
}

// computable reports whether e can be evaluated on a metadata object that
// holds fields besides apiVersion, kind and metadata.
func (e *evaluator) computable(fields []string) bool {
	if e.plugin || e.pluginColumn {
		return false
	}
	for _, r := range e.reads {
		if !slices.Contains(fields, r) {
			return false
		}
	}
	return true
}

// compile builds the evaluator for expr. A plain dot path reads the field
// directly; anything else is CEL in which every free identifier is a dyn
// variable bound to the object's top-level field of that name, so
// "involvedObject.name" and "provisioner" work as well as "spec.x".
func (c *compiler) compile(gvr, id, expr string, kind evalKind) (*evaluator, error) {
	ev := &evaluator{gvr: gvr, id: id, expr: expr, kind: kind}
	if strings.TrimSpace(expr) == "" {
		cell := realtime.Cell{}
		if kind == kindAction {
			cell = realtime.BoolCell(false)
		}
		ev.fixed = &cell
		return ev, nil
	}
	if simplePath.MatchString(expr) && expr != "true" && expr != "false" && expr != "null" {
		if _, iss := c.base.Parse(expr); iss != nil && iss.Err() != nil {
			return nil, iss.Err()
		}
		ev.path = strings.Split(expr, ".")
		ev.setReads(ev.path[:1])
		return ev, nil
	}
	return c.compileCEL(ev)
}

func (c *compiler) compileCEL(ev *evaluator) (*evaluator, error) {
	parsed, iss := c.base.Parse(ev.expr)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	free := freeIdentifiers(parsed)
	opts := make([]cel.EnvOption, len(free))
	for i, name := range free {
		opts[i] = cel.Variable(name, cel.DynType)
	}
	env, err := c.base.Extend(opts...)
	if err != nil {
		return nil, err
	}
	checked, iss := env.Check(parsed)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	prg, err := env.Program(checked, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(c.limit))
	if err != nil {
		return nil, err
	}
	ev.prg = prg
	ev.setReads(free)
	return ev, nil
}

// broken is the evaluator of an expression that does not compile: every cell
// is an error.
func broken(gvr, id, expr string) *evaluator {
	cell := realtime.StateCell(realtime.CellError)
	return &evaluator{gvr: gvr, id: id, expr: expr, fixed: &cell}
}

// freeIdentifiers lists the identifiers of parsed that no macro or
// comprehension binds, sorted.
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

// activation binds CEL identifiers to an object's top-level fields.
type activation map[string]any

func (a activation) ResolveName(name string) (any, bool) {
	v, ok := a[name]
	return v, ok
}

func (a activation) Parent() interpreter.Activation { return nil }

const (
	logMissing uint32 = 1 << iota
	logError
	logCost
)

func (e *evaluator) eval(obj map[string]any, l *evalLog) realtime.Cell {
	if e.fixed != nil {
		return *e.fixed
	}
	if e.path != nil {
		return e.walk(obj, l)
	}
	val, _, err := e.prg.Eval(activation(obj))
	if err != nil {
		return e.failed(err, l)
	}
	return e.fromCEL(val, l)
}

func (e *evaluator) walk(obj map[string]any, l *evalLog) realtime.Cell {
	var cur any = obj
	for _, seg := range e.path {
		m, ok := cur.(map[string]any)
		if !ok {
			if _, list := cur.([]any); list {
				return e.failed(fmt.Errorf("no field selection on a list (%s)", seg), l)
			}
			return e.failed(errors.New("no such key: "+seg), l)
		}
		v, ok := m[seg]
		if !ok {
			if !l.wants(e, logMissing) {
				return e.noValue()
			}
			return e.failed(errors.New("no such key: "+seg), l)
		}
		cur = v
	}
	return e.fromNative(cur, l)
}

func (e *evaluator) failed(err error, l *evalLog) realtime.Cell {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no such key") || strings.Contains(msg, "no such attribute"):
		l.log(e, logMissing, msg)
		return e.noValue()
	case strings.Contains(msg, "cost limit"):
		l.log(e, logCost, msg)
	case e.jsonPath:
		l.log(e, logMissing, msg)
		return e.noValue()
	default:
		l.log(e, logError, msg)
	}
	if e.kind == kindAction {
		return realtime.BoolCell(false)
	}
	return realtime.StateCell(realtime.CellError)
}

// noValue is the cell of an expression that found no value.
func (e *evaluator) noValue() realtime.Cell {
	if e.kind == kindAction {
		return realtime.BoolCell(false)
	}
	return realtime.Cell{}
}

func (e *evaluator) fromNative(v any, l *evalLog) realtime.Cell {
	if e.kind == kindAction {
		return realtime.BoolCell(v == true)
	}
	switch v := v.(type) {
	case nil:
		return realtime.Cell{}
	case string:
		return e.str(v)
	case int64:
		return realtime.IntCell(v)
	case int:
		return realtime.IntCell(int64(v))
	case int32:
		return realtime.IntCell(int64(v))
	case float64:
		return realtime.DoubleCell(v)
	case bool:
		return realtime.BoolCell(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return e.failed(err, l)
		}
		return realtime.JSONCell(raw)
	}
}

func (e *evaluator) str(s string) realtime.Cell {
	if e.kind == kindAge {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return realtime.TimeCell(t)
		}
	}
	return realtime.StringCell(s)
}

func (e *evaluator) fromCEL(val ref.Val, l *evalLog) realtime.Cell {
	if opt, ok := val.(*types.Optional); ok {
		if !opt.HasValue() {
			return e.fromNative(nil, l)
		}
		val = opt.GetValue()
	}
	if e.kind == kindAction {
		return realtime.BoolCell(val == types.True)
	}
	switch v := val.(type) {
	case types.Null:
		return realtime.Cell{}
	case types.String:
		return e.str(string(v))
	case types.Int:
		return realtime.IntCell(int64(v))
	case types.Uint:
		if v > math.MaxInt64 {
			return realtime.DoubleCell(float64(v))
		}
		return realtime.IntCell(int64(v))
	case types.Double:
		return realtime.DoubleCell(float64(v))
	case types.Bool:
		return realtime.BoolCell(bool(v))
	case types.Timestamp:
		return realtime.TimeCell(v.Time)
	case types.Duration:
		return realtime.StringCell(v.Duration.String())
	case *types.Err:
		return e.failed(v, l)
	}
	native, err := toJSONValue(val)
	if err != nil {
		return e.failed(err, l)
	}
	raw, err := json.Marshal(native)
	if err != nil {
		return e.failed(err, l)
	}
	return realtime.JSONCell(raw)
}

// toJSONValue converts a CEL value into something encoding/json writes
// deterministically. Lists and maps that come straight from the object are
// returned as they are.
func toJSONValue(val ref.Val) (any, error) {
	switch n := val.Value().(type) {
	case map[string]any, []any:
		return n, nil
	}
	switch v := val.(type) {
	case types.Null:
		return nil, nil
	case types.Bool:
		return bool(v), nil
	case types.Int:
		return int64(v), nil
	case types.Uint:
		return uint64(v), nil
	case types.Double:
		return float64(v), nil
	case types.String:
		return string(v), nil
	case types.Bytes:
		return []byte(v), nil
	case types.Timestamp:
		return v.Time.UTC().Format(time.RFC3339Nano), nil
	case types.Duration:
		return v.Duration.String(), nil
	case *types.Optional:
		if !v.HasValue() {
			return nil, nil
		}
		return toJSONValue(v.GetValue())
	case *types.Err:
		return nil, v
	case traits.Mapper:
		out := map[string]any{}
		for it := v.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			item, err := toJSONValue(v.Get(k))
			if err != nil {
				return nil, err
			}
			if s, ok := k.(types.String); ok {
				out[string(s)] = item
			} else {
				out[fmt.Sprint(k.Value())] = item
			}
		}
		return out, nil
	case traits.Lister:
		out := []any{}
		for it := v.Iterator(); it.HasNext() == types.True; {
			item, err := toJSONValue(it.Next())
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	default:
		return fmt.Sprint(val.Value()), nil
	}
}
