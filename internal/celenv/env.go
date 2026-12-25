// Package celenv is the CEL environment of klados: the one set of libraries
// and functions that the realtime Projector's cells and plugin UI templates
// compile against (docs/PLUGIN_UI.md, section 5).
//
// The environment has two layers. The core is the Projector's environment as
// it stood before plugin UI: the standard library, ext.Strings, ext.Bindings,
// optionals, controllerRef and health. The full environment adds the other
// ext libraries and the Kubernetes ones. Both are one environment to an
// author; the split is a cost measure. Compiling and planning an expression
// cost time in proportion to the functions its environment declares, so an
// expression that calls only core functions, which every built-in descriptor
// expression does, compiles against the core exactly as before, and the rest
// against the full environment (Env.Parse).
package celenv

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/containers"
	"github.com/google/cel-go/ext"
	"k8s.io/apiserver/pkg/cel/library"
)

// Cost limits (docs/PLUGIN_UI.md, section 5.6). A cost unit is cel-go's: about
// 40 ns of evaluation. Work (meter.go) is counted in units of about 1 ns.
const (
	// CellCostLimit bounds one expression that can be a cell: every
	// expression the Projector evaluates (its DefaultCostLimit).
	CellCostLimit = 1_000
	// PanelScalarCostLimit bounds a panel-only expression with a scalar value.
	PanelScalarCostLimit = 10_000
	// ListCostLimit bounds an expression that may build a list: rows, repeat,
	// chips, options, nodes, and the let of a template, which is evaluated once.
	ListCostLimit = 100_000
	// PagedRowsCostLimit bounds the rows expression of a paged table, and a rule
	// of a form, which may look through a whole file.
	PagedRowsCostLimit = 1_000_000
	// PanelCostBudget bounds one whole panel evaluation.
	PanelCostBudget = 2_000_000
	// CellWorkLimit bounds the data one cell expression handles, about 1 ms,
	// and PanelWorkLimit that of one panel expression, about 30 ms.
	CellWorkLimit  = 1 << 20
	PanelWorkLimit = 32 << 20
	// WorkPerCost is how many work units make a cost unit, where both are
	// added up: a panel's budget, a plugin's cells.
	WorkPerCost = 40
)

// Parser limits of template expressions (section 5.6). The Projector keeps
// cel-go's defaults: descriptor and printer-column expressions predate them.
const (
	TemplateExpressionLength = 4_096
	TemplateParserRecursion  = 32
)

// Options are the parser limits of an environment; zero keeps cel-go's
// default.
type Options struct {
	// ExpressionLength is the longest expression in code points.
	ExpressionLength int
	// ParserRecursion is the deepest nesting the parser accepts.
	ParserRecursion int
	// Let makes Parse read the template name let (section 5.4), which CEL
	// reserves, as the variable LetVariable.
	Let bool
}

// TemplateOptions are the limits of plugin UI templates.
var TemplateOptions = Options{ExpressionLength: TemplateExpressionLength, ParserRecursion: TemplateParserRecursion, Let: true}

// Env is the shared environment. Immutable; safe for concurrent use.
type Env struct {
	core, full *cel.Env
	// coreSafe holds the functions the core declares with the same overloads
	// as the full environment: a call to one of them means the same in both.
	coreSafe map[string]bool
	// fullOnly holds the functions only the full environment declares, or
	// declares with more overloads.
	fullOnly map[string]bool
	checking map[string]checking
	let      bool
}

// Default is the environment of the Projector, with cel-go's parser limits.
var Default = sync.OnceValue(func() *Env {
	env, err := New(Options{})
	if err != nil {
		panic(fmt.Sprintf("celenv: %v", err))
	}
	return env
})

// coreOptions declare the Projector's environment as it stood before plugin
// UI. Changing this list changes the cost of every built-in expression.
func coreOptions() []cel.EnvOption {
	return []cel.EnvOption{
		ext.Strings(), ext.Bindings(), cel.OptionalTypes(),
		cel.Function("controllerRef", cel.Overload("controllerRef_dyn", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(controllerRef))),
		cel.Function("health", cel.Overload("health_dyn", []*cel.Type{cel.DynType}, cel.DynType, cel.UnaryBinding(health))),
	}
}

// fullOptions are the libraries section 5.2 adds and the klados helpers
// (5.3). ext libraries take their latest version at the pinned cel-go
// (v0.27.0).
func fullOptions() []cel.EnvOption {
	return []cel.EnvOption{
		ext.Lists(), ext.Math(), ext.Sets(), ext.Encoders(), ext.TwoVarComprehensions(), ext.Regex(),
		library.Quantity(), library.URLs(), library.Format(), library.SemverLib(),
		cel.Lib(helperLib{}),
	}
}

// New builds the environment with the given parser limits.
func New(opts Options) (*Env, error) {
	limits := []cel.EnvOption{}
	if opts.ExpressionLength > 0 {
		limits = append(limits, cel.ParserExpressionSizeLimit(opts.ExpressionLength))
	}
	if opts.ParserRecursion > 0 {
		limits = append(limits, cel.ParserRecursionLimit(opts.ParserRecursion))
	}
	core, err := cel.NewEnv(append(coreOptions(), limits...)...)
	if err != nil {
		return nil, fmt.Errorf("core environment: %w", err)
	}
	if core, err = core.Extend(plannedNodes()...); err != nil {
		return nil, fmt.Errorf("core environment order: %w", err)
	}
	impls := implementations{}
	if core, err = core.Extend(cel.Lib(workLib{impls}), cel.Macros(optionalMacros()...)); err != nil {
		return nil, fmt.Errorf("core environment metering: %w", err)
	}
	full, err := core.Extend(fullOptions()...)
	if err != nil {
		return nil, fmt.Errorf("full environment: %w", err)
	}
	if err := checkWorks(full); err != nil {
		return nil, err
	}
	all, err := implementationsOf(full)
	if err != nil {
		return nil, fmt.Errorf("full environment: %w", err)
	}
	maps.Copy(impls, all)
	e := &Env{core: core, full: full, coreSafe: map[string]bool{}, fullOnly: map[string]bool{}, checking: checkingOf(full), let: opts.Let}
	coreFns := core.Functions()
	for name, fn := range full.Functions() {
		if c, ok := coreFns[name]; ok && slices.Equal(overloadIDs(c.OverloadDecls()), overloadIDs(fn.OverloadDecls())) {
			e.coreSafe[name] = true
		} else {
			e.fullOnly[name] = true
		}
	}
	return e, nil
}

func overloadIDs[T interface{ ID() string }](ols []T) []string {
	ids := make([]string, len(ols))
	for i, o := range ols {
		ids[i] = o.ID()
	}
	slices.Sort(ids)
	return ids
}

// Full is the whole environment, for callers that compile few expressions
// and need not care which layer an expression needs.
func (e *Env) Full() *cel.Env { return e.full }

// Syntax reports whether expr parses, without the analysis Parse does.
func (e *Env) Syntax(expr string) error {
	if _, iss := e.core.Parse(expr); iss != nil && iss.Err() != nil {
		return iss.Err()
	}
	return nil
}

// Parsed is an expression ready to declare its variables and compile.
type Parsed struct {
	Ast *cel.Ast
	// Env is the narrowest layer that declares every function the expression
	// calls: the core when it can, else the full environment. Declare the
	// variables with Extend on it, then check and plan there.
	Env *cel.Env
	// Free lists, sorted, the identifiers no macro or comprehension binds and
	// that are not the namespace of a namespaced call (strings.quote(...),
	// math.greatest(...)): the names the expression reads. With Options.Let,
	// let is LetVariable here.
	Free []string
	// Text is what was parsed: the expression, with let rewritten under
	// Options.Let. Positions in the AST and in checker messages are in Text.
	Text   string
	shifts []int
}

// SourceOffset maps a byte offset in Text to the expression as written.
func (p *Parsed) SourceOffset(off int) int { return unshiftLet(off, p.shifts) }

// Parse parses expr. Every comprehension ranges over its map in key
// order (order.go). An expression that calls a function the core lacks, or
// declares with fewer overloads, is parsed again by the full environment,
// whose macros may expand it differently. A syntax error is the core's
// message, as before the full environment existed.
//
// Under Options.Let the name let that starts a chain (let.p, let['p']) is read
// as the variable LetVariable, and a syntax error is a *SyntaxError.
func (e *Env) Parse(expr string) (*Parsed, error) {
	text, shifts := expr, []int(nil)
	if e.let {
		text, shifts = rewriteLet(expr)
	}
	fail := func(err error) error {
		if e.let {
			return &SyntaxError{Err: err, Text: text, shifts: shifts}
		}
		return err
	}
	parsed, iss := e.core.Parse(text)
	if iss != nil && iss.Err() != nil {
		return nil, fail(iss.Err())
	}
	if err := e.checkParsed(parsed); err != nil {
		return nil, fail(err)
	}
	free, core := e.analyse(parsed)
	if core {
		prepare(parsed)
		return &Parsed{Ast: parsed, Env: e.core, Free: free, Text: text, shifts: shifts}, nil
	}
	parsed, iss = e.full.Parse(text)
	if iss != nil && iss.Err() != nil {
		return nil, fail(iss.Err())
	}
	if err := e.checkParsed(parsed); err != nil {
		return nil, fail(err)
	}
	free, _ = e.analyse(parsed)
	prepare(parsed)
	return &Parsed{Ast: parsed, Env: e.full, Free: free, Text: text, shifts: shifts}, nil
}

// checkParsed refuses an expression that would take long to check.
func (e *Env) checkParsed(parsed *cel.Ast) error {
	if err := checkSize(parsed); err != nil {
		return err
	}
	if e.checkWork(parsed) > MaxCheckWork {
		return fmt.Errorf("the expression has too many comparisons, calls, and empty lists and maps for its types to be checked")
	}
	return nil
}

// analyse walks parsed once for its free identifiers and for whether every
// call means the same in the core as in the full environment. A namespaced
// call is a member call on an identifier to the parser; the checker resolves
// the qualified name first, so that name decides, and the namespace is not
// read.
func (e *Env) analyse(parsed *cel.Ast) (free []string, core bool) {
	core = true
	idents := map[string]bool{}
	bound := map[string]bool{}
	var namespaces map[int64]bool
	ast.PreOrderVisit(ast.NavigateAST(parsed.NativeRep()), ast.NewExprVisitor(func(x ast.Expr) {
		switch x.Kind() {
		case ast.IdentKind:
			if !namespaces[x.ID()] {
				idents[x.AsIdent()] = true
			}
		case ast.ComprehensionKind:
			comp := x.AsComprehension()
			bound[comp.IterVar()] = true
			bound[comp.AccuVar()] = true
			if comp.HasIterVar2() {
				bound[comp.IterVar2()] = true
			}
		case ast.CallKind:
			call := x.AsCall()
			if call.IsMemberFunction() {
				if q, qualified := containers.ToQualifiedName(call.Target()); qualified {
					name := q + "." + call.FunctionName()
					if e.coreSafe[name] || e.fullOnly[name] {
						core = core && e.coreSafe[name]
						if namespaces == nil {
							namespaces = map[int64]bool{}
						}
						markNamespace(call.Target(), namespaces)
						return
					}
				}
			}
			core = core && e.coreSafe[call.FunctionName()]
		}
	}))
	for name := range idents {
		if !bound[name] {
			free = append(free, name)
		}
	}
	slices.Sort(free)
	return free, core
}

// markNamespace marks the identifier at the root of a qualified name.
func markNamespace(x ast.Expr, ids map[int64]bool) {
	for x.Kind() == ast.SelectKind {
		x = x.AsSelect().Operand()
	}
	ids[x.ID()] = true
}

// Field is what a name of an expression of a template stands for in an object: its
// top-level field. A status or spec that is not there yet has no fields, so that
// status.?phase.orValue('none') finds none in it.
func Field(obj map[string]any, name string) (any, bool) {
	v, ok := obj[name]
	if !ok && (name == "status" || name == "spec") {
		return noFields, true
	}
	return v, ok
}

var noFields = map[string]any{}
