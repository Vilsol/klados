package celenv

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/cel"
)

// allocated runs f and returns the bytes it allocated.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// One call cannot build an unbounded value before a cost limit sees it: each
// of these allocated gigabytes, or would have, at a cost of a handful.
func TestGrowingCallsAreRefusedBeforeTheyAllocate(t *testing.T) {
	x := strings.Repeat("x", 1100)
	vars := map[string]any{"big": strings.Repeat("x", 700_000), "quotes": strings.Repeat(`"`, 300_000), "xs": strings.Repeat("x", 4000)}
	cases := []struct{ expr, err string }{
		{"size(lists.range(100000000))", "lists.range: 100000000 is more than 100000 items"},
		{fmt.Sprintf("'%s'.replace('x', '%s')", x, x), "replace: the result would be 1210000 bytes"},
		{fmt.Sprintf("'%s'.replace('x', '%s', 1000)", x, x), "replace: the result would be"},
		{fmt.Sprintf("'%s'.replace('', '%s')", x, x), "replace: the result would be"},
		{"[big, big].join()", "join: the result would be 1400000 bytes"},
		{"['a', 'b', 'c'].join(big)", "join: the result would be"},
		{"'%.100000000f'.format([1.0])", "format: the result would be"},
		{"'%.9999999999f'.format([1.0])", "format: the result would be"},
		{"'%s%s'.format([big, big])", "format: the result would be"},
		{"strings.quote(quotes)", "strings.quote: the result would be"},
		{"regex.replace(big, 'x', 'yy')", "regex.replace: the result would be"},
		{"size(regex.replace(xs, '(x)', '\\\\1\\\\1')) == 8000", ""},
		{"base64.encode(bytes(big + big))", "base64.encode: the result would be"},
	}
	for _, c := range cases {
		var err error
		got := allocated(func() { _, err = evalLimit(t, c.expr, ListCostLimit, vars) })
		if c.err == "" {
			testza.AssertNoError(t, err, c.expr[:min(60, len(c.expr))])
			continue
		}
		if err == nil {
			t.Errorf("%s: no error, want %q", c.expr[:min(60, len(c.expr))], c.err)
		} else {
			testza.AssertContains(t, err.Error(), c.err)
		}
		testza.AssertTrue(t, got < 8<<20, fmt.Sprintf("%s allocated %d bytes", c.expr[:min(60, len(c.expr))], got))
	}
}

// The guarded functions work as before below the bound, in both layers,
// and their results are charged by size, as string + is.
func TestGuardedFunctionsKeepTheirResults(t *testing.T) {
	runCases(t, map[string]any{"s": "a-b-c"}, []helperCase{
		{"s.replace('-', '+')", "a+b+c", ""},
		{"s.replace('-', '+', 1)", "a+b-c", ""},
		{"s.split('-').join()", "abc", ""},
		{"s.split('-').join(', ')", "a, b, c", ""},
		{"'%s/%d'.format(['x', 3])", "x/3", ""},
		{"'%.2f'.format([1.0 / 3.0])", "0.33", ""},
		{"strings.quote('a\"b')", `"a\"b"`, ""},
		{"regex.replace('a1b2', '[0-9]', '#')", "a#b#", ""},
		{"regex.replace('ab', '(a)(b)', '\\\\2\\\\1')", "ba", ""},
		{"base64.encode(b'hello')", "aGVsbG8=", ""},
		{"lists.range(3)", []any{int64(0), int64(1), int64(2)}, ""},
		{"lists.range(-1)", []any{}, ""},
	})
	_, small := evalCost(t, "s.replace('x', 'yy')", map[string]any{"s": "x"})
	_, large := evalCost(t, "s.replace('x', 'yy')", map[string]any{"s": strings.Repeat("x", 3000)})
	testza.AssertTrue(t, large >= small+300, fmt.Sprintf("costs %d and %d", small, large))
}

func evalLimit(t *testing.T, expr string, limit uint64, vars map[string]any) (any, error) {
	t.Helper()
	p, err := Default().Parse(expr)
	if err != nil {
		return nil, err
	}
	var decls []cel.EnvOption
	for _, name := range p.Free {
		decls = append(decls, cel.Variable(name, cel.DynType))
	}
	env, err := p.Env.Extend(decls...)
	if err != nil {
		return nil, err
	}
	checked, iss := env.Check(p.Ast)
	if iss != nil && iss.Err() != nil {
		return nil, iss.Err()
	}
	prg, err := env.Program(checked, cel.CostLimit(limit))
	if err != nil {
		return nil, err
	}
	v, _, err := prg.Eval(vars)
	if err != nil {
		return nil, err
	}
	return v.Value(), nil
}

// fromYaml reads YAML 1.1 with aliases; an alias bomb within its 256 KiB of
// input is refused by the parser, not expanded.
func TestFromYamlRefusesAliasBombs(t *testing.T) {
	var b strings.Builder
	b.WriteString("a: &a [\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\"]\n")
	for i := 'b'; i <= 'j'; i++ {
		fmt.Fprintf(&b, "%c: &%c [*%c,*%c,*%c,*%c,*%c,*%c,*%c,*%c,*%c]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	var err error
	vars := map[string]any{"s": b.String()}
	got := allocated(func() { _, err = eval(t, Default(), "fromYaml(s)", vars) })
	testza.AssertNotNil(t, err)
	testza.AssertTrue(t, got < 64<<20, fmt.Sprintf("allocated %d bytes", got))
}
