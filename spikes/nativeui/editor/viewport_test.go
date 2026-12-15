package editor

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// wideMeasure: ASCII is 8 px, anything else 16 px a rune (a fallback font).
type wideMeasure struct{}

func (wideMeasure) Width(s string) float32 {
	w := float32(0)
	for _, r := range s {
		if r < utf8.RuneSelf {
			w += 8
		} else {
			w += 16
		}
	}
	return w
}

func TestViewport(t *testing.T) {
	v := Viewport{Width: 400, Height: 200, LineHeight: 20, CharWidth: 8, Measure: wideMeasure{}}
	if a, b := v.VisibleLines(1000); a != 0 || b != 10 {
		t.Fatalf("visible %d..%d", a, b)
	}
	v.ScrollY = 105
	if a, b := v.VisibleLines(1000); a != 5 || b != 15 {
		t.Fatalf("visible scrolled %d..%d", a, b)
	}
	if v.LineAt(0, 1000) != 5 || v.LineAt(1e9, 1000) != 999 {
		t.Fatal("LineAt")
	}
	if v.X("abc", 2, 4) != 16 || v.X("日本x", 6, 4) != 32 || v.X("\tx", 1, 4) != 32 {
		t.Fatalf("X: %v %v %v", v.X("abc", 2, 4), v.X("日本x", 6, 4), v.X("\tx", 1, 4))
	}
	if v.OffsetInLine("abcdef", 19, 4) != 2 || v.OffsetInLine("abcdef", 21, 4) != 3 {
		t.Fatal("OffsetInLine ASCII rounds to the nearest boundary")
	}
	if v.OffsetInLine("日本x", 20, 4) != 3 || v.OffsetInLine("日本x", 25, 4) != 6 || v.OffsetInLine("éx", 5, 4) != 0 {
		t.Fatalf("OffsetInLine wide: %d %d", v.OffsetInLine("日本x", 20, 4), v.OffsetInLine("日本x", 25, 4))
	}
	v.Reveal(50, "x", 0, 4)
	if v.ScrollY != 50*20+20-200 {
		t.Fatalf("reveal below: %v", v.ScrollY)
	}
	v.Reveal(2, "x", 0, 4)
	if v.ScrollY != 40 {
		t.Fatalf("reveal above: %v", v.ScrollY)
	}
	long := make([]byte, 200)
	for i := range long {
		long[i] = 'a'
	}
	v.Reveal(2, string(long), 200, 4)
	if v.ScrollX <= 0 || v.ContentWidth < 1600 {
		t.Fatalf("reveal right: %v %v", v.ScrollX, v.ContentWidth)
	}
	v.ScrollY = -5
	v.ScrollX = 1e9
	v.Clamp(30)
	if v.ScrollY != 0 || v.ScrollX != v.ContentWidth-v.Width+32 {
		t.Fatalf("clamp: %v %v", v.ScrollY, v.ScrollX)
	}
	if v.PageLines() != 9 {
		t.Fatal("page")
	}
}

func TestSetScalar(t *testing.T) {
	s := NewSession("apiVersion: v1\nmetadata:\n  name: web # keep\n  resourceVersion: \"41\"\nspec:\n  resourceVersion: 9\n")
	if !s.SetScalar("metadata.resourceVersion", `"42"`) {
		t.Fatal("not found")
	}
	if got := s.Doc.Text().String(); got != "apiVersion: v1\nmetadata:\n  name: web # keep\n  resourceVersion: \"42\"\nspec:\n  resourceVersion: 9\n" {
		t.Fatalf("set: %q", got)
	}
	s.Doc.Undo()
	if !strings.Contains(s.Doc.Text().String(), `"41"`) {
		t.Fatal("undoable")
	}
	if s.SetScalar("metadata.uid", "x") {
		t.Fatal("absent key")
	}
	s = NewSession("metadata:\n  resourceVersion:\n")
	if !s.SetScalar("metadata.resourceVersion", `"7"`) || s.Doc.Text().String() != "metadata:\n  resourceVersion: \"7\"\n" {
		t.Fatalf("empty value: %q", s.Doc.Text().String())
	}
}
