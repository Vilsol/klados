package celenv

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types/ref"

	"github.com/Vilsol/klados/internal/resource"
)

// eval compiles expr as the Projector does (free identifiers are dyn
// variables) and evaluates it on vars.
func eval(t *testing.T, e *Env, expr string, vars map[string]any) (ref.Val, error) {
	t.Helper()
	prg, err := program(e, expr, PanelLimits(PanelScalarCostLimit))
	if err != nil {
		return nil, err
	}
	val, _, err := run(prg, vars)
	return val, err
}

func run(prg *Program, vars map[string]any) (ref.Val, Usage, error) {
	if vars == nil {
		vars = map[string]any{}
	}
	act, err := cel.NewActivation(vars)
	if err != nil {
		return nil, Usage{}, err
	}
	return prg.Eval(context.Background(), act)
}

// program compiles expr as the Projector and templates do, with its free
// names declared.
func program(e *Env, expr string, lim Limits) (*Program, error) {
	p, err := e.Parse(expr)
	if err != nil {
		return nil, err
	}
	opts := make([]cel.EnvOption, len(p.Free))
	for i, name := range p.Free {
		opts[i] = cel.Variable(name, cel.DynType)
	}
	env, err := p.Env.Extend(opts...)
	if err != nil {
		return nil, err
	}
	checked, iss := env.Check(p.Ast)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	return Plan(env, checked, lim)
}

func mustEval(t *testing.T, e *Env, expr string, vars map[string]any) any {
	t.Helper()
	val, err := eval(t, e, expr, vars)
	testza.AssertNoError(t, err, expr)
	if err != nil {
		return nil
	}
	native, err := toNative(val)
	testza.AssertNoError(t, err, expr)
	return native
}

// Every library section 5.2 lists exists at the pinned cel-go and
// Kubernetes versions, with the spec's examples.
func TestLibraries(t *testing.T) {
	e := Default()
	cases := []struct {
		expr string
		want any
	}{
		// ext.Strings, ext.Bindings, optionals: the Projector's before.
		{"'a,b'.split(',').join('+')", "a+b"},
		{"'%s=%d'.format(['n', 3])", "n=3"},
		{"cel.bind(x, 2, x * x)", int64(4)},
		{"{'a': 1}[?'b'].orValue(7)", int64(7)},
		{"optional.of(1).hasValue()", true},
		// ext.Lists
		{"[1, 2, 3].slice(1, 3)", []any{int64(2), int64(3)}},
		{"[[1], [2, [3]]].flatten()", []any{int64(1), int64(2), []any{int64(3)}}},
		{"[1, 1, 2].distinct()", []any{int64(1), int64(2)}},
		{"[3, 1, 2].sort()", []any{int64(1), int64(2), int64(3)}},
		{"[{'n': 2}, {'n': 1}].sortBy(x, x.n).map(x, x.n)", []any{int64(1), int64(2)}},
		{"[1, 2].reverse()", []any{int64(2), int64(1)}},
		{"'ab'.reverse()", "ba"},
		{"lists.range(3)", []any{int64(0), int64(1), int64(2)}},
		// ext.Math
		{"math.greatest(1, 5, 3)", int64(5)},
		{"math.least([4, 2])", int64(2)},
		{"math.round(2.5)", 3.0},
		{"math.abs(-4)", int64(4)},
		// ext.Sets
		{"sets.contains([1, 2, 3], [1, 3])", true},
		{"sets.intersects([1], [2])", false},
		// ext.Encoders
		{"base64.encode(b'hi')", "aGk="},
		{"string(base64.decode('aGk='))", "hi"},
		// ext.TwoVarComprehensions
		{"{'a': 1, 'b': 2}.all(k, v, v > 0)", true},
		{"[5, 6].transformList(i, v, i + v)", []any{int64(5), int64(7)}},
		{"{'a': 1}.transformMap(k, v, v + 1)", map[string]any{"a": int64(2)}},
		// ext.Regex
		{"regex.extract('v1.2.3', '[0-9]+').orValue('')", "1"},
		{"regex.replace('a-b-c', '-', '+')", "a+b+c"},
		// Kubernetes quantity, url, format, semver
		{"quantity('512Mi').isGreaterThan(quantity('1Ki'))", true},
		{"quantity('250m').asApproximateFloat()", 0.25},
		{"isQuantity('nope')", false},
		{"url('https://example.com:8443/a?b=c').getHost()", "example.com:8443"},
		{"isURL('not a url')", false},
		{"format.dns1123Label().validate('ok-name').hasValue()", false},
		{"format.dns1123Label().validate('Not_OK').hasValue()", true},
		{"semver('1.2.3').major()", int64(1)},
		{"semver('1.2.3').isLessThan(semver('1.10.0'))", true},
		// klados functions that predate plugin UI
		{"controllerRef({'ownerReferences': [{'kind': 'ReplicaSet', 'name': 'r', 'controller': true}]}).kind", "ReplicaSet"},
		{"health({'phase': 'Failed'}).level", "unhealthy"},
	}
	for _, c := range cases {
		testza.AssertEqual(t, c.want, mustEval(t, e, c.expr, nil), c.expr)
	}
}

func builtinExprs() []string {
	var out []string
	for _, d := range resource.BuiltinDescriptors() {
		for _, c := range d.Columns {
			out = append(out, c.Expr, c.SortExpr)
			for _, in := range c.Inputs {
				out = append(out, in)
			}
		}
		for _, f := range d.OverviewFields {
			out = append(out, f.Expr)
		}
		for _, a := range d.Actions {
			out = append(out, a.DisabledWhen)
		}
	}
	raw, err := os.ReadFile("../resource/testdata/discovery_descriptors.json")
	if err != nil {
		panic(err)
	}
	var f struct {
		JSONPaths  []struct{ Expr string } `json:"jsonPaths"`
		ScalePaths []struct{ Expr string } `json:"scalePaths"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		panic(err)
	}
	for _, p := range append(f.JSONPaths, f.ScalePaths...) {
		out = append(out, p.Expr)
	}
	return out
}

// Every built-in and printer-column expression compiles against the core,
// the Projector's environment as it was before the libraries came: their
// compile cost and meaning cannot change.
func TestBuiltinsStayInTheCore(t *testing.T) {
	e := Default()
	n := 0
	for _, expr := range builtinExprs() {
		if strings.TrimSpace(expr) == "" {
			continue
		}
		p, err := e.Parse(expr)
		testza.AssertNoError(t, err, expr)
		if err == nil && p.Env != e.core {
			t.Errorf("%q compiles against the full environment", expr)
		}
		n++
	}
	testza.AssertGreater(t, n, 300)
}

func TestParseChoosesTheLayer(t *testing.T) {
	e := Default()
	cases := []struct {
		expr string
		core bool
		free []string
	}{
		{"metadata.name", true, []string{"metadata"}},
		{"strings.quote(metadata.name)", true, []string{"metadata"}},
		{"optional.none().orValue(spec.x)", true, []string{"spec"}},
		{"strings.quote(strings.x)", true, []string{"strings"}},
		// A field named like a namespace is still a field.
		{"math.x + sets.y", true, []string{"math", "sets"}},
		{"math.greatest(spec.a, 1)", false, []string{"spec"}},
		{"sets.contains(spec.a, [1])", false, []string{"spec"}},
		{"base64.encode(b'x')", false, nil},
		// reverse has a list overload only in the full environment.
		{"metadata.name.reverse()", false, []string{"metadata"}},
		{"spec.items.sortBy(i, i.n)", false, []string{"spec"}},
		{"spec.m.all(k, v, v > 0)", false, []string{"spec"}},
		{"spec.items.all(v, v > 0)", true, []string{"spec"}},
		{"quantity(spec.q).asInteger()", false, []string{"spec"}},
		// An unknown function is reported by the full environment, with the
		// core's message.
		{"nope(spec)", false, []string{"spec"}},
	}
	for _, c := range cases {
		p, err := e.Parse(c.expr)
		testza.AssertNoError(t, err, c.expr)
		testza.AssertEqual(t, c.core, p.Env == e.core, c.expr)
		testza.AssertEqual(t, c.free, p.Free, c.expr)
	}
	_, err := eval(t, e, "nope(spec)", map[string]any{"spec": 1})
	testza.AssertContains(t, err.Error(), "undeclared reference to 'nope' (in container '')")
	_, err = e.Parse("spec.")
	testza.AssertContains(t, err.Error(), "Syntax error")
}

// Every function the core declares means the same in the full environment,
// or is marked full-only, so the layer an expression compiles against never
// changes its meaning.
func TestLayersAgree(t *testing.T) {
	e := Default()
	for name := range e.core.Functions() {
		testza.AssertTrue(t, e.coreSafe[name] != e.fullOnly[name], name)
	}
	for name := range e.full.Functions() {
		testza.AssertTrue(t, e.coreSafe[name] || e.fullOnly[name], name)
	}
	testza.AssertTrue(t, e.fullOnly["reverse"])
	testza.AssertTrue(t, e.coreSafe["size"])
}

func TestLimits(t *testing.T) {
	deep := strings.Repeat("[", 40) + "1" + strings.Repeat("]", 40)
	long := "'" + strings.Repeat("x", TemplateExpressionLength) + "'"
	tmpl, err := New(TemplateOptions)
	testza.AssertNoError(t, err)

	// The Projector keeps cel-go's defaults.
	for _, expr := range []string{deep, long} {
		_, err := Default().Parse(expr)
		testza.AssertNoError(t, err)
	}
	_, err = tmpl.Parse(deep)
	testza.AssertContains(t, err.Error(), "recursion limit exceeded: 32")
	_, err = tmpl.Parse(long)
	testza.AssertContains(t, err.Error(), "expression code point size exceeds limit")
	_, err = tmpl.Parse("math.greatest(" + strings.Repeat("(", 40) + "1" + strings.Repeat(")", 40) + ")")
	testza.AssertNotNil(t, err)

	// Cost limits stop a library call that builds a large list.
	_, err = eval(t, Default(), "lists.range(100000).map(x, x * 2).size()", nil)
	testza.AssertContains(t, err.Error(), "cost limit")
}

func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		if _, err := New(Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCompile is one expression's compile as the Projector does it, in
// each layer: what a cell (core) and a template expression (full) cost.
func BenchmarkCompile(b *testing.B) {
	for _, bc := range []struct{ name, expr string }{
		{"core", "status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True')"},
		{"full", "isTrue(self, 'Ready')"},
	} {
		b.Run(bc.name, func(b *testing.B) {
			for b.Loop() {
				p, err := Default().Parse(bc.expr)
				if err != nil {
					b.Fatal(err)
				}
				opts := make([]cel.EnvOption, len(p.Free))
				for i, name := range p.Free {
					opts[i] = cel.Variable(name, cel.DynType)
				}
				env, err := p.Env.Extend(opts...)
				if err != nil {
					b.Fatal(err)
				}
				checked, iss := env.Check(p.Ast)
				if iss != nil && iss.Err() != nil {
					b.Fatal(iss.Err())
				}
				if _, err := Plan(env, checked, CellLimits(CellCostLimit)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Under the template options let is a name (section 5.4): Parse reads it as
// LetVariable, outside strings and field names, and maps positions back.
// The Projector's environment keeps CEL's grammar, where let is reserved.
func TestParseReadsLetInTemplates(t *testing.T) {
	env, err := New(TemplateOptions)
	testza.AssertNoError(t, err)
	p, err := env.Parse("let.p[0] + 'let' + spec.let + let['q']")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{LetVariable, "spec"}, p.Free)
	testza.AssertEqual(t, "__let__.p[0] + 'let' + spec.let + __let__['q']", p.Text)
	testza.AssertEqual(t, 0, p.SourceOffset(0))
	testza.AssertEqual(t, 3, p.SourceOffset(7))
	testza.AssertEqual(t, len("let.p[0] + 'let' + spec.let + "), p.SourceOffset(len("__let__.p[0] + 'let' + spec.let + ")))

	for in, want := range map[string]string{
		`'''it's let''' + let.a`:       `'''it's let''' + __let__.a`,
		`"""a "let" b""" + let.a`:      `"""a "let" b""" + __let__.a`,
		`r'\' + let.a`:                 `r'\' + __let__.a`,
		`br'\' == b'' || let.a`:        `br'\' == b'' || __let__.a`,
		`'\'let' + let.a`:              `'\'let' + __let__.a`,
		"let.a // don't let\n + let.b": "__let__.a // don't let\n + __let__.b",
		`bar'let' + let.a`:             `bar'let' + __let__.a`,
	} {
		got, _ := rewriteLet(in)
		testza.AssertEqual(t, want, got)
	}

	_, err = env.Parse("let.p +")
	var se *SyntaxError
	testza.AssertTrue(t, errors.As(err, &se))
	testza.AssertNotContains(t, err.Error(), LetVariable)

	_, err = Default().Parse("let.p")
	testza.AssertNotNil(t, err)
	testza.AssertFalse(t, errors.As(err, &se))
}
