package celenv

import (
	"fmt"
	"maps"
	"slices"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/containers"
	"github.com/google/cel-go/common/functions"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"
)

// Metered calls. A decorator replaces every call of a planned expression by
// a node that charges the call's work (works) to the meter and then does
// what cel-go's own node does. It runs for every program of the
// environment, so there is no way to plan a call that is not metered.

// call is a call's arguments; a receiver is the first.
type call struct {
	a, b, c, d ref.Val
	n          int
}

func (c call) args() []ref.Val {
	return []ref.Val{c.a, c.b, c.c, c.d}[:c.n]
}

// bytes is the length of the strings among the arguments: any call may read
// each of them once, and cel-go's cost tracker does (it counts characters).
func (c call) bytes() int64 {
	n := length(c.a)
	if c.n > 1 {
		n += length(c.b)
	}
	if c.n > 2 {
		n += length(c.c) + length(c.d)
	}
	return n
}

func length(v ref.Val) int64 {
	switch v := v.(type) {
	case types.String:
		return int64(len(v))
	case types.Bytes:
		return int64(len(v))
	}
	return 0
}

// freeWork is what a call may handle without being charged: the step cel-go
// counts for it covers that much.
const freeWork = 64

type implementations map[string]*functions.Overload

// implementationsOf are the functions of env as cel-go dispatches them: by
// overload id, and by name.
func implementationsOf(env *cel.Env) (implementations, error) {
	out := implementations{}
	for name, decl := range env.Functions() {
		bindings, err := decl.Bindings()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, b := range bindings {
			out[b.Operator] = b
		}
	}
	return out, nil
}

// checkWorks refuses an environment that declares a function whose work is
// not bounded in works.
func checkWorks(env *cel.Env) error {
	var missing []string
	for name := range env.Functions() {
		if _, ok := works[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("functions without a work bound (celenv.works): %v", missing)
	}
	return nil
}

// meterCalls plans calls as metered ones. impls is filled once both layers
// exist.
func meterCalls(impls implementations) interpreter.InterpretableDecorator {
	return func(i interpreter.Interpretable) (interpreter.Interpretable, error) {
		c, ok := i.(interpreter.InterpretableCall)
		if !ok {
			return i, nil
		}
		fn := c.Function()
		switch fn {
		case orderedFn:
			return orderedEval{id: c.ID(), arg: c.Args()[0]}, nil
		case stepFn:
			return stepEval{id: c.ID(), step: c.Args()[0]}, nil
		case optionalFn:
			return checkedEval{id: c.ID(), arg: c.Args()[0], check: optionalItem}, nil
		case keyFn:
			return checkedEval{id: c.ID(), arg: c.Args()[0], check: mapKey}, nil
		}
		w, ok := works[fn]
		if !ok {
			return nil, fmt.Errorf("function %s has no work bound", fn)
		}
		if w.free {
			return i, nil
		}
		if len(c.Args()) > 4 {
			return nil, fmt.Errorf("function %s takes %d arguments", fn, len(c.Args()))
		}
		out := &meteredCall{id: c.ID(), function: fn, overload: c.OverloadID(), args: slices.Clone(c.Args()), work: w}
		out.metered = w.of != nil || w.run != nil || w.grows != nil
		if fn == operators.Equals || fn == operators.NotEquals {
			out.equality = true
			return out, nil
		}
		if out.impl = impls[out.overload]; out.impl == nil {
			out.impl = impls[fn]
		}
		if impl := out.impl; impl != nil {
			switch n := len(out.args); {
			case n == 1:
				out.variadic = impl.Unary == nil && impl.Function != nil
			case n == 2:
				out.variadic = impl.Binary == nil && impl.Function != nil
			}
		}
		out.variadic = out.variadic || len(out.args) > 2
		if w.regex {
			if err := out.constantPattern(); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
}

// meteredCall is a strict function call.
type meteredCall struct {
	id                 int64
	function, overload string
	args               []interpreter.Interpretable
	impl               *functions.Overload
	work               work
	cache              regexCache
	// variadic: cel-go plans the call as evalVarArgs, which stops at the
	// first argument that is an error; for two arguments evalBinary and
	// evalEq evaluate both first.
	variadic bool
	// equality: the function is == or !=.
	equality bool
	// metered: a call is work even when its strings are short.
	metered bool
}

func (c *meteredCall) ID() int64                         { return c.id }
func (c *meteredCall) Function() string                  { return c.function }
func (c *meteredCall) OverloadID() string                { return c.overload }
func (c *meteredCall) Args() []interpreter.Interpretable { return c.args }

// notConstant hides that an argument is a constant, from cel-go's
// optimizer, which would compile a constant pattern itself, unbounded, and
// put a call of its own in the place of this one.
type notConstant struct{ interpreter.Interpretable }

// constantPattern compiles a constant regular expression while the program
// is planned, so a bad one is an error of the expression.
func (c *meteredCall) constantPattern() error {
	if len(c.args) < 2 {
		return nil
	}
	k, ok := c.args[1].(interpreter.InterpretableConst)
	if !ok {
		return nil
	}
	c.args[1] = notConstant{c.args[1]}
	s, ok := k.Value().(types.String)
	if !ok {
		return nil
	}
	_, err := c.cache.get(&meter{left: PanelWorkLimit}, c.function, string(s))
	return err
}

// Eval does what cel-go's evalUnary, evalBinary, evalVarArgs, evalEq and
// evalNe do, and charges the work between the arguments and the call.
func (c *meteredCall) Eval(vars interpreter.Activation) ref.Val {
	v := call{n: len(c.args)}
	switch {
	case v.n == 1:
		if v.a = c.args[0].Eval(vars); types.IsUnknownOrError(v.a) {
			return v.a
		}
	case v.n == 2 && !c.variadic:
		v.a, v.b = c.args[0].Eval(vars), c.args[1].Eval(vars)
		if types.IsUnknownOrError(v.a) {
			return v.a
		}
		if types.IsUnknownOrError(v.b) {
			return v.b
		}
	default:
		for i, a := range c.args {
			x := a.Eval(vars)
			if types.IsUnknownOrError(x) {
				return x
			}
			*[]*ref.Val{&v.a, &v.b, &v.c, &v.d}[i] = x
		}
	}
	if c.equality {
		// Most calls of most cells compare two short strings.
		if a, ok := v.a.(types.String); ok {
			if b, ok := v.b.(types.String); ok && (len(a) != len(b) || len(a) <= freeWork/2) {
				return types.Bool((a == b) == (c.function == operators.Equals))
			}
		}
	}
	n := v.bytes()
	if c.metered || n > freeWork {
		if out := c.charge(vars, n, v); out != nil {
			return out
		}
	}
	switch c.function {
	case operators.Equals:
		return types.Equal(v.a, v.b)
	case operators.NotEquals:
		return types.Bool(types.Equal(v.a, v.b) != types.True)
	}
	return c.invoke(v)
}

// charge charges the call's work. It returns the result when the call has
// its own metered implementation, or is refused.
func (c *meteredCall) charge(vars interpreter.Activation, bytes int64, v call) ref.Val {
	w := &c.work
	if w.small != nil && bytes <= freeWork && w.small(v) {
		return nil
	}
	m := meterOf(vars)
	if m.quick && bytes > freeWork {
		m.quick = false
		panic(tooLongForQuick)
	}
	if bytes > freeWork && (!w.own || !c.matches(v)) {
		m.charge(bytes, c.function)
	}
	if w.of != nil && c.matches(v) {
		n := w.of(v, m.left)
		if n > m.left {
			// Finding out was work too: a bound measures an argument until it
			// is over the budget, at 4 units and more for each it counts.
			m.charge(m.left/4, c.function)
		}
		if n > freeWork {
			m.charge(n, c.function)
		}
	}
	if w.grows != nil && c.matches(v) {
		n := w.grows(v, m.left)
		if n > MaxStringBytes {
			return types.LabelErrNode(c.id, types.WrapErr(tooLong(c.function, n)))
		}
		m.charge(2*n, c.function)
	}
	if w.run != nil && c.matches(v) {
		if out := w.run(m, v, &c.cache); out != nil {
			return types.LabelErrNode(c.id, out)
		}
	}
	return nil
}

// matches reports whether the arguments are of the types the function's
// bounds read; other ones reach the implementation, which refuses them.
func (c *meteredCall) matches(v call) bool {
	if c.work.args == "" {
		return true
	}
	return argTypes(c.work.args, v)
}

// argTypes checks the arguments against a word of letters: s a string, b
// bytes, i an int, l a list, m a map, . anything.
func argTypes(want string, v call) bool {
	for i, x := range [4]ref.Val{v.a, v.b, v.c, v.d} {
		if i >= v.n || i >= len(want) {
			return true
		}
		ok := true
		switch want[i] {
		case 's':
			_, ok = x.(types.String)
		case 'b':
			_, ok = x.(types.Bytes)
		case 'i':
			_, ok = x.(types.Int)
		case 'l':
			_, ok = x.(traits.Lister)
		case 'm':
			_, ok = x.(traits.Mapper)
		}
		if !ok {
			return false
		}
	}
	return true
}

func (c *meteredCall) invoke(v call) ref.Val {
	if impl := c.impl; impl != nil && (impl.OperandTrait == 0 || v.a.Type().HasTrait(impl.OperandTrait)) {
		switch {
		case v.n == 1 && impl.Unary != nil:
			return types.LabelErrNode(c.id, impl.Unary(v.a))
		case v.n == 2 && impl.Binary != nil:
			return types.LabelErrNode(c.id, impl.Binary(v.a, v.b))
		case impl.Function != nil:
			return types.LabelErrNode(c.id, impl.Function(v.args()...))
		}
	}
	if v.a.Type().HasTrait(traits.ReceiverType) {
		return types.LabelErrNode(c.id, v.a.(traits.Receiver).Receive(c.function, c.overload, v.args()[1:]))
	}
	if c.variadic {
		return types.NewErrWithNodeID(c.id, "no such overload: %s %d", c.function, c.id)
	}
	return types.NewErrWithNodeID(c.id, "no such overload: %s", c.function)
}

// dynamicIndex reports whether checked reads an element by a computed key.
func dynamicIndex(checked *cel.Ast) bool {
	found := false
	ast.PostOrderVisit(checked.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() != ast.CallKind {
			return
		}
		c := e.AsCall()
		if fn := c.FunctionName(); fn == operators.Index || fn == operators.OptIndex {
			found = found || len(c.Args()) == 2 && c.Args()[1].Kind() != ast.LiteralKind
		}
	}))
	return found
}

// meterKeys charges a computed key its length: a map hashes it.
func meterKeys(env *cel.Env) interpreter.InterpretableDecorator {
	fac := interpreter.NewAttributeFactory(containers.DefaultContainer, env.CELTypeAdapter(), env.CELTypeProvider())
	// cel-go decorates an attribute again for every field selected on it.
	seen := map[interpreter.Attribute]bool{}
	return func(i interpreter.Interpretable) (interpreter.Interpretable, error) {
		a, ok := i.(interpreter.InterpretableAttribute)
		if !ok || seen[a.Attr()] {
			return i, nil
		}
		seen[a.Attr()] = true
		return &meteredKey{InterpretableAttribute: a, fac: fac}, nil
	}
}

type meteredKey struct {
	interpreter.InterpretableAttribute
	fac interpreter.AttributeFactory
}

func (k *meteredKey) key(vars interpreter.Activation) (interpreter.Qualifier, error) {
	v, err := k.Resolve(vars)
	if err != nil {
		return nil, err
	}
	n := 0
	switch s := v.(type) {
	case string:
		n = len(s)
	case types.String:
		n = len(s)
	}
	if n > freeWork {
		meterOf(vars).charge(int64(n), operators.Index)
	}
	return k.fac.NewQualifier(nil, k.Attr().ID(), v, k.Attr().IsOptional())
}

// Qualify and QualifyIfPresent are called when the attribute is the key of
// an index.
func (k *meteredKey) Qualify(vars interpreter.Activation, obj any) (any, error) {
	q, err := k.key(vars)
	if err != nil {
		return nil, err
	}
	return q.Qualify(vars, obj)
}

func (k *meteredKey) QualifyIfPresent(vars interpreter.Activation, obj any, presenceOnly bool) (any, bool, error) {
	q, err := k.key(vars)
	if err != nil {
		return nil, false, err
	}
	return q.QualifyIfPresent(vars, obj, presenceOnly)
}

const (
	// MaxNodes bounds the size of an expression after its macros are
	// expanded.
	MaxNodes = 10_000
	// MaxTypeDepth bounds how deep the lists, maps and optionals an
	// expression builds nest, variables included. The type checker compares
	// such types over and over: it took minutes for sixty lists each made of
	// the one before, bound with cel.bind.
	MaxTypeDepth = 24
	// MaxCheckWork bounds the work of the type checker on one expression, in
	// units of about 100 ns (Env.CheckWork): about a second at the most.
	MaxCheckWork = 10_000_000
)

// checking is what a call of a function with type parameters is to the type
// checker: the overloads it tries, and the type variables they have. It
// copies every variable it has found so far for every overload it tries, so
// its time grows with the square of an expression's length: 30 KB of {}, {}, …
// took 10 s.
type checking struct{ tries, variables int64 }

func checkingOf(env *cel.Env) map[string]checking {
	out := map[string]checking{}
	for name, fn := range env.Functions() {
		c := checking{}
		for _, o := range fn.OverloadDecls() {
			if n := len(o.TypeParams()); n > 0 {
				c.tries++
				c.variables += int64(n)
			}
		}
		if c.tries > 0 {
			out[name] = c
		}
	}
	return out
}

func (e *Env) checkWork(a *cel.Ast) int64 {
	var sum checking
	add := func(tries, variables int64) { sum.tries += tries; sum.variables += variables }
	ast.PostOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(x ast.Expr) {
		switch x.Kind() {
		case ast.ListKind:
			if x.AsList().Size() == 0 {
				add(1, 1)
			}
		case ast.MapKind:
			if x.AsMap().Size() == 0 {
				add(1, 2)
			}
		case ast.CallKind:
			call := x.AsCall()
			c, ok := e.checking[call.FunctionName()]
			if !ok && call.IsMemberFunction() {
				if q, qualified := containers.ToQualifiedName(call.Target()); qualified {
					c = e.checking[q+"."+call.FunctionName()]
				}
			}
			add(c.tries, c.variables)
		case ast.ComprehensionKind:
			add(2, 2) // orderedFn and stepFn
		}
	}))
	return sum.tries * sum.variables / 2
}

// CheckWork is how much work checking the types of expr is, in units of about
// 100 ns; none for an expression that is refused before that. For a caller
// that has many expressions to compile: MaxCheckWork bounds each.
func (e *Env) CheckWork(expr string) int64 {
	p, err := e.Parse(expr)
	if err != nil {
		return 0
	}
	return e.checkWork(p.Ast)
}

func nodes(a *cel.Ast) int {
	n := 0
	ast.PostOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(ast.Expr) { n++ }))
	return n
}

func checkSize(a *cel.Ast) error {
	if n := nodes(a); n > MaxNodes {
		return fmt.Errorf("the expression has %d parts, more than %d", n, MaxNodes)
	}
	if d := (typeDepth{}).of(a.NativeRep().Expr()); d > MaxTypeDepth {
		return fmt.Errorf("the expression builds values that nest %d deep, more than %d", d, MaxTypeDepth)
	}
	return nil
}

// typeDepth works out how deep the type of an expression nests, at most;
// it holds the depths of the bound variables.
type typeDepth map[string]int

func (v typeDepth) of(e ast.Expr) int {
	d := 0
	switch e.Kind() {
	case ast.IdentKind:
		return v[e.AsIdent()]
	case ast.SelectKind:
		return v.of(e.AsSelect().Operand())
	case ast.ListKind:
		for _, x := range e.AsList().Elements() {
			d = max(d, v.of(x))
		}
		return d + 1
	case ast.MapKind:
		for _, x := range e.AsMap().Entries() {
			d = max(d, v.of(x.AsMapEntry().Key()), v.of(x.AsMapEntry().Value()))
		}
		return d + 1
	case ast.CallKind:
		c := e.AsCall()
		if c.IsMemberFunction() {
			d = v.of(c.Target())
		}
		for _, x := range c.Args() {
			d = max(d, v.of(x))
		}
		switch c.FunctionName() {
		case "of", "optional.of", "ofNonZeroValue", "optional.ofNonZeroValue", "cel.@mapInsert", operators.OptSelect, operators.OptIndex:
			d++
		case "value":
			d = max(d-1, 0)
		}
		return d
	case ast.ComprehensionKind:
		c := e.AsComprehension()
		vars := []string{c.IterVar(), c.IterVar2(), c.AccuVar()}
		before := make([]int, len(vars))
		for i, name := range vars {
			before[i] = v[name]
		}
		items := max(v.of(c.IterRange())-1, 0)
		start := v.of(c.AccuInit())
		v[c.IterVar()], v[c.IterVar2()], v[c.AccuVar()] = items, items, start
		// The accumulator is as deep as the step makes it.
		v[c.AccuVar()] = max(start, v.of(c.LoopCondition()), v.of(c.LoopStep()))
		d = v.of(c.Result())
		for i, name := range vars {
			v[name] = before[i]
		}
	}
	return d
}

// Functions lists the functions of the environment, sorted.
func (e *Env) Functions() []string { return slices.Sorted(maps.Keys(e.full.Functions())) }
