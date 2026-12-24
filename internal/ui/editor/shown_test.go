package editor

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/editor/internal/sample"
)

// seen is the text of the rows, put together the slow way.
func seen(s *Session) string {
	var out strings.Builder
	last := -1
	s.Rows.Each(0, s.Rows.Count()-1, func(_ int, r Row) {
		if last >= 0 && r.Line != last {
			out.WriteByte('\n')
		}
		last = r.Line
		out.WriteString(r.String())
	})
	if last < s.Doc.Text().Lines()-1 && !s.Rows.hidden(s.Doc.Text().Lines()-1) {
		out.WriteByte('\n')
	}
	return out.String()
}

func TestShown_IsWhatTheRowsShow(t *testing.T) {
	s := NewSession("a: é日\r\nspec:\n  b: 1\n  c: 😀\nd: 2\ne:\n  f: 3")
	shown := s.Shown()
	all := s.Doc.Text().String()
	testza.AssertEqual(t, utf8.RuneCountInString(all), shown.Len())
	testza.AssertEqual(t, all, shown.Slice(0, shown.Len()))

	testza.AssertTrue(t, s.Fold(1, true))
	testza.AssertTrue(t, s.Fold(5, true))
	testza.AssertEqual(t, "a: é日\r\nspec:\nd: 2\ne:", shown.Slice(0, 99))
	testza.AssertEqual(t, seen(s), shown.Slice(0, shown.Len()))

	d := strings.Index(all, "d: 2")
	testza.AssertEqual(t, d, shown.Byte(shown.Char(d)))
	testza.AssertEqual(t, "d: 2\n", shown.Slice(shown.Row(shown.Char(d)+2)))
	testza.AssertEqual(t, strings.Index(all, "e:")+2, shown.Byte(99), "nothing is after the last fold")
}

func TestShown_TellsOfFoldsAsEdits(t *testing.T) {
	s := NewSession("a:\n  b: 1\nc: 2\n")
	shown := s.Shown()
	_, changed := shown.Changed(10)
	testza.AssertFalse(t, changed)

	s.Fold(0, true)
	e, _ := shown.Changed(4)
	testza.AssertEqual(t, Edit{At: 3, Removed: 7, Old: "  b:"}, e)
	s.Fold(0, false)
	e, _ = shown.Changed(10)
	testza.AssertEqual(t, Edit{At: 3, Inserted: 7, New: "  b: 1\n"}, e)

	s.Doc.SetCursor(s.Doc.Text().Len(), false)
	s.Doc.Type("é")
	s.Doc.Type("x")
	e, _ = shown.Changed(10)
	testza.AssertEqual(t, Edit{At: 15, Inserted: 2, New: "éx"}, e)
	s.Doc.Undo()
	e, _ = shown.Changed(10)
	testza.AssertEqual(t, Edit{At: 15, Removed: 2, Old: "éx"}, e)
}

// Whoever applies what Changed says to what they had has what is shown.
func TestShown_ChangesAddUp(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	s := NewSession(strings.Repeat("a:\n  b: é\n  c:\n    d: 日本\ne: 😀\r\n", 6))
	shown := s.Shown()
	have := []rune(shown.Slice(0, shown.Len()))
	for range 3000 {
		for range 1 + rnd.IntN(3) {
			doc := s.Doc
			switch rnd.IntN(8) {
			case 0, 1:
				s.Fold(rnd.IntN(doc.Text().Lines()), true)
			case 2:
				s.Fold(rnd.IntN(doc.Text().Lines()), false)
			case 3:
				doc.Undo()
			case 4:
				s.UnfoldAll()
			default:
				n := doc.Text().Len()
				from := shown.Byte(rnd.IntN(n + 1))
				to := min(n, from+rnd.IntN(12))
				for to < n && !utf8.RuneStart(doc.Text().ByteAt(to)) {
					to++
				}
				doc.Replace(from, to, []string{"", "x", "é\n", "k:\n  v: 1\n", "日"}[rnd.IntN(5)], "test")
			}
		}
		if e, ok := shown.Changed(1 << 20); ok {
			testza.AssertEqual(t, string(have[e.At:e.At+e.Removed]), e.Old)
			have = append(have[:e.At:e.At], append([]rune(e.New), have[e.At+e.Removed:]...)...)
		}
		if now := seen(s); string(have) != now || shown.Slice(0, shown.Len()) != now {
			t.Fatalf("%q is told, %q is given and %q is there", string(have), shown.Slice(0, shown.Len()), now)
		}
		at := rnd.IntN(shown.Len() + 1)
		if got := shown.Char(shown.Byte(at)); got != at {
			t.Fatalf("character %d of %d is %d", at, shown.Len(), got)
		}
	}
}

// What a screen reader costs on 20 MB: the first question counts the characters,
// and after that nothing goes over all of the text.
func BenchmarkShown20MB(b *testing.B) {
	src := sample.Pods(20 << 20)
	ask := func(name string, fn func(s *Session, t *Shown, i int)) {
		b.Run(name, func(b *testing.B) {
			s := NewSession(src)
			t := s.Shown()
			s.Doc.SetCursor(s.Doc.Text().LineEnd(s.Doc.Text().Lines()/2), false)
			_ = t.Len()
			b.ResetTimer()
			for i := range b.N {
				fn(s, t, i)
			}
		})
	}
	b.Run("first", func(b *testing.B) {
		for range b.N {
			b.StopTimer()
			s := NewSession(src)
			b.StartTimer()
			_ = s.Shown().Len()
		}
	})
	ask("caret", func(s *Session, t *Shown, _ int) { _ = t.Char(s.Doc.Primary().Head) })
	ask("line", func(s *Session, t *Shown, _ int) { _ = t.Slice(t.Row(t.Char(s.Doc.Primary().Head))) })
	ask("million", func(_ *Session, t *Shown, _ int) { _ = t.Slice(5<<20, 6<<20) })
	ask("key", func(s *Session, t *Shown, _ int) {
		s.Doc.Type("x")
		_, _ = t.Changed(4096)
	})
}
