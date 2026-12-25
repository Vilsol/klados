package ui

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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
	// File is the one it is written in: the template's, or that of a fragment.
	File string `json:"-"`
	// Program is planned with the cost limit of its place, and the work limit
	// of a panel expression (section 5.6).
	Program   *celenv.Program `json:"-"`
	CostLimit uint64          `json:"costLimit"`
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
	// Target is the GVR the loader checked the plugin's verbs for, where the
	// expression names the object a feature reads or an action changes: the
	// evaluator and RunAction accept no other kind (CheckTarget, CheckObject).
	Target string `json:"target,omitempty"`
	// Among are the GVRs it did so for where the reference may be to any of them.
	Among []string `json:"among,omitempty"`
	// Compared, for the filter of a view with args, are its comparisons with them,
	// and Rest is what else has to be true, "" for nothing: only that is one of the
	// kind's cells, and never the filter as a whole.
	Compared []Comparison `json:"compared,omitempty"`
	Rest     string       `json:"rest,omitempty"`
	// Data, Lets and Views name the data sources, let names and views the
	// expression reads (data.<name>, let.<name>, views.<name>); "" means
	// one chosen at run time (data[x]), that is any of them.
	Data []string `json:"data,omitempty"`
	// Sources names those it reads something about (sources.<name>), which
	// their state does not keep from evaluating.
	Sources []string `json:"sources,omitempty"`
	// Failed names those of Sources of which it reads whether they failed.
	Failed []string `json:"failed,omitempty"`
	Lets   []string `json:"lets,omitempty"`
	Views  []string `json:"views,omitempty"`
	// Tallies names the facets and sums of views it reads
	// ("nodes.facets.ready"); with "" for a part chosen at run time, or not at
	// all because the whole map is read.
	Tallies []string `json:"-"`
	// Host names the fields of host it reads, two levels deep ("now",
	// "cluster.name"); "" means all of it.
	Host []string `json:"host,omitempty"`
	// Inputs names the inputs of the form it reads, "" one chosen at run time.
	// Secret: one of them may be sensitive. Blind: what it gives may be shown, so
	// it reads "•••" for a sensitive one.
	Inputs []string `json:"inputs,omitempty"`
	Secret bool     `json:"secret,omitempty"`
	Blind  bool     `json:"-"`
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
	prg    *celenv.Program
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
	p, err := templateEnv().Parse(src)
	if err != nil {
		var se *celenv.SyntaxError
		if !errors.As(err, &se) {
			return &compiled{err: &celIssue{msg: err.Error(), offset: -1}}
		}
		iss := parseIssue(se.Err, se.Text)
		iss.offset = se.SourceOffset(iss.offset)
		return &compiled{err: iss}
	}
	xenv, err := c.declare(p.Env, p.Free)
	if err != nil {
		return &compiled{parsed: p, err: &celIssue{msg: err.Error(), offset: -1}}
	}
	checked, iss := xenv.Check(p.Ast)
	if iss != nil && iss.Err() != nil {
		ci := checkIssue(iss, p.Text, p)
		ci.offset = p.SourceOffset(ci.offset)
		return &compiled{parsed: p, err: ci}
	}
	prg, err := celenv.Plan(xenv, checked, celenv.PanelLimits(limit))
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
	msg := strings.ReplaceAll(err.Error(), LetVariable, nLet)
	offset := -1
	if m := errPrefix.FindStringSubmatchIndex(msg); m != nil {
		line, _ := strconv.Atoi(msg[m[2]:m[3]])
		col, _ := strconv.Atoi(msg[m[4]:m[5]])
		offset = offsetOf(src, line, col)
		msg = msg[m[1]:]
	}
	if i := strings.Index(msg, "\n"); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.TrimPrefix(msg, "Syntax error: ")
	fix := "check the expression's syntax (CEL)"
	switch {
	case strings.Contains(msg, "recursion limit"), strings.Contains(msg, "recursion depth"):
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
		if tok == "" && strings.Contains(src, "\n") {
			msg, fix = "a line break inside a string", `in double quotes YAML makes a line break of \n: write \\n`
		}
	}
	if strings.Contains(src, "${") {
		fix = "${…} belongs in text fields; an expression field is CEL as a whole"
	} else if looksLikeText(src) {
		fix = "this field takes an expression; to show text, quote it as a CEL string: \"'" + strings.ReplaceAll(src, LetVariable, nLet) + "'\""
	}
	if strings.HasPrefix(msg, "the expression ") && offset < 0 {
		// celenv's own limits.
		return &celIssue{msg: msg, fix: "split it with let or a helper", offset: -1}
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
	msg := strings.ReplaceAll(e.Message, LetVariable, nLet)
	if m := noOverload.FindStringSubmatch(msg); m != nil {
		fn, args := m[1], dynWord.ReplaceAllString(m[2], "any")
		if !strings.HasPrefix(fn, "_") {
			if o := identOffset(src, fn); o >= 0 {
				offset = o
			}
		}
		return &celIssue{msg: fmt.Sprintf("%s does not take %s", displayFn(fn), args), fix: overloadFix(fn, args), offset: offset}
	}
	if m := undeclared.FindStringSubmatch(msg); m != nil {
		name := m[1]
		if o := identOffset(src, name); o >= 0 {
			offset = o
		}
		fix, known := elsewhere[name]
		if !known {
			fix = didYouMean(name, functionNames())
		}
		if fix == "" {
			fix = "docs/plugin-ui/functions.md lists them"
		}
		return &celIssue{msg: fmt.Sprintf("unknown function %s", name), fix: fix, offset: offset}
	}
	return &celIssue{msg: msg, offset: offset}
}

// elsewhere is how CEL says what other languages have a function for.
var elsewhere = map[string]string{
	"concat": "lists and texts are joined with +", "append": "lists are joined with +", "push": "lists are joined with +",
	"len": "write size(x)", "length": "write size(x)", "count": "write size(x), or size(x.filter(i, …))",
	"includes": "write 'text'.contains('part'), or item in list", "some": "write x.exists(i, …)", "any": "write x.exists(i, …)", "every": "write x.all(i, …)", "find": "write x.filter(i, …)[?0].orValue({})",
	"toLowerCase": "write x.lowerAscii()", "toUpperCase": "write x.upperAscii()", "lower": "write x.lowerAscii()", "upper": "write x.upperAscii()",
	"default": "write x.?field.orValue('')", "coalesce": "write x.?field.orValue('')",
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
	case "_?_:_":
		return "? :"
	case "_&&_", "_||_":
		return strings.Trim(fn, "_")
	}
	return fn
}

func overloadFix(fn, args string) string {
	if fn == "_?_:_" {
		return "both sides need one type: for nothing write {} beside a map, '' beside a text, [] beside a list, or dyn(null)"
	}
	return signatures(fn)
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
		return k == types.StringKind || k == types.IntKind || k == types.DoubleKind || k == types.UintKind || strings.Contains(t.TypeName(), "Quantity")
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

// pastLets are the let names of which an expression reads a field that may be missing: let.x.?field.
func pastLets(a *cel.Ast) (names []string) {
	ast.PreOrderVisit(ast.NavigateAST(a.NativeRep()), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() != ast.CallKind || e.AsCall().FunctionName() != "_?._" && e.AsCall().FunctionName() != "_[?_]" {
			return
		}
		if of := e.AsCall().Args()[0]; of.Kind() == ast.SelectKind && of.AsSelect().Operand().Kind() == ast.IdentKind && of.AsSelect().Operand().AsIdent() == LetVariable {
			names = append(names, of.AsSelect().FieldName())
		}
	}))
	return names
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

// namesGroup tells whether a refOf in a gives the group, which only later klados take.
func namesGroup(a *cel.Ast) (found bool) {
	ast.PostOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		found = found || e.Kind() == ast.CallKind && e.AsCall().FunctionName() == "refOf" && len(e.AsCall().Args()) > 2
	}))
	return found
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
		switch f {
		case LetVariable:
			f = nLet
		case celenv.StringsVariable:
			f = nStrings
		case celenv.NowVariable:
			f = nTime
		}
		out[i] = f
	}
	slices.Sort(out)
	return out
}

// LetVariable is the CEL variable that holds a template's let names
// (celenv.Env.Parse reads the reserved word let as it).
const LetVariable = celenv.LetVariable
