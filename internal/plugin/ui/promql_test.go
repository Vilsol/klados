package ui

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func TestPromQL_WhereAValueMayStand(t *testing.T) {
	for query, want := range map[string][]place{
		`up`:                                {},
		`up{pod="${x}"}`:                    {labelPlace},
		`up{pod!="a${x}-${y}"}`:             {labelPlace, labelPlace},
		`up{ pod = "${x}", ns=~"${x}-.*" }`: {labelPlace, regexPlace},
		`up{pod!~"(${x}|y\\.${x})+"}`:       {regexPlace, regexPlace},
		`rate(up[${x}])`:                    {durationPlace},
		`rate(up[${x}:${y}])`:               {durationPlace, durationPlace},
		`rate(up[ 5m : ${y} ])`:             {durationPlace},
		`up offset ${x}`:                    {durationPlace},
		`up OFFSET -${x} > 1`:               {durationPlace},
		`up > ${x}`:                         {numberPlace},
		`up>${x}`:                           {numberPlace},
		`topk(${x}, up) * ${y} / 2`:         {numberPlace, numberPlace},
		`up @ ${x}`:                         {numberPlace},
		"up # {pod=\"\n > ${x}":             {numberPlace},
		`up{a="}\"",b="${x}"}`:              {labelPlace},
		`up{a='"',b="${x}"}`:                {labelPlace},
		"up{a=`\\`,b=\"${x}\"}":             {labelPlace},
	} {
		segs, _, err := splitText(query)
		testza.AssertNoError(t, err)
		places, bad, why, _ := promQLPlaces(segs)
		testza.AssertEqual(t, -1, bad, query+": "+why)
		testza.AssertEqual(t, fmt.Sprint(want), fmt.Sprint(places), query)
	}
}

func TestPromQL_WhereNoValueMayStand(t *testing.T) {
	for query, why := range map[string]string{
		`${x}{pod="a"}`:                  "not a name",
		`rate(${x}[5m])`:                 "not a name",
		`${x}(up)`:                       "not a name",
		`up${x}`:                         "goes on a word",
		`job:up:${x}`:                    "goes on a word",
		`${x}up`:                         "not a name",
		`${x}:up`:                        "not a name",
		`up > ${x}${y}`:                  "goes on a word",
		`up > 1${x}`:                     "goes on a word",
		`up > ${x}.5`:                    "not a name",
		`sum(up) ${x} up`:                "an operator is expected",
		`up{pod='${x}'}`:                 "not in double quotes",
		"up{pod=`${x}`}":                 "not in double quotes",
		`up{pod=${x}}`:                   "only in a label's value",
		`up{${x}="a"}`:                   "only in a label's value",
		`{"${x}"}`:                       "only in a label's value",
		`{"${x}"="a"}`:                   "only in a label's value",
		`label_replace(up, "a", "${x}")`: "only in a label's value",
		`up{pod="\${x}"}`:                `behind a \`,
		`up # ${x}`:                      "in a comment",
		`up[5${x}]`:                      "goes on a word",
		`up[${x}m]`:                      "not a name",
		`up[5m * ${x}]`:                  "whole duration",
		`up{pod=~"[${x}]"}`:              "regular expression",
		`up{pod=~"\\${x}"}`:              "regular expression",
		`up{pod=~"\\Q${x}\\E"}`:          "regular expression",
		`up{pod=~"a{${x}}"}`:             "", // a{(?:3)} are those letters
		`up{pod=~"(?${x})"}`:             "regular expression",
		`up{pod=~"(${x}"}`:               "regular expression",
	} {
		segs, _, err := splitText(query)
		testza.AssertNoError(t, err)
		_, bad, got, fix := promQLPlaces(segs)
		if why == "" {
			testza.AssertEqual(t, -1, bad, query+": "+got)
			continue
		}
		testza.AssertTrue(t, bad >= 0, query)
		testza.AssertTrue(t, bad < 0 || segs[bad].isExpr, query)
		testza.AssertContains(t, got, why, query)
		testza.AssertNotEqual(t, "", fix, query)
	}
}

func TestPromQL_ValuesAreWrittenForTheirPlace(t *testing.T) {
	for _, c := range []struct {
		place place
		value any
		want  string // "" is refused
	}{
		{labelPlace, `a"} or up{x="\`, `a\"} or up{x=\"\\`},
		{labelPlace, "a\nb", `a\nb`},
		{labelPlace, int64(8080), "8080"},
		{labelPlace, true, "true"},
		{labelPlace, nil, ""},
		{labelPlace, []any{"a"}, ""},
		{regexPlace, `web.1`, `(?:web\\.1)`},
		{regexPlace, `.*|"`, `(?:\\.\\*\\|\")`},
		{regexPlace, []any{"a", "b.c", int64(7)}, `(?:a|b\\.c|7)`},
		{regexPlace, []any{`a|.*`, `")} or up{x=~"`, `)|(?:`}, `(?:a\\|\\.\\*|\"\\)\\} or up\\{x=~\"|\\)\\|\\(\\?:)`},
		{regexPlace, []any{}, `(?:[^\\x00-\\x{10FFFF}])`},
		{regexPlace, []any{"a", nil}, ""},
		{regexPlace, []any{[]any{"a"}}, ""},
		{regexPlace, make([]any, MaxCompared+1), ""},
		{durationPlace, "5m", "5m"},
		{durationPlace, "1h30m", "1h30m"},
		{durationPlace, "1.5h", "5400000ms"},
		{durationPlace, 90 * time.Second, "90000ms"},
		{durationPlace, "5m] or up[5m", ""},
		{durationPlace, "0s", ""},
		{durationPlace, "-5m", ""},
		{durationPlace, "5", ""},
		{durationPlace, int64(5), ""},
		{numberPlace, int64(-5), "(-5)"},
		{numberPlace, 0.25, "0.25"},
		{numberPlace, "5", ""},
		{numberPlace, true, ""},
	} {
		got, err := c.place.write(c.value)
		testza.AssertEqual(t, c.want, got, fmt.Sprint(c.value))
		testza.AssertEqual(t, c.want == "", err != nil, fmt.Sprint(c.value))
	}
}

// promQLShape reads a query as Prometheus's lexer does, far enough to show what
// changed: the text of quoted labels and what stands outside of them.
func promQLShape(q string) (shape string, labels []string, ok bool) {
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		if q[i] != '"' {
			b.WriteByte(q[i])
			continue
		}
		end := i + 1
		for ; end < len(q) && q[end] != '"'; end++ {
			if q[end] == '\\' {
				end++
			}
		}
		if end >= len(q) {
			return "", nil, false
		}
		s, err := strconv.Unquote(q[i : end+1])
		if err != nil {
			return "", nil, false
		}
		labels, i = append(labels, s), end
		b.WriteString("S")
	}
	return b.String(), labels, true
}

func TestPromQL_NoTextsMatchNothing(t *testing.T) {
	written, err := regexPlace.write([]any{})
	testza.AssertNoError(t, err)
	_, labels, _ := promQLShape(`up{a=~"` + written + `"}`)
	none := regexp.MustCompile("^(?s:" + labels[0] + ")$")
	for _, text := range []string{"", "a", "\n", "\ufffd", "é"} {
		testza.AssertFalse(t, none.MatchString(text), text)
	}
}

func FuzzPromQLValue(f *testing.F) {
	for _, s := range []string{"web-1", `"} or up{a="`, `\`, "\n", `.*`, `\E.*`, "5m", "5m] offset 1d", "\xff", "é\u2028"} {
		f.Add(s, int64(5), 0.5)
	}
	f.Fuzz(func(t *testing.T, s string, n int64, x float64) {
		label, err := labelPlace.write(s)
		testza.AssertNoError(t, err)
		shape, labels, ok := promQLShape(`up{a="` + label + `",b="c"}`)
		testza.AssertTrue(t, ok, label)
		testza.AssertEqual(t, `up{a=S,b=S}`, shape)
		clean := strings.ToValidUTF8(s, "\ufffd")
		testza.AssertEqual(t, []string{clean, "c"}, labels)

		re, err := regexPlace.write(s)
		testza.AssertNoError(t, err)
		shape, labels, ok = promQLShape(`up{a=~"x` + re + `*",b="c"}`)
		testza.AssertTrue(t, ok, re)
		testza.AssertEqual(t, `up{a=~S,b=S}`, shape)
		compiled, err := regexp.Compile("^(?s:" + labels[0] + ")$")
		testza.AssertNoError(t, err)
		testza.AssertTrue(t, compiled.MatchString("x"+clean+clean), labels[0])
		testza.AssertEqual(t, 0, compiled.NumSubexp())

		// Of a list each text is matched as it is, and nothing else.
		re, err = regexPlace.write([]any{s, "other"})
		testza.AssertNoError(t, err)
		shape, labels, ok = promQLShape(`up{a=~"` + re + `",b="c"}`)
		testza.AssertTrue(t, ok, re)
		testza.AssertEqual(t, `up{a=~S,b=S}`, shape)
		compiled, err = regexp.Compile("^(?s:" + labels[0] + ")$")
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, 0, compiled.NumSubexp())
		for _, text := range []string{clean, "other", clean + "|other", "othe", clean + "x", ""} {
			testza.AssertEqual(t, text == clean || text == "other", compiled.MatchString(text), text)
		}

		if d, err := durationPlace.write(s); err == nil {
			testza.AssertTrue(t, promDuration.MatchString(d) && d != "", d)
		}
		for _, v := range []any{n, x} {
			if out, err := numberPlace.write(v); err == nil {
				f, err := strconv.ParseFloat(strings.Trim(out, "()"), 64)
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, out[0] == '(', f < 0 || out == "(-0)")
			}
		}
	})
}

// A template that is accepted has every value where it cannot leave: whatever is
// put in, the literal parts mean the same.
func FuzzPromQLTemplate(f *testing.F) {
	for _, s := range []string{
		`up{pod="${x}"}`, `up{pod=~"${x}-.*",a='${x}'}`, `rate(up[${x}])`, `up offset ${x}`, `topk(${x}, up)`, `up # "${x}`, `{"${x}"}`,
		`up{pod=~"[${x}]"}`, `up{pod=~"\\Q${x}"}`, "up{a=`\"`,b=\"${x}\"}", `up{a="\${x}"}`, `$${ ${x}${x}`,
	} {
		f.Add(s, `a"b`)
	}
	f.Fuzz(func(t *testing.T, template, value string) {
		segs, _, err := splitText(template)
		if err != nil {
			return
		}
		places, bad, _, _ := promQLPlaces(segs)
		if bad >= 0 {
			testza.AssertTrue(t, segs[bad].isExpr)
			return
		}
		write := func(label string, n int64, d string) string {
			var b strings.Builder
			i := 0
			for _, seg := range segs {
				if !seg.isExpr {
					b.WriteString(seg.literal)
					continue
				}
				v := map[place]any{labelPlace: label, regexPlace: label, durationPlace: d, numberPlace: n}[places[i]]
				out, err := places[i].write(v)
				testza.AssertNoError(t, err)
				b.WriteString(out)
				i++
			}
			return b.String()
		}
		if len(places) == 0 {
			return
		}
		a, okA := lexed(write("a", 1, "1m"))
		b, okB := lexed(write(value, 7, "7h"))
		testza.AssertEqual(t, okA, okB)
		testza.AssertEqual(t, a, b, template)
	})
}

// lexed are the tokens of a query by their kind: Prometheus's lexer, but for the
// names of functions and units.
func lexed(q string) (tokens string, ok bool) {
	var out []string
	for i := 0; i < len(q); {
		c := q[i]
		start := i
		switch {
		case c == '#':
			for i < len(q) && q[i] != '\n' && q[i] != '\r' {
				i++
			}
			continue
		case c == '"' || c == '\'' || c == '`':
			for i++; ; i++ {
				if i >= len(q) {
					return "", false
				}
				if q[i] == '\\' && c != '`' {
					i++
				} else if q[i] == c {
					break
				}
			}
			i++
			kind := "string"
			if n := len(out); n > 0 && (out[n-1] == "=~" || out[n-1] == "!~") {
				if s, err := strconv.Unquote(q[start:i]); err == nil {
					if re, err := syntax.Parse(s, syntax.Perl); err == nil {
						kind = fmt.Sprint("regex", re.MaxCap())
					}
				}
			}
			out = append(out, kind)
			continue
		case c >= '0' && c <= '9':
			for i < len(q) && (q[i] >= '0' && q[i] <= '9' || q[i] >= 'a' && q[i] <= 'z') {
				i++
			}
			out = append(out, "number")
			continue
		case (c == '=' || c == '!') && i+1 < len(q) && (q[i+1] == '~' || q[i+1] == '='):
			i++
		}
		i++
		out = append(out, q[start:i])
	}
	return strings.Join(out, " "), true
}
