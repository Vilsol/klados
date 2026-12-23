package yamledit

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestFormat(t *testing.T) {
	for text, want := range map[string]string{
		"":                       "",
		"a: 1":                   "a: 1",
		"a:   1 \n\n\nb:\t2\n\n": "a: 1\n\n\nb: 2\n\n",
		// Levels, and items beside their field.
		"a:\n    b:\n          c: 1\n    d: 2\ne:\n- f: 1\n  g: 2\n-   h: 3\n    i:\n    - 1\n    -   2\n": "a:\n  b:\n    c: 1\n  d: 2\ne:\n  - f: 1\n    g: 2\n  - h: 3\n    i:\n      - 1\n      - 2\n",
		"  - a\n  -\n      b: 1\n  - - c\n    -  - d\n       - e\n":                                        "- a\n-\n  b: 1\n- - c\n  - - d\n    - e\n",
		// Comments stay with what they were level with.
		"# top\na:\n    # of b\n    b: 1   # beside\n    # still in a\n# of c\nc:\n- 1\n# of 2\n- 2 #x\n#end\n": "# top\na:\n  # of b\n  b: 1   # beside\n  # still in a\n# of c\nc:\n  - 1\n  # of 2\n  - 2 #x\n#end\n",
		// Texts, with all their spaces.
		"a:\n    b: |  # why\n          x  \n            y\n\n              \n          z\n     # no text\n    c: >-\n     one\n     two\n": "a:\n  b: |  # why\n    x  \n      y\n\n        \n    z\n   # no text\n  c: >-\n    one\n    two\n",
		"a:\n    b: |2\n         x\n      y\n    c: |+\n\n    d: 1\n":                                                                       "a:\n  b: |2\n       x\n    y\n  c: |+\n\n  d: 1\n",
		"- |\n x\n- a:   |-\n   y\n": "- |\n  x\n- a: |-\n    y\n",
		// Values over several lines.
		"a:\n    b: one\n      two\n\n        - three\n    c: \"x\n  y  \n\n      z\"\n    d: [1,   2,\n      3 # c\n    ]\n    e:\n        some\n        words\n": "a:\n  b: one\n    two\n\n      - three\n  c: \"x\n   y  \n\n    z\"\n  d: [1,   2,\n    3 # c\n  ]\n  e:\n    some\n    words\n",
		// What a value looks like stays.
		"a:\n    n: 12345678901234567890\n    o: 0644\n    f: 1.50\n    s: '1'\n    x: &x {b: 1}\n    y: *x\n    <<: *x\n    t: !!str 1\n    u: &u\n        v: 1\n": "a:\n  n: 12345678901234567890\n  o: 0644\n  f: 1.50\n  s: '1'\n  x: &x {b: 1}\n  y: *x\n  <<: *x\n  t: !!str 1\n  u: &u\n    v: 1\n",
		"%YAML 1.1\n---   # one\n  a: 1\n...\n---\nb:\n    - 1\r\n": "%YAML 1.1\n---   # one\na: 1\n...\n---\nb:\n  - 1\n",
		"{\n   \"a\": [\n  1\n],\n \"b\": 2\n}\n":                   "{\n   \"a\": [\n  1\n],\n \"b\": 2\n}\n",
	} {
		got, err := Format(text)
		testza.AssertNoError(t, err, text)
		testza.AssertEqual(t, want, got, text)
		again, err := Format(got)
		testza.AssertNoError(t, err, text)
		testza.AssertEqual(t, got, again, text)
	}
	_, err := Format("a: 1\nb: c: d\n")
	testza.AssertEqual(t, "line 2: mapping values are not allowed in this context", err.Error())
	_, err = Format("? a\n: b\n")
	testza.AssertEqual(t, errOdd, err)
}

// FuzzFormat: a text says the same after it, and has nothing else but spaces that is
// other than before.
func FuzzFormat(f *testing.F) {
	for _, s := range samples(f) {
		f.Add(s)
	}
	f.Add("a:\n    b: |2-\n         x\n\n      y\n    # c\n    c: \"x\n  y  \\\n\n      z\"\n    d: [1,   2,\n      3 # c\n    ]\n- e: >\n\n    some\n        words\n")
	dense := strings.NewReplacer(" ", "", "\t", "", "\r", "").Replace
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 4<<10 {
			return
		}
		now, err := Format(text)
		if err != nil {
			return
		}
		was, _ := rootsOf(strings.NewReader(text))
		is, err := rootsOf(strings.NewReader(now))
		if err != nil || len(was) != len(is) {
			t.Fatalf("%q became %q: %v", text, now, err)
		}
		for i := range was {
			if !sameNode(was[i], is[i]) {
				t.Fatalf("%q became %q", text, now)
			}
		}
		before, bad := ParseAll(text)
		after, bad2 := ParseAll(now)
		if (bad == nil) != (bad2 == nil) || !slices.EqualFunc(before, after, func(a, b Doc) bool { return reflect.DeepEqual(a.Object, b.Object) }) {
			t.Fatalf("%q became %q: %v, %v", text, now, bad, bad2)
		}
		if dense(text) != dense(now) || strings.Count(text, "\n") != strings.Count(now, "\n") {
			t.Fatalf("%q became %q", text, now)
		}
	})
}

// Real objects can be formatted, also after they were indented in another way.
func TestFormat_Objects(t *testing.T) {
	for _, text := range samples(t) {
		want, err := Format(text)
		testza.AssertNoError(t, err, text)
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			rest := strings.TrimLeft(line, " ")
			if item, is := strings.CutPrefix(rest, "- "); is {
				rest = "-   " + item
			}
			lines[i] = strings.Repeat(" ", 2*indentOf(line)) + rest
		}
		got, err := Format(strings.Join(lines, "\n"))
		testza.AssertNoError(t, err, strings.Join(lines, "\n"))
		if !strings.ContainsAny(text, "|>\"") {
			testza.AssertEqual(t, want, got)
		}
	}
}

func BenchmarkFormat(b *testing.B) {
	var text strings.Builder
	text.WriteString("items:\n")
	for text.Len() < 1<<20 {
		text.WriteString("- name: item\n  value: \"some text\"\n  list: [a, b, c]\n  nested:\n      deep: true # yes\n")
	}
	b.SetBytes(int64(text.Len()))
	for b.Loop() {
		if _, err := Format(text.String()); err != nil {
			b.Fatal(err)
		}
	}
}
