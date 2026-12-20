package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/checker"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/types"

	"github.com/Vilsol/klados/internal/celenv"
)

// Expr is one compiled expression of a template, ready for the evaluator.
type Expr struct {
	// Source is the expression as written (for ${} parts, the text inside).
	Source string `json:"source"`
	// Type is the result the place expects (the schema's x-cel): bool,
	// string, int, number, timestamp, duration, quantity, list, map, ref or
	// any.
	Type string `json:"type"`
	Line int    `json:"line"`
	Col  int    `json:"column"`
	// Program is planned with the cost limit of its place (section 5.6).
	Program   cel.Program `json:"-"`
	CostLimit uint64      `json:"costLimit"`
	// Reads lists the free identifiers: host names and the object's fields.
	// let stands for the CEL variable LetVariable.
	Reads []string `json:"reads"`
	// Cell marks an expression that reads only the object and
	// plugins.<own>: the Projector can compute it as a cel: cell (3.5).
	Cell bool `json:"cell,omitempty"`
	// Invocation marks an expression evaluated when an action runs or a form
	// opens, not on every update.
	Invocation bool `json:"invocation,omitempty"`
	// Guards are the pointers of the enclosing when expressions, outermost
	// first: the evaluator folds them (section 3.10).
	Guards []string `json:"guards,omitempty"`
}

// envs is the template environment (celenv with the template limits).
var templateEnv = sync.OnceValue(func() *celenv.Env {
	e, err := celenv.New(celenv.TemplateOptions)
	if err != nil {
		panic(fmt.Sprintf("ui: template environment: %v", err))
	}
	return e
})

// functionNames lists every function and macro of the environment, for
// near-match suggestions.
var functionNames = sync.OnceValue(func() []string {
	var out []string
	for name := range templateEnv().Full().Functions() {
		if strings.HasPrefix(name, "@") || strings.HasPrefix(name, "_") || strings.Contains(name, "_") && !strings.Contains(name, ".") {
			continue
		}
		out = append(out, name)
	}
	out = append(out, "has", "all", "exists", "exists_one", "map", "filter", "countBy", "groupBy", "sumBy", "optMap", "optFlatMap", "transformList", "transformMap")
	slices.Sort(out)
	return slices.Compact(out)
})

// compiled is a cache entry: one expression planned with one cost limit.
type compiled struct {
	// free are the names the expression reads, let for LetVariable.
	free   []string
	prg    cel.Program
	parsed *celenv.Parsed
	out    *cel.Type
	err    *celIssue
	cost   uint64
}

type celIssue struct {
	msg, fix string
	offset   int // byte offset in the expression, -1 when unknown
}

type cacheKey struct {
	src   string
	limit uint64
}

// exprCache holds the expressions of one plugin load: the same expression in
// several places (a fragment included twice) compiles once.
type exprCache struct {
	m map[cacheKey]*compiled
	// envs holds the environments with the variables declared, by layer and
	// variable set: expressions that read the same names share one.
	envs map[envKey]*cel.Env
	// compiles counts the expressions compiled, for the bounds tests.
	compiles int
}

func (c *exprCache) cached(src string, limit uint64) bool {
	_, ok := c.m[cacheKey{src, limit}]
	return ok
}

func (c *exprCache) compile(src string, limit uint64) *compiled {
	k := cacheKey{src, limit}
	if r, ok := c.m[k]; ok {
		return r
	}
	r := c.compileCEL(src, limit)
	c.compiles++
	if c.m == nil {
		c.m = map[cacheKey]*compiled{}
	}
	c.m[k] = r
	return r
}

type envKey struct {
	layer *cel.Env
	vars  string
}

// declare returns the layer with the variables of free declared as dyn.
func (c *exprCache) declare(layer *cel.Env, free []string) (*cel.Env, error) {
	k := envKey{layer, strings.Join(free, ",")}
	if e, ok := c.envs[k]; ok {
		return e, nil
	}
	opts := make([]cel.EnvOption, len(free))
	for i, name := range free {
		opts[i] = cel.Variable(name, cel.DynType)
	}
	e, err := layer.Extend(opts...)
	if err != nil {
		return nil, err
	}
	if c.envs == nil {
		c.envs = map[envKey]*cel.Env{}
	}
	c.envs[k] = e
	return e, nil
}

func (c *exprCache) compileCEL(src string, limit uint64) *compiled {
	env := templateEnv()
	rewritten, shifts := rewriteLet(src)
	p, err := env.Parse(rewritten)
	if err != nil {
		iss := parseIssue(err, rewritten)
		iss.offset = unshift(iss.offset, shifts)
		return &compiled{err: iss}
	}
	xenv, err := c.declare(p.Env, p.Free)
	if err != nil {
		return &compiled{parsed: p, err: &celIssue{msg: err.Error(), offset: -1}}
	}
	checked, iss := xenv.Check(p.Ast)
	if iss != nil && iss.Err() != nil {
		ci := checkIssue(iss, rewritten, p)
		ci.offset = unshift(ci.offset, shifts)
		return &compiled{parsed: p, err: ci}
	}
	prg, err := xenv.Program(checked, cel.EvalOptions(cel.OptOptimize), cel.CostLimit(limit), cel.InterruptCheckFrequency(100))
	if err != nil {
		return &compiled{parsed: p, err: &celIssue{msg: err.Error(), offset: -1}}
	}
	r := &compiled{prg: prg, parsed: p, out: checked.OutputType(), free: authorNames(p.Free)}
	if est, err := xenv.EstimateCost(checked, sizeEstimator{}); err == nil {
		r.cost = est.Max
	}
	return r
}

// sizeEstimator assumes the sizes of unknown inputs for the static cost
// estimate (section 5.6): lists and maps at 100 entries, strings at 1,024
// characters. The estimate only warns.
type sizeEstimator struct{}

func (sizeEstimator) EstimateSize(element checker.AstNode) *checker.SizeEstimate {
	switch element.Type().Kind() {
	case types.StringKind, types.BytesKind:
		return &checker.SizeEstimate{Min: 0, Max: 1024}
	}
	return &checker.SizeEstimate{Min: 0, Max: 100}
}

func (sizeEstimator) EstimateCallCost(string, string, *checker.AstNode, []checker.AstNode) *checker.CallEstimate {
	return nil
}

var errPrefix = regexp.MustCompile(`(?m)^ERROR: <input>:(\d+):(\d+): `)

func parseIssue(err error, src string) *celIssue {
	msg := err.Error()
	offset := -1
	if m := errPrefix.FindStringSubmatchIndex(msg); m != nil {
		var line, col int
		fmt.Sscan(msg[m[2]:m[3]], &line)
		fmt.Sscan(msg[m[4]:m[5]], &col)
		offset = offsetOf(src, line, col)
		msg = msg[m[1]:]
	}
	if i := strings.Index(msg, "\n"); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.TrimPrefix(msg, "Syntax error: ")
	fix := "check the expression's syntax (CEL)"
	switch {
	case strings.Contains(msg, "recursion limit"):
		return &celIssue{msg: fmt.Sprintf("the expression nests deeper than %d levels", celenv.TemplateParserRecursion), fix: "split it with let or a helper", offset: -1}
	case strings.Contains(msg, "expression size") || strings.Contains(msg, "exceeds"):
		return &celIssue{msg: fmt.Sprintf("the expression is longer than %d characters", celenv.TemplateExpressionLength), fix: "split it with let or a helper", offset: -1}
	case strings.HasPrefix(msg, "mismatched input '<EOF>'"):
		msg = "the expression ends where more is expected"
	case strings.HasPrefix(msg, "mismatched input '"), strings.HasPrefix(msg, "extraneous input '"):
		tok := strings.SplitN(msg, "'", 3)[1]
		msg = "unexpected " + quoteWord(tok)
	case strings.HasPrefix(msg, "token recognition error at: '"):
		tok := strings.TrimSuffix(strings.TrimPrefix(msg, "token recognition error at: '"), "'")
		msg = "unexpected character " + quoteWord(tok)
	}
	if strings.Contains(src, "${") {
		fix = "${…} belongs in text fields; an expression field is CEL as a whole"
	} else if looksLikeText(src) {
		fix = "this field takes an expression; to show text, quote it as a CEL string: \"'" + src + "'\""
	}
	return &celIssue{msg: "syntax error: " + msg, fix: fix, offset: offset}
}

// looksLikeText guesses that a failed expression was meant as prose.
func looksLikeText(src string) bool {
	return strings.Count(src, " ") >= 2 && !strings.ContainsAny(src, "()[]{}'\"=<>!&|?")
}

func offsetOf(src string, line, col int) int {
	off := 0
	for l := 1; l < line; l++ {
		i := strings.IndexByte(src[off:], '\n')
		if i < 0 {
			return -1
		}
		off += i + 1
	}
	// col counts code points.
	n := 0
	for i := range src[off:] {
		if n == col {
			return off + i
		}
		n++
	}
	return len(src)
}

var (
	dynWord    = regexp.MustCompile(`\bdyn\b`)
	noOverload = regexp.MustCompile(`found no matching overload for '([^']+)' applied to '(.*)'`)
	undeclared = regexp.MustCompile(`undeclared reference to '([^']+)'`)
)

func checkIssue(iss *cel.Issues, src string, p *celenv.Parsed) *celIssue {
	errs := iss.Errors()
	e := errs[0]
	offset := -1
	if e.Location != nil && e.Location.Line() > 0 {
		offset = offsetOf(src, e.Location.Line(), e.Location.Column())
	}
	msg := e.Message
	if m := noOverload.FindStringSubmatch(msg); m != nil {
		fn, args := m[1], dynWord.ReplaceAllString(m[2], "any")
		if !strings.HasPrefix(fn, "_") {
			if o := identOffset(src, fn); o >= 0 {
				offset = o
			}
		}
		return &celIssue{msg: fmt.Sprintf("%s does not take %s", displayFn(fn), args), fix: signatures(fn), offset: offset}
	}
	if m := undeclared.FindStringSubmatch(msg); m != nil {
		name := m[1]
		if o := identOffset(src, name); o >= 0 {
			offset = o
		}
		fix := didYouMean(name, functionNames())
		if fix == "" {
			fix = "the helpers are listed in docs/PLUGIN_UI.md, section 5.3"
		}
		return &celIssue{msg: fmt.Sprintf("unknown function %s", name), fix: fix, offset: offset}
	}
	return &celIssue{msg: msg, offset: offset}
}

func displayFn(fn string) string {
	switch fn {
	case "_+_":
		return "+"
	case "_-_":
		return "-"
	case "_*_":
		return "*"
	case "_/_":
		return "/"
	case "_<_", "_<=_", "_>_", "_>=_":
		return strings.Trim(fn, "_")
	case "_==_", "_!=_":
		return strings.Trim(fn, "_")
	case "_[_]":
		return "indexing"
	case "_&&_", "_||_":
		return strings.Trim(fn, "_")
	}
	return fn
}

// signatures lists a function's overloads: "truncate takes (string, int)".
func signatures(fn string) string {
	f, ok := templateEnv().Full().Functions()[fn]
	if !ok {
		if strings.HasPrefix(fn, "_") {
			return "convert one side first: string(x), int(x), double(x)"
		}
		return ""
	}
	var sigs []string
	for _, o := range f.OverloadDecls() {
		var args []string
		for _, a := range o.ArgTypes() {
			args = append(args, typeName(a))
		}
		if o.IsMemberFunction() && len(args) > 0 {
			sigs = append(sigs, fmt.Sprintf("%s.%s(%s)", args[0], fn, strings.Join(args[1:], ", ")))
		} else {
			sigs = append(sigs, fmt.Sprintf("%s(%s)", fn, strings.Join(args, ", ")))
		}
	}
	slices.Sort(sigs)
	sigs = slices.Compact(sigs)
	if len(sigs) > 6 {
		sigs = sigs[:6]
	}
	if strings.HasPrefix(fn, "_") {
		return "convert one side first: string(x), int(x), double(x)"
	}
	return "it takes " + strings.Join(sigs, " or ")
}

func typeWithArticle(t *cel.Type) string {
	n := typeName(t)
	if a, ok := typeArticle[n]; ok {
		return a
	}
	return n
}

func typeName(t *cel.Type) string {
	switch t.Kind() {
	case types.DynKind:
		return "any"
	case types.ListKind:
		return "list"
	case types.MapKind:
		return "map"
	}
	return t.String()
}

// typeFits reports whether a checked output type can be the result a place
// expects. dyn fits everything; the evaluator checks at run time.
func typeFits(want string, t *cel.Type) bool {
	if t == nil || want == "any" || want == "" {
		return true
	}
	switch t.Kind() {
	case types.DynKind, types.AnyKind, types.NullTypeKind, types.ErrorKind, types.TypeParamKind, types.UnspecifiedKind:
		return true
	case types.OpaqueKind:
		if t.TypeName() == "optional_type" && len(t.Parameters()) == 1 {
			return typeFits(want, t.Parameters()[0])
		}
	}
	k := t.Kind()
	switch want {
	case "bool":
		return k == types.BoolKind
	case "string":
		return k == types.StringKind
	case "int":
		return k == types.IntKind || k == types.UintKind
	case "number", "double":
		return k == types.IntKind || k == types.UintKind || k == types.DoubleKind
	case "timestamp":
		return k == types.TimestampKind || k == types.StringKind || k == types.IntKind
	case "duration":
		return k == types.DurationKind || k == types.StringKind
	case "quantity":
		return k == types.StringKind || k == types.IntKind || k == types.DoubleKind || k == types.UintKind || k == types.OpaqueKind && strings.Contains(t.TypeName(), "Quantity")
	case "list":
		return k == types.ListKind
	case "map", "ref":
		return k == types.MapKind
	case "timestampOrString":
		return k == types.TimestampKind || k == types.StringKind
	}
	return true
}

var typeArticle = map[string]string{"bool": "a bool", "string": "a string", "int": "an int", "number": "a number", "double": "a number", "timestamp": "a timestamp", "duration": "a duration", "quantity": "a quantity", "list": "a list", "map": "a map", "ref": "a reference (a map)"}

func typeFixFor(want string) string {
	switch want {
	case "bool":
		return "compare it (x == 'Ready'), test it with has(x), or convert it"
	case "string":
		return "convert it with string(x)"
	case "int", "number":
		return "convert it with int(x) or double(x)"
	case "list":
		return "give a list, as x.?items.orValue([])"
	case "ref":
		return "build one with ref(gvr, namespace, name) or refOf(x)"
	case "map":
		return "give a map literal, as {'key': value}"
	case "timestamp":
		return "convert it with t(x)"
	}
	return ""
}

// walkSelects visits every field selection on an identifier chain: for
// host.cluster.name it calls f with ["host", "cluster", "name"] and the
// expression id. Index expressions with a constant string key count as
// selections.
func identChains(a *cel.Ast, f func(chain []string, id int64, optional bool)) {
	nav := ast.NavigateAST(a.NativeRep())
	var parentOf = map[int64]ast.Expr{}
	ast.PostOrderVisit(nav, ast.NewExprVisitor(func(e ast.Expr) {
		switch e.Kind() {
		case ast.SelectKind:
			parentOf[e.AsSelect().Operand().ID()] = e
		case ast.CallKind:
			c := e.AsCall()
			if c.FunctionName() == "_[_]" || c.FunctionName() == "_[?_]" {
				if len(c.Args()) == 2 {
					parentOf[c.Args()[0].ID()] = e
				}
			}
		}
	}))
	ast.PreOrderVisit(nav, ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() != ast.IdentKind {
			return
		}
		chain := []string{e.AsIdent()}
		cur := e
		opt := false
		for {
			p, ok := parentOf[cur.ID()]
			if !ok {
				break
			}
			if p.Kind() == ast.SelectKind {
				if p.AsSelect().IsTestOnly() {
					break
				}
				chain = append(chain, p.AsSelect().FieldName())
			} else {
				c := p.AsCall()
				k := c.Args()[1]
				if k.Kind() != ast.LiteralKind {
					chain = append(chain, "")
					break
				}
				s, ok := k.AsLiteral().Value().(string)
				if !ok {
					chain = append(chain, "")
					break
				}
				if c.FunctionName() == "_[?_]" {
					opt = true
				}
				chain = append(chain, s)
			}
			cur = p
		}
		f(chain, e.ID(), opt)
	}))
}

// readsHostNow reports whether the expression reads host.now.
func readsHostNow(a *cel.Ast) bool {
	found := false
	identChains(a, func(chain []string, _ int64, _ bool) {
		if len(chain) >= 2 && chain[0] == nHost && chain[1] == "now" {
			found = true
		}
	})
	return found
}

// singleIdent reports whether src parses as one bare identifier.
func singleIdent(src string) bool {
	p, err := templateEnv().Parse(src)
	if err != nil {
		return false
	}
	return p.Ast.NativeRep().Expr().Kind() == ast.IdentKind
}

func authorNames(free []string) []string {
	out := make([]string, len(free))
	for i, f := range free {
		if f == LetVariable {
			f = nLet
		}
		out[i] = f
	}
	slices.Sort(out)
	return out
}

// LetVariable is the CEL variable that holds a template's let names. CEL
// reserves the word let, so the loader rewrites the root let of a chain
// (let.p, let['p']) to this name before parsing; the evaluator binds it.
const LetVariable = "__let__"

// rewriteLet replaces every identifier let that is not a field name with
// LetVariable, outside string literals. shifts lists the offsets (in the
// rewritten text) after which positions moved, to map messages back.
func rewriteLet(src string) (string, []int) {
	if !strings.Contains(src, "let") {
		return src, nil
	}
	var b strings.Builder
	var shifts []int
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == 'l' && strings.HasPrefix(src[i:], "let") && (i == 0 || !isIdentByte(src[i-1])) && (i+3 == len(src) || !isIdentByte(src[i+3])) && !afterDot(src, i) {
			b.WriteString(LetVariable)
			shifts = append(shifts, b.Len())
			i += 2
			continue
		}
		b.WriteByte(c)
	}
	return b.String(), shifts
}

func afterDot(src string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch src[j] {
		case ' ', '\t', '\n', '\r':
			continue
		case '.':
			return true
		}
		return false
	}
	return false
}

// unshift maps an offset in the rewritten text back to the source.
func unshift(off int, shifts []int) int {
	if off < 0 {
		return off
	}
	d := len(LetVariable) - len("let")
	orig := off
	for _, s := range shifts {
		if off >= s {
			orig -= d
		} else if off > s-len(LetVariable) {
			// Inside the rewritten name: its start.
			orig -= off - (s - len(LetVariable))
		}
	}
	return orig
}
