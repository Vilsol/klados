package celenv

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The slowest expressions to compile within the limits of a template.
func TestReview2CompileTime(t *testing.T) {
	review2Only(t)
	env, err := New(TemplateOptions)
	if err != nil {
		t.Fatal(err)
	}
	chain := func(link, last string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "cel.bind(x%d, %s, ", i+1, strings.ReplaceAll(link, "$", fmt.Sprintf("x%d", i)))
		}
		b.WriteString(strings.ReplaceAll(last, "$", fmt.Sprintf("x%d", n)))
		return "cel.bind(x0, [1], " + b.String() + strings.Repeat(")", n+1)
	}
	fill := func(unit, sep string) string {
		return strings.Repeat(unit+sep, (4000-len(unit))/(len(unit)+len(sep))) + unit
	}
	exprs := map[string]string{
		"plus":        fill("a", "+"),
		"ternary":     fill("a?b", ":") + ":c",
		"optMap":      "a.?b" + strings.Repeat(".optMap(x,x)", 330),
		"optFlatMap":  "a.?b" + strings.Repeat(".optFlatMap(x,x)", 240),
		"sortBy":      "a" + strings.Repeat(".sortBy(x,x)", 330),
		"map":         "a" + strings.Repeat(".map(x,x)", 440),
		"filterTyped": "[1]" + strings.Repeat(".filter(x,true)", 260),
		"groupBy":     "a" + strings.Repeat(".groupBy(x,x)", 300),
		"tme":         "a" + strings.Repeat(".transformMapEntry(k,v,{k:v})", 130),
		"tmeTyped":    "{1:1}" + strings.Repeat(".transformMapEntry(k,v,{k:v})", 130),
		"list":        "[" + fill("a", ",") + "]",
		"deepSame":    chain("[$]", "["+strings.TrimSuffix(strings.Repeat("$,", 700), ",")+"]", 20),
		"deepMap":     chain("{1:$}", "["+strings.TrimSuffix(strings.Repeat("$,", 700), ",")+"]", 20),
		"deepEq":      chain("[$]", strings.TrimSuffix(strings.Repeat("$==$&&", 380), "&&"), 20),
		"deepPlus":    chain("[$]", strings.TrimSuffix(strings.Repeat("$+", 700), "+"), 20),
		"deepOpt":     chain("optional.of($)", strings.TrimSuffix(strings.Repeat("$==$&&", 380), "&&"), 20),
		"deepIn":      chain("[$]", strings.TrimSuffix(strings.Repeat("$ in [$]&&", 230), "&&"), 20),
		"deepFlat":    chain("[$]", strings.TrimSuffix(strings.Repeat("$.flatten()==$&&", 170), "&&"), 20),
		"deepCond":    chain("[$]", strings.Repeat("true?$:", 450)+"$", 20),
		"mixed":       chain("[$,[]]", strings.Repeat("true?$:", 450)+"$", 20),
		"empty":       strings.TrimSuffix(strings.Repeat("[[[[]]]]==[[[[]]]]&&", 180), "&&"),
		"emptyBind":   "cel.bind(a,[],cel.bind(b,[a],cel.bind(c,[b],cel.bind(d,[c],cel.bind(e,[d]," + strings.TrimSuffix(strings.Repeat("e==[e]||", 450), "||") + ")))))",
		"emptyList":   "[" + fill("[]", ",") + "]",
		"emptyListN":  "[" + fill("[[[]]]", ",") + "]",
		"emptyMaps":   "[" + fill("{}", ",") + "]",
		"emptyMix":    "[" + fill("[],{}", ",") + "]",
		"emptyPlus":   fill("[]", "+"),
		"emptyMapIt":  strings.TrimSuffix(strings.Repeat("[].map(x,[])+", 300), "+"),
		"format":      fill("'%s'.format([a])", "+"),
		"max":         "math.greatest(" + fill("a", ",") + ")",
		"index":       "a" + strings.Repeat("[a]", 1300),
		"select":      "a" + strings.Repeat(".b", 2000),
		"nots":        strings.Repeat("!", 4000) + "a",
		"quantity":    fill("quantity(a)==a", "&&"),
	}
	for name, e := range exprs {
		best, msg := time.Hour, "ok"
		for range 2 {
			s := time.Now()
			p, err := env.Parse(e)
			if err == nil {
				_, err = program(env, e, PanelLimits(ListCostLimit))
			}
			_ = p
			best = min(best, time.Since(s))
			if err != nil {
				msg = err.Error()
				msg = strings.ReplaceAll(msg[:min(90, len(msg))], "\n", " ")
			}
			if best > 5*time.Second {
				break
			}
		}
		if best > 30*time.Millisecond {
			t.Logf("%-12s %5d chars %10v %s", name, len(e), best.Round(time.Millisecond), msg)
		}
	}
}

// The same without a template's limit of 4,096 characters: the expressions of
// descriptors and list columns, which a plugin ships too.
func TestReview2CompileTimeOfColumns(t *testing.T) {
	review2Only(t)
	for name, e := range map[string]string{
		"emptyMaps":  "[" + strings.TrimSuffix(strings.Repeat("{},", 9_990), ",") + "]",
		"emptyLists": "[" + strings.TrimSuffix(strings.Repeat("[],", 9_990), ",") + "]",
		"emptyListN": "[" + strings.TrimSuffix(strings.Repeat("[[[]]],", 3_300), ",") + "]",
		"max":        "math.greatest(" + strings.TrimSuffix(strings.Repeat("a,", 9_000), ",") + ")",
	} {
		s := time.Now()
		_, err := program(Default(), e, CellLimits(CellCostLimit))
		msg := "ok"
		if err != nil {
			msg = err.Error()[:min(90, len(err.Error()))]
		}
		t.Logf("%-12s %6d chars %v %s", name, len(e), time.Since(s).Round(time.Millisecond), msg)
	}
}
