package text

import (
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
)

// The buffer was chosen by these benchmarks: the rope against a gap buffer
// with a newline index (the simplest structure that edits fast in one
// place), on a 20 MB multi-document YAML file. The numbers are in the
// README. What decides it is not single edits (both are fast) but
// snapshots: undo, the background validator and search counting each need
// a stable version while typing goes on, which costs the rope nothing and
// the gap buffer a 20 MB copy.

var (
	bigOnce sync.Once
	big     string
)

func bigText() string {
	bigOnce.Do(func() { big = sample.Pods(20 << 20) })
	return big
}

// gapBuffer is the comparison: text with a gap at the edit point, and the
// sorted offsets of every '\n' (shifted on edits after the gap).
type gapBuffer struct {
	buf      []byte
	gapStart int
	gapEnd   int
	nl       []int // logical offsets of newlines
}

func newGap(s string) *gapBuffer {
	g := &gapBuffer{buf: make([]byte, len(s)+4096), gapStart: len(s), gapEnd: len(s) + 4096}
	copy(g.buf, s)
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			g.nl = append(g.nl, i)
		}
	}
	return g
}

func (g *gapBuffer) moveGap(off int) {
	switch {
	case off < g.gapStart:
		n := g.gapStart - off
		copy(g.buf[g.gapEnd-n:g.gapEnd], g.buf[off:g.gapStart])
		g.gapStart, g.gapEnd = off, g.gapEnd-n
	case off > g.gapStart:
		n := off - g.gapStart
		copy(g.buf[g.gapStart:g.gapStart+n], g.buf[g.gapEnd:g.gapEnd+n])
		g.gapStart, g.gapEnd = off, g.gapEnd+n
	}
}

func (g *gapBuffer) insert(off int, s string) {
	g.moveGap(off)
	if g.gapEnd-g.gapStart < len(s) {
		grow := len(s) + len(g.buf)/8
		nb := make([]byte, len(g.buf)+grow)
		copy(nb, g.buf[:g.gapStart])
		copy(nb[g.gapEnd+grow:], g.buf[g.gapEnd:])
		g.buf, g.gapEnd = nb, g.gapEnd+grow
	}
	copy(g.buf[g.gapStart:], s)
	g.gapStart += len(s)
	i, _ := slices.BinarySearch(g.nl, off)
	for j := i; j < len(g.nl); j++ {
		g.nl[j] += len(s)
	}
	for k := 0; k < len(s); k++ {
		if s[k] == '\n' {
			g.nl = slices.Insert(g.nl, i, off+k)
			i++
		}
	}
}

func (g *gapBuffer) line(l int) string {
	start := 0
	if l > 0 {
		start = g.nl[l-1] + 1
	}
	end := g.gapStart + (len(g.buf) - g.gapEnd)
	if l < len(g.nl) {
		end = g.nl[l]
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		if i < g.gapStart {
			b.WriteByte(g.buf[i])
		} else {
			b.WriteByte(g.buf[i+g.gapEnd-g.gapStart])
		}
	}
	return b.String()
}

func (g *gapBuffer) snapshot() []byte {
	out := make([]byte, 0, g.gapStart+len(g.buf)-g.gapEnd)
	return append(append(out, g.buf[:g.gapStart]...), g.buf[g.gapEnd:]...)
}

func BenchmarkOpen20MB(b *testing.B) {
	s := bigText()
	b.Run("rope", func(b *testing.B) {
		b.SetBytes(int64(len(s)))
		for b.Loop() {
			_ = New(s)
		}
	})
	b.Run("gap", func(b *testing.B) {
		b.SetBytes(int64(len(s)))
		for b.Loop() {
			_ = newGap(s)
		}
	})
}

// One keystroke in the middle of the file, then the next one beside it
// (the gap is already there for the gap buffer).
func BenchmarkTypeMiddle20MB(b *testing.B) {
	s := bigText()
	b.Run("rope", func(b *testing.B) {
		r := New(s)
		off := len(s) / 2
		for b.Loop() {
			r = r.Insert(off, "x")
			off++
		}
	})
	b.Run("gap", func(b *testing.B) {
		g := newGap(s)
		off := len(s) / 2
		for b.Loop() {
			g.insert(off, "x")
			off++
		}
	})
}

// Edits that jump around the file (search and replace, multiple cursors).
func BenchmarkEditRandom20MB(b *testing.B) {
	s := bigText()
	b.Run("rope", func(b *testing.B) {
		r := New(s)
		rng := rand.New(rand.NewPCG(1, 2))
		for b.Loop() {
			r = r.Insert(rng.IntN(r.Len()), "x\n")
		}
	})
	b.Run("gap", func(b *testing.B) {
		g := newGap(s)
		rng := rand.New(rand.NewPCG(1, 2))
		for b.Loop() {
			g.insert(rng.IntN(len(s)), "x\n")
		}
	})
}

// A frame's text at a random scroll position: 80 lines.
func BenchmarkScrollFrame20MB(b *testing.B) {
	s := bigText()
	b.Run("rope", func(b *testing.B) {
		r := New(s)
		rng := rand.New(rand.NewPCG(1, 2))
		for b.Loop() {
			first := rng.IntN(r.Lines() - 80)
			for l := first; l < first+80; l++ {
				_ = r.Line(l)
			}
		}
	})
	b.Run("gap", func(b *testing.B) {
		g := newGap(s)
		rng := rand.New(rand.NewPCG(1, 2))
		for b.Loop() {
			first := rng.IntN(len(g.nl) - 80)
			for l := first; l < first+80; l++ {
				_ = g.line(l)
			}
		}
	})
}

// Keeping a version for undo or a background reader, after an edit.
func BenchmarkSnapshot20MB(b *testing.B) {
	s := bigText()
	b.Run("rope", func(b *testing.B) {
		r := New(s)
		var keep []Rope
		for b.Loop() {
			r = r.Insert(len(s)/2, "x")
			keep = append(keep, r)
		}
		_ = keep
	})
	b.Run("gap", func(b *testing.B) {
		g := newGap(s)
		var keep [][]byte
		for b.Loop() {
			g.insert(len(s)/2, "x")
			keep = append(keep[:0], g.snapshot())
		}
		_ = keep
	})
}

func BenchmarkLineOf20MB(b *testing.B) {
	r := New(bigText())
	rng := rand.New(rand.NewPCG(1, 2))
	for b.Loop() {
		_ = r.LineOf(rng.IntN(r.Len()))
	}
}
