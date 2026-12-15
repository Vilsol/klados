package yamlsyn

import (
	"sync"
	"testing"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"

	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

var (
	bigOnce sync.Once
	big     string
)

func bigText() string {
	bigOnce.Do(func() { big = sample.Pods(20 << 20) })
	return big
}

// The whole 20 MB file, from nothing (what opening it and jumping to the
// end costs, spread over frames by the budget).
func BenchmarkTokeniseAll20MB(b *testing.B) {
	r := text.New(bigText())
	b.SetBytes(int64(r.Len()))
	for b.Loop() {
		h := NewHighlighter(r)
		h.Ensure(r.Lines()-1, 0)
	}
}

// For comparison: chroma's YAML lexer (regexp2), as go-edit uses, over the
// same text. It has no incremental mode: an edit re-lexes from a
// checkpoint at best.
func BenchmarkChromaYAML20MB(b *testing.B) {
	s := bigText()
	lx := lexers.Get("yaml")
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		it, err := lx.Tokenise(&chroma.TokeniseOptions{State: "root"}, s)
		if err != nil {
			b.Fatal(err)
		}
		for t := it(); t != chroma.EOF; t = it() {
		}
	}
}

// One keystroke in the middle of a fully lexed 20 MB file, then the
// lines of a frame at that spot: what typing costs.
func BenchmarkTypeAndRelex20MB(b *testing.B) {
	r := text.New(bigText())
	h := NewHighlighter(r)
	h.Ensure(r.Lines()-1, 0)
	line := r.Lines() / 2
	off := r.LineStart(line) + 4
	var toks []Token
	for b.Loop() {
		nr := r.Insert(off, "x")
		h.Edit(r, nr, off, off, off+1)
		r = nr
		h.Ensure(line+80, 0)
		for l := line; l < line+80; l++ {
			toks = h.Tokens(l, toks[:0])
		}
	}
}

// A keystroke that changes every following line's state (an opening
// quote): the frame re-lexes only to its last visible line.
func BenchmarkTypeQuoteRelex20MB(b *testing.B) {
	r := text.New(bigText())
	h := NewHighlighter(r)
	h.Ensure(r.Lines()-1, 0)
	line := r.Lines() / 2
	off := r.LineStart(line) + 4
	for b.Loop() {
		nr := r.Insert(off, "\"")
		h.Edit(r, nr, off, off, off+1)
		r = nr
		h.Ensure(line+80, 0)
	}
}
