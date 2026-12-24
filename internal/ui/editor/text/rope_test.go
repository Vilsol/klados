package text

import (
	"math/bits"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/editor/internal/sample"
)

func checkInvariants(t testing.TB, r Rope) {
	t.Helper()
	if r.root == nil {
		return
	}
	var walk func(n *node) (int, int)
	walk = func(n *node) (int, int) {
		if n.height == 0 {
			if len(n.leaf) > leafMax {
				t.Fatalf("leaf of %d bytes", len(n.leaf))
			}
			if n.bytes != len(n.leaf) || n.lines != strings.Count(n.leaf, "\n") {
				t.Fatalf("leaf summary wrong")
			}
			return n.bytes, n.lines
		}
		if len(n.kids) == 0 || len(n.kids) > branchMax {
			t.Fatalf("node with %d kids", len(n.kids))
		}
		b, l := 0, 0
		for _, k := range n.kids {
			if k.height != n.height-1 {
				t.Fatalf("kid height %d under %d", k.height, n.height)
			}
			kb, kl := walk(k)
			b += kb
			l += kl
		}
		if b != n.bytes || l != n.lines {
			t.Fatalf("node summary wrong")
		}
		return b, l
	}
	walk(r.root)
	// A B-tree with 2..16 kids per node over n/leafMin leaves: allow slack
	// for underfull seams, but not a degenerate list.
	leaves := r.Len()/leafMin + 1
	if limit := 2*bits.Len(uint(leaves)) + 4; r.Height() > limit {
		t.Fatalf("height %d for %d bytes (limit %d)", r.Height(), r.Len(), limit)
	}
}

func naiveLineStart(s string, line int) int {
	off := 0
	for range line {
		i := strings.IndexByte(s[off:], '\n')
		if i < 0 {
			return off
		}
		off += i + 1
	}
	return off
}

var pieces = []string{"a", "b", "key: value\n", "\n", "é", "日本", "👋🏽", "é", "\t", "- item\n  x: 1\n", strings.Repeat("long line ", 300), "\n\n\n"}

func randText(rng *rand.Rand) string {
	var b strings.Builder
	for range rng.IntN(4) + 1 {
		b.WriteString(pieces[rng.IntN(len(pieces))])
	}
	return b.String()
}

// runeOffset picks a random offset on a rune boundary.
func runeOffset(rng *rand.Rand, s string) int {
	if len(s) == 0 {
		return 0
	}
	i := rng.IntN(len(s) + 1)
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

func compare(t *testing.T, rng *rand.Rand, r Rope, model string) {
	t.Helper()
	if r.Len() != len(model) {
		t.Fatalf("Len %d, want %d", r.Len(), len(model))
	}
	if got := r.String(); got != model {
		t.Fatalf("text differs")
	}
	lines := strings.Count(model, "\n") + 1
	if r.Lines() != lines {
		t.Fatalf("Lines %d, want %d", r.Lines(), lines)
	}
	for range 20 {
		l := rng.IntN(lines)
		if got, want := r.LineStart(l), naiveLineStart(model, l); got != want {
			t.Fatalf("LineStart(%d) = %d, want %d", l, got, want)
		}
		off := rng.IntN(len(model) + 1)
		if got, want := r.LineOf(off), strings.Count(model[:off], "\n"); got != want {
			t.Fatalf("LineOf(%d) = %d, want %d", off, got, want)
		}
		a := rng.IntN(len(model) + 1)
		b := a + rng.IntN(len(model)-a+1)
		if r.Slice(a, b) != model[a:b] {
			t.Fatalf("Slice(%d,%d) differs", a, b)
		}
	}
	checkInvariants(t, r)
}

func TestRopeRandomEdits(t *testing.T) {
	for seed := range uint64(8) {
		rng := rand.New(rand.NewPCG(seed, 99))
		model := sample.Pods(30_000 * int(seed))
		r := New(model)
		compare(t, rng, r, model)
		old, oldModel := r, model
		for i := range 3000 {
			a := runeOffset(rng, model)
			switch rng.IntN(3) {
			case 0:
				s := randText(rng)
				r, model = r.Insert(a, s), model[:a]+s+model[a:]
			case 1:
				b := min(len(model), a+rng.IntN(5000))
				for b < len(model) && !utf8.RuneStart(model[b]) {
					b++
				}
				r, model = r.Delete(a, b), model[:a]+model[b:]
			default:
				b := min(len(model), a+rng.IntN(50))
				for b < len(model) && !utf8.RuneStart(model[b]) {
					b++
				}
				s := randText(rng)
				r, model = r.Replace(a, b, s), model[:a]+s+model[b:]
			}
			if i%97 == 0 {
				compare(t, rng, r, model)
			}
		}
		compare(t, rng, r, model)
		// The first version is untouched: ropes are persistent.
		if old.String() != oldModel {
			t.Fatal("an edit changed an earlier version")
		}
	}
}

func TestRopeEdges(t *testing.T) {
	var r Rope
	if r.Len() != 0 || r.Lines() != 1 || r.LineStart(3) != 0 || r.LineOf(5) != 0 || r.Line(0) != "" {
		t.Fatal("empty rope")
	}
	r = r.Insert(0, "a\nb\n")
	if r.Lines() != 3 || r.Line(1) != "b" || r.Line(2) != "" || r.LineEnd(2) != 4 || r.LineOf(4) != 2 {
		t.Fatalf("small rope: %q", r.String())
	}
	if l, c := r.Pos(3); l != 1 || c != 1 {
		t.Fatalf("Pos(3) = %d,%d", l, c)
	}
	if r.Offset(1, 99) != 3 || r.Offset(-1, 0) != 0 || r.Offset(99, 0) != 4 {
		t.Fatal("Offset clamps")
	}
	if !r.Same(r) || r.Same(r.Insert(0, "x")) {
		t.Fatal("Same")
	}
	if r.Replace(1, 1, "") != r {
		t.Fatal("no-op replace should return the same version")
	}
	if r.Delete(0, r.Len()).Len() != 0 {
		t.Fatal("delete all")
	}
}

// A rope never splits a UTF-8 sequence between leaves when edits stay on
// rune boundaries, so chunk consumers may decode chunk by chunk.
func TestRopeLeavesOnRuneBoundaries(t *testing.T) {
	s := strings.Repeat("日本語👋🏽é", 3000)
	r := New(s)
	for i := 0; i < 500; i++ {
		off := (i * 7919) % len(s)
		for !utf8.RuneStart(s[off]) {
			off++
		}
		r = r.Insert(off, "ü")
		s = s[:off] + "ü" + s[off:]
	}
	r.Chunks(0, r.Len(), func(c string) bool {
		if !utf8.ValidString(c) {
			t.Fatal("chunk splits a rune")
		}
		return true
	})
}

func FuzzRope(f *testing.F) {
	f.Add([]byte("hello\nworld"), []byte{1, 2, 3, 4, 5})
	f.Add([]byte(""), []byte{0, 0, 0})
	f.Add([]byte("日本\n👋🏽\n\n"), []byte{9, 200, 3, 77})
	f.Fuzz(func(t *testing.T, initial, ops []byte) {
		model := strings.ToValidUTF8(string(initial), "?")
		r := New(model)
		for i := 0; i+2 < len(ops); i += 3 {
			a := runeAt(model, int(ops[i])*len(model)/256)
			b := runeAt(model, a+int(ops[i+1])%64)
			s := pieces[int(ops[i+2])%len(pieces)]
			if ops[i+2]&0x80 != 0 {
				s = ""
			}
			r, model = r.Replace(a, b, s), model[:a]+s+model[b:]
		}
		if r.String() != model || r.Lines() != strings.Count(model, "\n")+1 {
			t.Fatal("rope differs from model")
		}
		for l := range r.Lines() {
			if r.LineStart(l) != naiveLineStart(model, l) {
				t.Fatalf("LineStart(%d)", l)
			}
		}
		checkInvariants(t, r)
	})
}

func runeAt(s string, i int) int {
	i = max(0, min(i, len(s)))
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

func TestEachLine(t *testing.T) {
	model := sample.Pods(50_000)
	r := New(model)
	r = r.Insert(1000, strings.Repeat("x", 5000)) // a line longer than a leaf
	model = model[:1000] + strings.Repeat("x", 5000) + model[1000:]
	lines := strings.Split(model, "\n")
	for _, from := range []int{0, 7, len(lines) - 1} {
		want := from
		r.EachLine(from, func(l int, s string) bool {
			if l != want || s != lines[l] {
				t.Fatalf("line %d: %q, want line %d %q", l, s, want, lines[want])
			}
			want++
			return true
		})
		if want != len(lines) {
			t.Fatalf("from %d stopped at %d of %d", from, want, len(lines))
		}
	}
	n := 0
	r.EachLine(3, func(int, string) bool { n++; return n < 5 })
	if n != 5 {
		t.Fatal("stop early")
	}
}

func TestRunesAreCounted(t *testing.T) {
	s := strings.Repeat("aé日😀\r\n", 3000)
	r := New(s).Replace(5000, 5000, "ß") // counted before and after an edit
	_ = r.RuneOf(r.Len())
	r = r.Insert(5000, "日本").Delete(1, 3)
	s = r.String()
	for off, i := 0, 0; ; i++ {
		if i%97 == 0 || off == len(s) {
			testza.AssertEqual(t, i, r.RuneOf(off))
			testza.AssertEqual(t, off, r.ByteOf(i))
		}
		if off == len(s) {
			break
		}
		_, size := utf8.DecodeRuneInString(s[off:])
		off += size
	}
	testza.AssertEqual(t, 0, Rope{}.RuneOf(3)+Rope{}.ByteOf(3))
}
