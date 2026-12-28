package yamledit

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

func wrongIn(text string) (out []string) {
	_, wrong := Check(text)
	for _, e := range wrong {
		out = append(out, fmt.Sprint(e.Line, " ", e.Text))
	}
	return out
}

// Each error that is there by itself, and none that another one makes.
func TestCheck_EveryError(t *testing.T) {
	const values, sign, end = "mapping values are not allowed in this context", "could not find expected ':'", "found unexpected end of stream"
	for text, want := range map[string][]string{
		"":                                nil,
		"a: 1\n---\nb: 2\n":               nil,
		"a: b: c\nd: e: f\n":              {"1 " + values, "2 " + values},
		"a: \"x\nb: 1\nc: d: e\nf: 'g'\n": {"1 " + end, "3 " + values},
		// Fields, items and all that is in them.
		"spec:\n  a: b: c\n  list:\n  - name: x: y\n    image: z\n  - name: ok\n  - other: [1, 2\nstatus: @x\n": {
			"2 " + values, "4 " + values, "7 did not find expected ',' or ']'", "8 found character that cannot start any token"},
		"a:\n- b\n- - c: d: e\n  - f\n-   g: 1\n  h: 2\ni: 1\n": {"3 " + values, "6 did not find expected '-' indicator"},
		// Of a second document, and one that is no object.
		"a: b: c\n---\nd: 1\n---\ne: f: g\n--- \n- 1\n": {"1 " + values, "5 " + values, "7 this is not an object"},
		// A word, two lines of them, and what is below.
		"spec\n  a: 1\nb: 2\nsome\nmore\nc: d: e\n": {"1 " + sign, "4 " + sign, "6 " + values},
		// Indentation.
		"a:\n    b: 1\n  c: 2\nd: e: f\n": {"3 did not find expected key", "4 " + values},
		"a: 1\n  b: 2\nc: d: e\n":         {"2 " + values, "3 " + values},
		"a:\n  b: 1\n\tc: 2\n  d: e: f\n": {"3 found a tab character that violates indentation", "4 " + values},
		"a:\n\tb: 1\n\tc: 2\nd: e: f\n":   {"2 found character that cannot start any token", "4 " + values},
		// What goes on in lines that look like others is no error.
		"a: \"x\ny: z: \"\nb: [\n1, {c: d}\n]\ne: f: g\n":                {"6 " + values},
		"a: |\n  b: c: d\n    'x\n  # y\n\n  - z\nb: >-\n  @\nc: d: e\n": {"9 " + values},
		"{\n\"a\": 1,\n\"b\": \"2\" 3,\n\"c\": 4\n}\n":                   {"3 did not find expected ',' or '}'"},
		"- a: |\n    x: y: z\n  b: c: d\n":                               {"3 " + values},
		// Anchors.
		"a: &x 1\nb: *x\nc: d: e\nf: *y\ng: [*y, *x]\n": {"3 " + values, "4 unknown anchor 'y' referenced", "5 unknown anchor 'y' referenced"},
		"a: *x\nb: &x 1\nc: \"*x\"\n":                   {"1 unknown anchor 'x' referenced"},
		// Not of the syntax.
		"a: 1\nb: 2\na: 3\nc:\n  d: 1\n  d: 2\n": {`3 mapping key "a" already defined at line 1`, `6 mapping key "d" already defined at line 5`},
		"a: 1\na: 2\nb: c: d\n":                  {`2 mapping key "a" already defined at line 1`, "3 " + values},
		// Read as one.
		"%YAML 1.1\n---\na: b: c\nd: e: f\n": {"3 " + values},
		"? a: b: c\n: d\ne: f: g\n":          {"1 " + values},
	} {
		testza.AssertEqual(t, want, wrongIn(text), "%s", text)
	}
}

func TestCheck_WhatIsLeft(t *testing.T) {
	docs, _ := Check("kind: A\nspec:\n  a: b: c\n  d: 1\n---\nkind: B\n---\nkind: C\nkind: D\n---\nkind: &a [*a]\n---\nkind: [\n")
	testza.AssertLen(t, docs, 3) // not the one that has itself in it
	testza.AssertEqual(t, map[string]any{"kind": "A", "spec": map[string]any{"d": int64(1)}}, docs[0].Object)
	testza.AssertTrue(t, docs[0].Partial)
	testza.AssertFalse(t, docs[1].Partial)
	testza.AssertEqual(t, 6, docs[1].Line)
	testza.AssertEqual(t, 6, docs[1].LineOf("kind"))
	testza.AssertTrue(t, docs[2].Partial && docs[2].Object["kind"] == "C")
	docs, _ = Check("a:\n- b: c: d\n  e: 1\n- @x\n- f: [\n")
	testza.AssertEqual(t, map[string]any{"a": []any{map[string]any{"e": int64(1)}, nil}}, docs[0].Object)
}

func samples(t testing.TB) (out []string) {
	files, err := filepath.Glob(filepath.Join("..", "editor", "testdata", "*.yaml"))
	testza.AssertNoError(t, err)
	for _, f := range files {
		data, err := os.ReadFile(f)
		testza.AssertNoError(t, err)
		if _, wrong := Check(string(data)); len(wrong) == 0 {
			out = append(out, string(data))
		}
	}
	return out
}

// Errors put into real objects are found where they were put, all of them and
// nothing else.
func TestCheck_FindsWhatIsPutIn(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	breaks := []func(line string) string{
		func(l string) string { return l + ": x: y" },
		func(l string) string { k, _, _ := strings.Cut(l, ":"); return k + `: "x` },
		func(l string) string { k, _, _ := strings.Cut(l, ":"); return k + ": @x" },
		func(l string) string { k, _, _ := strings.Cut(l, ":"); return k + ": [a, b" },
	}
	all := samples(t)
	testza.AssertTrue(t, len(all) >= 5)
	tried := 0
	for range 1000 {
		lines := strings.Split(all[rnd.IntN(len(all))], "\n")
		var at []int
		inText := make([]bool, len(lines)+1)
		var state yamlsyn.State
		for i, line := range lines {
			_, state = yamlsyn.Lex(line, state, nil)
			inText[i+1] = state != 0
		}
		for range 1 + rnd.IntN(4) {
			i := rnd.IntN(len(lines))
			// A field with a value in its line, and no line of a text.
			if k, v, is := strings.Cut(strings.TrimLeft(lines[i], " -"), ": "); !is || inText[i] || inText[i+1] || strings.ContainsAny(k+v, "\"'|>[]{}#&* ") || slices.Contains(at, i+1) {
				continue
			}
			lines[i] = breaks[rnd.IntN(len(breaks))](lines[i])
			at = append(at, i+1)
		}
		text := strings.Join(lines, "\n")
		if len(at) == 0 || strings.Count(text, "[a, b")+strings.Count(text, `: "x`) > 1 {
			continue // two of these are one string, or list
		}
		tried++
		slices.Sort(at)
		var found []int
		_, wrong := Check(text)
		for _, e := range wrong {
			found = append(found, e.Line)
		}
		if !slices.Equal(at, found) {
			t.Fatalf("in lines %v, found %v in\n%s", at, wrong, text)
		}
	}
	testza.AssertTrue(t, tried > 300, "%d", tried)
}

func hostile(size int) map[string]string {
	fill := func(s string) string { return strings.Repeat(s, size/len(s)) }
	var deep strings.Builder
	for i := 0; deep.Len() < size; i++ {
		deep.WriteString(strings.Repeat(" ", i) + "a:\n")
	}
	var keys strings.Builder
	for i := 0; keys.Len() < size; i++ {
		fmt.Fprintf(&keys, "a%d: 1\n", i)
	}
	return map[string]string{
		"open lists":   fill("a: [\n"),
		"open strings": fill("a: \"x\"\"\n"),
		"open braces":  fill("{"),
		"dashes":       fill("- ") + "a: b: c",
		"deep":         deep.String() + "b: c: d: e",
		"errors":       fill("a: b: c\n"),
		"words":        fill("a\n"),
		"tabs":         fill("\ta: b\n"),
		"aliases":      fill("a: *b\n"),
		"other aliases": func() string {
			var b strings.Builder
			for i := 0; b.Len() < size; i++ {
				fmt.Fprintf(&b, "a: *b%d\n", i)
			}
			return b.String()
		}(),
		"a long name": "a: *" + fill("x") + "\nb: 1\n",
		"documents":   fill("---\na: b: c\n"),
		"empty ones":  fill("---\n"),
		"laughs": "a: &a [x,x,x,x,x,x,x,x,x]\n" + func() (s string) {
			for c := 'b'; c < 'k'; c++ {
				s += fmt.Sprintf("%c: &%c [%s]\n", c, c, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*%c,", c-1), 9), ","))
			}
			return s
		}() + "z: y: x\n",
		"one line":       "a: " + fill("b: "),
		"a value":        "b: |\n  " + fill("x") + "\na: b: c\n",
		"dedents":        strings.Repeat(" ", 5000) + "a: 1\n" + fill("  b: 1\n c: 2\n"),
		"no text at all": fill("\x00"),
		"fields":         keys.String() + "a1: 1\n",
	}
}

// Whatever the text is, it takes some times as long as reading it, and says at
// least that something is wrong. Four times the text would take 16 times as long if
// that grew with its square, on whatever machine.
func TestCheck_Hostile(t *testing.T) {
	quarter := hostile(64 << 10)
	for name, text := range hostile(256 << 10) {
		var wrong []Error
		most := 10*testenv.CPU(t, func() { Check(quarter[name]) }) + time.Second
		took := testenv.CPU(t, func() { _, wrong = Check(text) })
		t.Logf("%-14s %4d errors in %v", name, len(wrong), took)
		testza.AssertTrue(t, len(wrong) <= mostErrors && (len(wrong) > 0 || name == "empty ones"), name)
		testza.AssertTrue(t, took < most, "%s took %v, more than %v", name, took, most)
	}
}

// FuzzCheck: what the YAML package reads has no error of the syntax, and all else
// has one, in one of its lines.
func FuzzCheck(f *testing.F) {
	for _, s := range samples(f) {
		f.Add(s)
	}
	for _, s := range hostile(200) {
		f.Add(s)
	}
	f.Add("a: *x\nb: [\n- \"c\n?\n%\n")
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 4<<10 {
			return
		}
		_, err := ParseAll(text)
		start := time.Now()
		docs, wrong := Check(text)
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("%q took %v", text, took)
		}
		for _, d := range docs {
			_, more := Items(d)
			wrong = append(wrong, more...)
		}
		if (err == nil) != (len(wrong) == 0) {
			t.Fatalf("%q: %v, but %v", text, err, wrong)
		}
		for _, e := range wrong {
			if e.Line < 0 || e.Line > strings.Count(text, "\n")+1 {
				t.Fatalf("%q: %v", text, wrong)
			}
		}
	})
}

func BenchmarkCheck(b *testing.B) {
	var text strings.Builder
	for i := 0; text.Len() < 20<<20; i++ {
		fmt.Fprintf(&text, "  - name: item-%d\n    value: \"some text %d\"\n    list: [a, b, c]\n    nested:\n      deep: true\n      count: %d\n", i, i, i)
	}
	for name, s := range map[string]string{"fine": "items:\n" + text.String(), "wrong": "items:\n" + text.String() + "a: b: c\n", "in the middle": "items:\n" + text.String() + "  - a: b: c\n" + text.String()[:0] + "x: 1\n"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				Check(s)
			}
		})
	}
}
