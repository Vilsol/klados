package diff

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
)

// apply rebuilds b from a and the edits.
func apply(a, b []string, es []Edit) []string {
	var out []string
	for _, e := range es {
		switch e.Op {
		case Equal:
			out = append(out, a[e.A0:e.A1]...)
		case Insert:
			out = append(out, b[e.B0:e.B1]...)
		}
	}
	return out
}

func cost(es []Edit) int {
	c := 0
	for _, e := range es {
		if e.Op != Equal {
			c += e.A1 - e.A0 + e.B1 - e.B0
		}
	}
	return c
}

func TestLinesRebuild(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	words := []string{"a", "b", "c", "d", "e"}
	for range 2000 {
		a := make([]string, rng.IntN(30))
		for i := range a {
			a[i] = words[rng.IntN(len(words))]
		}
		b := slices.Clone(a)
		for range rng.IntN(6) {
			i := rng.IntN(len(b) + 1)
			switch rng.IntN(3) {
			case 0:
				b = slices.Insert(b, i, words[rng.IntN(len(words))])
			case 1:
				if i < len(b) {
					b = slices.Delete(b, i, i+1)
				}
			default:
				if i < len(b) {
					b[i] = "x"
				}
			}
		}
		es := Lines(a, b)
		if got := apply(a, b, es); !slices.Equal(got, b) {
			t.Fatalf("rebuild failed:\na=%v\nb=%v\nedits=%+v\ngot=%v", a, b, es, got)
		}
		// Edits cover both sides contiguously.
		ai, bi := 0, 0
		for _, e := range es {
			if e.A0 != ai || e.B0 != bi {
				t.Fatalf("gap in edits: %+v", es)
			}
			ai, bi = e.A1, e.B1
		}
		if ai != len(a) || bi != len(b) {
			t.Fatal("edits do not reach the ends")
		}
	}
}

func TestLinesMinimal(t *testing.T) {
	a := strings.Split("a b c a b b a", " ")
	b := strings.Split("c b a b a c", " ")
	if c := cost(Lines(a, b)); c != 5 {
		t.Fatalf("Myers' example: cost %d, want 5", c)
	}
}

func TestCompareRows(t *testing.T) {
	old := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n  resourceVersion: \"41\"\nspec:\n  replicas: 3\n"
	new := "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\n  resourceVersion: \"42\"\n  labels:\n    a: b\nspec:\n  replicas: 3\n"
	r := Compare(old, new)
	var kinds []string
	for _, row := range r.Rows {
		kinds = append(kinds, [...]string{"=", "~", "-", "+"}[row.Kind])
	}
	if got := strings.Join(kinds, ""); got != "====~++==" {
		t.Fatalf("rows: %s", got)
	}
	ch := r.Rows[4]
	if old := r.A[ch.Left]; old[ch.LeftSpans[0].From:ch.LeftSpans[0].To] != "41" {
		t.Fatalf("intra-line: %+v", ch.LeftSpans)
	}
	if r.Added != 3 || r.Removed != 1 || len(r.Hunks) != 1 || r.Hunks[0] != 4 {
		t.Fatalf("counts: +%d -%d hunks %v", r.Added, r.Removed, r.Hunks)
	}
	if r := Compare("same\n", "same\n"); len(r.Hunks) != 0 || len(r.Rows) != 1 {
		t.Fatal("identical texts")
	}
}

func TestInline(t *testing.T) {
	as, bs := Inline("image: web:1.4.2 # ü", "image: web:1.5.0 # ü")
	if len(as) != 1 || len(bs) != 1 {
		t.Fatalf("spans: %+v %+v", as, bs)
	}
	if got := "image: web:1.5.0 # ü"[bs[0].From:bs[0].To]; got != "5.0" {
		t.Fatalf("changed part: %q", got)
	}
}

func TestTooDifferent(t *testing.T) {
	var a, b []string
	for i := range 3000 {
		a = append(a, "a"+strings.Repeat("x", i%7))
		b = append(b, "b"+strings.Repeat("y", i%5))
	}
	es := Lines(a, b)
	if !slices.Equal(apply(a, b, es), b) {
		t.Fatal("fallback must still rebuild")
	}
}

func BenchmarkCompare20MBFewChanges(b *testing.B) {
	old := sample.Pods(20 << 20)
	lines := strings.Split(old, "\n")
	for i := 1000; i < len(lines); i += len(lines) / 20 {
		lines[i] += " # changed"
	}
	new := strings.Join(lines, "\n")
	for b.Loop() {
		Compare(old, new)
	}
}
