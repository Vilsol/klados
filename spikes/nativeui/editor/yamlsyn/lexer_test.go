package yamlsyn

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

var update = flag.Bool("update", false, "rewrite golden files")

// render shows each line followed by its tokens as kind:"text".
func render(src string) string {
	var b strings.Builder
	var st State
	var toks []Token
	for _, line := range strings.Split(src, "\n") {
		toks, st = Lex(line, st, toks[:0])
		fmt.Fprintf(&b, "%s\n", line)
		for _, t := range toks {
			fmt.Fprintf(&b, "  %s:%q", t.Kind, line[t.Start:t.End])
		}
		if st != 0 {
			fmt.Fprintf(&b, "  [state %s]", describe(st))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func describe(s State) string {
	switch s.mode() {
	case modeBlock:
		return fmt.Sprintf("block>%d", s.blockParent())
	case modeQuoted:
		return fmt.Sprintf("quoted %c depth %d", s.quote(), s.depth())
	}
	return fmt.Sprintf("flow depth %d", s.depth())
}

func TestLexGolden(t *testing.T) {
	files, _ := filepath.Glob("../testdata/*.yaml")
	if len(files) < 7 {
		t.Fatal("test data missing")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		got := render(string(src))
		golden := filepath.Join("testdata", strings.TrimSuffix(filepath.Base(f), ".yaml")+".tokens")
		if *update {
			_ = os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if got != string(want) {
			t.Errorf("%s: tokens differ from %s (run with -update and review the diff)", f, golden)
		}
	}
}

func kinds(line string) string {
	toks, _ := Lex(line, 0, nil)
	var parts []string
	for _, t := range toks {
		parts = append(parts, t.Kind.String()+"="+line[t.Start:t.End])
	}
	return strings.Join(parts, " ")
}

func TestLexLines(t *testing.T) {
	cases := map[string]string{
		"key: value":                   "key=key punct=: plain=value",
		"- name: app":                  "punct=- key=name punct=: plain=app",
		"  replicas: 3":                "key=replicas punct=: number=3",
		"x: -1.5e3":                    "key=x punct=: number=-1.5e3",
		"x: 0x1F":                      "key=x punct=: number=0x1F",
		"x: yes":                       "key=x punct=: bool=yes",
		"x: ~":                         "key=x punct=: null=~",
		"image: nginx:1.25":            "key=image punct=: plain=nginx:1.25",
		"url: http://a/b#frag":         "key=url punct=: plain=http://a/b#frag",
		"a: b # note":                  "key=a punct=: plain=b comment=# note",
		`"quoted key": 'it''s'`:        `key="quoted key" punct=: string='it''s'`,
		`x: "a \" b"`:                  `key=x punct=: string="a \" b"`,
		"x: {a: 1, b: [c, d]}":         "key=x punct=: punct={ key=a punct=: number=1 punct=, key=b punct=: punct=[ plain=c punct=, plain=d punct=] punct=}",
		"x: &a !!str *b":               "key=x punct=: anchor=&a tag=!!str alias=*b",
		"--- !!map":                    "doc=--- tag=!!map",
		"%YAML 1.2":                    "directive=%YAML 1.2",
		"x: |+2 # keep":                "key=x punct=: punct=|+2 comment=# keep",
		"x: a|b":                       "key=x punct=: plain=a|b",
		"- - nested":                   "punct=- punct=- plain=nested",
		"? complex":                    "punct=? plain=complex",
		"x: 日本語 👋🏽 ünï":                "key=x punct=: plain=日本語 👋🏽 ünï",
		"ports: [8080, \"9090\"]":      `key=ports punct=: punct=[ number=8080 punct=, string="9090" punct=]`,
		"msg: value with: colon-space": "key=msg punct=: key=value with punct=: plain=colon-space",
	}
	for in, want := range cases {
		if got := kinds(in); got != want {
			t.Errorf("%q:\n got  %s\n want %s", in, got, want)
		}
	}
}

func TestLexStates(t *testing.T) {
	src := "a: |\n  one\n\n  two\nb: [1,\n  2]\nc: \"x\n  y\"\nd: 1"
	var st State
	var got []string
	for _, line := range strings.Split(src, "\n") {
		_, st = Lex(line, st, nil)
		got = append(got, describe(st))
	}
	want := []string{"block>0", "block>0", "block>0", "block>0", "flow depth 1", "flow depth 0", "quoted \" depth 0", "flow depth 0", "flow depth 0"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("states:\n got  %v\n want %v", got, want)
	}
}

// fullStates lexes everything from scratch.
func fullStates(r text.Rope) []State {
	out := make([]State, r.Lines())
	var st State
	for l := 0; l < r.Lines()-1; l++ {
		_, st = Lex(r.Line(l), st, nil)
		out[l+1] = st
	}
	return out
}

// After any sequence of edits, the incremental states equal a full re-lex.
func TestHighlighterIncremental(t *testing.T) {
	inserts := []string{"x", "\"", "'", "|\n", "key: |\n  body\n", "[", "]", "\n", "  ", "- ", "# c", "日本", "{a: 1,\n", "---\n"}
	for seed := range uint64(40) {
		rng := rand.New(rand.NewPCG(seed, 5))
		src := sample.Pods(6000)
		r := text.New(src)
		h := NewHighlighter(r)
		for i := range 300 {
			off := rng.IntN(r.Len() + 1)
			for off < r.Len() && !utf8.RuneStart(r.ByteAt(off)) {
				off++
			}
			end := off
			if rng.IntN(3) == 0 {
				end = min(r.Len(), off+rng.IntN(40))
				for end < r.Len() && !utf8.RuneStart(r.ByteAt(end)) {
					end++
				}
			}
			ins := inserts[rng.IntN(len(inserts))]
			nr := r.Replace(off, end, ins)
			h.Edit(r, nr, off, end, off+len(ins))
			r = nr
			// Sometimes verify only part of it, as a frame does.
			if rng.IntN(4) == 0 {
				h.Ensure(rng.IntN(r.Lines()), 0)
				continue
			}
			if i%5 != 0 {
				continue
			}
			h.Ensure(r.Lines()-1, 0)
			want := fullStates(r)
			for l, st := range want {
				if got, ok := h.StateAt(l); !ok || got != st {
					t.Fatalf("seed %d edit %d: line %d state %v (exact %v), want %v", seed, i, l, got, ok, st)
				}
			}
		}
	}
}

func TestHighlighterBudget(t *testing.T) {
	r := text.New(sample.Pods(2 << 20))
	h := NewHighlighter(r)
	done := h.Ensure(r.Lines()-1, time.Microsecond)
	if done || h.Frontier() >= r.Lines() {
		t.Fatal("a tiny budget should stop early")
	}
	for !h.Ensure(r.Lines()-1, time.Millisecond) {
	}
	if h.Frontier() != r.Lines() {
		t.Fatalf("frontier %d of %d", h.Frontier(), r.Lines())
	}
	// Typing a character inside a line re-lexes about one line.
	off := r.LineStart(r.Lines()/2) + 4
	nr := r.Insert(off, "x")
	h.Edit(r, nr, off, off, off+1)
	h.Ensure(nr.Lines()-1, 0)
	if h.LastLines > 3 {
		t.Fatalf("an in-line edit re-lexed %d lines", h.LastLines)
	}
}
