package editor

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/editor/internal/sample"
)

const object = `apiVersion: v1
kind: Pod
metadata:
  labels:
    app: web
    team: a
  name: web-1
spec:
  containers:
  - args:
    - --port=8080
    image: web:1
    name: app
  - name: sidecar
  nodeName: node-1
status:
  phase: Running
`

// open is a session in a view of ten rows of 40 columns.
func open(src string) *Session {
	s := NewSession(src)
	s.View = Viewport{Width: 400, Height: 200, LineHeight: 20, CharWidth: 10}
	return s
}

func shown(s *Session) []string {
	var out []string
	s.Rows.Each(0, s.Rows.Count()-1, func(row int, r Row) {
		if row != len(out) {
			panic(fmt.Sprintf("row %d comes as number %d", row, len(out)))
		}
		t := r.String()
		if r.Hides > 0 && r.Last() {
			t += " …"
		}
		out = append(out, t)
	})
	return out
}

// at is the offset of the first sub in the text, moved by plus.
func at(s *Session, sub string, plus int) int {
	i := strings.Index(s.Doc.Text().String(), sub)
	if i < 0 {
		panic("no " + sub)
	}
	return i + plus
}

func line(s *Session, sub string) int { return s.Doc.Text().LineOf(at(s, sub, 0)) }

func TestFold(t *testing.T) {
	s := open(object)
	testza.AssertFalse(t, s.Fold(line(s, "kind"), true), "nothing is under it")
	testza.AssertTrue(t, s.Fold(line(s, "  labels"), true))
	testza.AssertEqual(t, []string{"metadata:", "  labels: …", "  name: web-1"}, shown(s)[2:5])
	testza.AssertTrue(t, s.Fold(line(s, "metadata"), true))
	testza.AssertEqual(t, []string{"metadata: …", "spec:"}, shown(s)[2:4])
	testza.AssertEqual(t, 4, s.Rows.At(2).Hides)
	// The inner fold is still there when the outer one opens.
	testza.AssertTrue(t, s.Fold(line(s, "metadata"), false))
	testza.AssertEqual(t, []string{"metadata:", "  labels: …", "  name: web-1"}, shown(s)[2:5])

	s.FoldAll()
	testza.AssertEqual(t, []string{"apiVersion: v1", "kind: Pod", "metadata: …", "spec: …", "status: …", ""}, shown(s))
	s.Show(at(s, "sidecar", 0))
	testza.AssertEqual(t, []string{"metadata: …", "spec:", "  containers:"}, shown(s)[2:5])
	s.UnfoldAll()
	testza.AssertEqual(t, strings.Split(object, "\n"), shown(s))
}

func TestFoldAround(t *testing.T) {
	s := open(object)
	s.Doc.SetCursor(at(s, "image: web:1", 3), false)
	// From the inside out, each time one more.
	for _, want := range []string{"  - args: …", "  containers: …", "spec: …"} {
		testza.AssertTrue(t, s.FoldAround(s.Doc.Primary().Head))
		testza.AssertContains(t, shown(s), want)
	}
	testza.AssertFalse(t, s.FoldAround(s.Doc.Primary().Head))
	testza.AssertEqual(t, Caret(at(s, "spec:", 5)), s.Doc.Primary(), "the caret is never in a fold")
}

func TestMove_OverFolds(t *testing.T) {
	s := open(object)
	s.Doc.SetCursor(at(s, "metadata", 4), false)
	s.Fold(line(s, "metadata"), true)
	head := func() int { return s.Doc.Primary().Head }
	s.Move(Down, false)
	testza.AssertEqual(t, at(s, "spec:", 4), head())
	s.Move(Up, false)
	testza.AssertEqual(t, at(s, "metadata", 4), head())
	s.Move(LineEnd, false)
	s.Move(Right, false)
	testza.AssertEqual(t, at(s, "spec:", 0), head())
	s.Move(Left, false)
	testza.AssertEqual(t, at(s, "metadata:", 9), head())
	s.Move(WordRight, true)
	testza.AssertEqual(t, "\n  labels:\n    app: web\n    team: a\n  name: web-1\n", s.Doc.SelectedText())

	// What a search finds is opened, not stepped over.
	s.Doc.SelectRange(at(s, "team", 0), at(s, "team", 4))
	s.RevealPrimary()
	testza.AssertFalse(t, s.Folded(line(s, "metadata")))
}

func TestWrap(t *testing.T) {
	s := open("key: one two three four five six seven eight nine\nb: 日本語日本語日本語日本語日本語\nc: x\n")
	s.Rows.Wrap(20)
	testza.AssertEqual(t, []string{
		"key: one two three ", "four five six seven ", "eight nine", "b: 日本語日本語日本", "語日本語日本語", "c: x", "",
	}, shown(s))

	// Up and down go by rows, and keep their column.
	s.Doc.SetCursor(at(s, "one", 0), false)
	s.Move(Down, false)
	testza.AssertEqual(t, at(s, "five", 0), s.Doc.Primary().Head)
	s.Move(Down, false)
	testza.AssertEqual(t, at(s, "nine", -1), s.Doc.Primary().Head)
	s.Move(Down, false)
	s.Move(Down, false)
	s.Move(Up, false)
	s.Move(Up, false)
	testza.AssertEqual(t, at(s, "nine", -1), s.Doc.Primary().Head)

	// A point past the end of a row is in that row, not at the start of the next.
	row, _ := s.Caret(s.OffsetAt(390, 5))
	testza.AssertEqual(t, 0, row)
	row, x := s.Caret(at(s, "four", 0))
	testza.AssertEqual(t, 1, row)
	testza.AssertEqual(t, float32(0), x)
	testza.AssertEqual(t, at(s, "four", 0), s.OffsetAt(2, 25))

	testza.AssertFalse(t, s.Rows.Wrap(20))
	testza.AssertTrue(t, s.Rows.Wrap(0))
	testza.AssertEqual(t, 4, s.Rows.Count())
}

// Rows answers its questions alike, whatever is folded, at every width.
func TestRows_AgreeWithEachOther(t *testing.T) {
	src := sample.Pods(12000)
	rnd := rand.New(rand.NewPCG(1, 2))
	s := open(src)
	r := s.Doc.Text()
	for range 60 {
		s.Rows.Wrap([]int{0, 9, 30, 80, 300}[rnd.IntN(5)])
		if n := rnd.IntN(r.Lines()); !s.Fold(n, true) {
			s.Fold(n, false)
		}
		hidden := map[int]bool{}
		for _, f := range s.Rows.folds {
			for l := f.line + 1; l <= f.last; l++ {
				hidden[l] = true
			}
		}
		lines := map[int]string{}
		var order []int
		n := s.Rows.Count()
		s.Rows.Each(0, n-1, func(row int, got Row) {
			if one := s.Rows.At(row); one != got {
				t.Fatalf("row %d: At says %+v, Each %+v", row, one, got)
			}
			if of := s.Rows.Of(got.Line, got.From); of != row {
				t.Fatalf("row %d: Of says %d", row, of)
			}
			if got.First() {
				order = append(order, got.Line)
			}
			lines[got.Line] += got.String()
		})
		testza.AssertTrue(t, slices.IsSorted(order))
		for l := range r.Lines() {
			if text, ok := lines[l]; ok == hidden[l] || (ok && text != r.Line(l)) {
				t.Fatalf("line %d: hidden %v, shown %v as %q", l, hidden[l], ok, text)
			}
			if row := s.Rows.Of(l, 0); hidden[l] && s.Rows.At(row).Line >= l {
				t.Fatalf("line %d is folded into %+v", l, s.Rows.At(row))
			}
		}
	}
}

func TestReload(t *testing.T) {
	s := open(object)
	s.View.Height = 60 // three rows
	s.Fold(line(s, "  - args"), true)
	s.Doc.SelectRange(at(s, "name: sidecar", 0), at(s, "sidecar", 7))
	testza.AssertEqual(t, "  - args:", s.Rows.At(9).Text)
	s.View.ScrollY = 9*20 + 7

	newer := strings.Replace(object, "    team: a\n", "    team: a\n    tier: front\n    zone: b\n", 1)
	newer = strings.Replace(newer, "web:1", "web:2", 1)
	s.Reload(newer)
	testza.AssertEqual(t, newer, s.Doc.Text().String())
	testza.AssertEqual(t, float64(11*20+7), s.View.ScrollY, "the same line at the same height")
	testza.AssertTrue(t, s.Folded(line(s, "  - args")))
	testza.AssertEqual(t, "name: sidecar", s.Doc.SelectedText())
	testza.AssertFalse(t, s.Doc.Dirty())

	// What is gone leaves a caret in its place, and no fold.
	s.Reload(strings.Replace(object, "  - name: sidecar\n", "", 1))
	testza.AssertEqual(t, "", s.Doc.SelectedText())
	testza.AssertEqual(t, line(s, "    name: app"), s.Doc.Text().LineOf(s.Doc.Primary().Head))
	s.Reload(strings.Replace(object, "  - args:\n    - --port=8080\n    image", "  - image", 1))
	testza.AssertEqual(t, s.Doc.Text().Lines(), s.Rows.Count())

	// Nothing in common, and nothing at all.
	s.Reload("a: 1\n")
	testza.AssertEqual(t, 0.0, s.View.ScrollY)
	s.Reload("")
	testza.AssertEqual(t, []string{""}, shown(s))
}

// The lines are the same ones with other spaces: what is selected, folded and on
// screen stays, and one undo brings the spaces back.
func TestReformat(t *testing.T) {
	src := "a:\n    b:\n        - c\n        - dee\n    e: |\n        f\n"
	s := open(src)
	s.View.Height = 60
	s.Fold(line(s, "    e: |"), true)
	s.Doc.SelectRange(at(s, "- c", 2), at(s, "- dee", 5))
	s.View.ScrollY = 27
	s.Reformat("a:\n  b:\n    - c\n    - dee\n  e: |\n    f\n")
	testza.AssertEqual(t, "c\n    - dee", s.Doc.SelectedText())
	testza.AssertTrue(t, s.Folded(line(s, "  e: |")))
	testza.AssertEqual(t, 27.0, s.View.ScrollY)
	testza.AssertTrue(t, s.Doc.Undo())
	testza.AssertEqual(t, src, s.Doc.Text().String())
	testza.AssertEqual(t, "c\n        - dee", s.Doc.SelectedText())
	testza.AssertFalse(t, s.Doc.CanUndo())
	s.Reformat(src)
	testza.AssertFalse(t, s.Doc.CanUndo(), "nothing to do is no step")
}

// The end of a very long text is drawn as well as its start: rows a line
// apart, and a scroll by half a pixel seen.
func TestViewport_AMillionLines(t *testing.T) {
	v := Viewport{Width: 400, Height: 200, LineHeight: 21, CharWidth: 8}
	v.ScrollY = 999_990*21 + 0.5
	testza.AssertEqual(t, float32(-0.5), v.LineY(999_990))
	testza.AssertEqual(t, float32(20.5), v.LineY(999_991))
	testza.AssertEqual(t, 999_990, v.LineAt(1, 1_000_000))
}

// A long line with something other than ASCII in it costs one pass, wherever
// one looks at it.
func TestViewport_LongLine(t *testing.T) {
	long := strings.Repeat("0123456789 é", 20_000)
	m := &countMeasure{}
	v := Viewport{Width: 400, Height: 200, LineHeight: 20, CharWidth: 8, Measure: m}
	x := v.XUnscrolled(long, len(long), 4)
	testza.AssertEqual(t, float32(20_000*(11*8+16)), x)
	testza.AssertTrue(t, m.bytes <= 2*len(long), "measured %d bytes", m.bytes)
	m.bytes = 0
	testza.AssertEqual(t, len(long)/2, v.OffsetInLine(long, x/2, 4))
	testza.AssertTrue(t, m.bytes <= 2*len(long), "measured %d bytes", m.bytes)
}

type countMeasure struct{ bytes int }

func (m *countMeasure) Width(s string) float32 {
	m.bytes += len(s)
	return wideMeasure{}.Width(s)
}

func BenchmarkRows20MB(b *testing.B) {
	src := sample.Pods(20 << 20)
	b.Run("wrap on", func(b *testing.B) {
		s := open(src)
		for b.Loop() {
			s.Rows.lens = nil
			s.Rows.Wrap(0)
			s.Rows.Wrap(400)
		}
	})
	b.Run("another width", func(b *testing.B) {
		s := open(src)
		n := 0
		for b.Loop() {
			n++
			s.Rows.Wrap(300 + n%100)
		}
	})
	b.Run("fold", func(b *testing.B) {
		s := open(src)
		s.HL.Ensure(s.Doc.Text().Lines(), 0)
		hide := false
		for b.Loop() {
			hide = !hide
			s.Fold(2, hide)
		}
	})
	b.Run("fold all", func(b *testing.B) {
		s := open(src)
		for b.Loop() {
			s.FoldAll()
		}
	})
	b.Run("reload", func(b *testing.B) {
		s := open(src)
		other := strings.Replace(src, "node-7", "node-x", 1)
		for b.Loop() {
			s.Reload(other)
			s.Reload(src)
		}
	})
}
