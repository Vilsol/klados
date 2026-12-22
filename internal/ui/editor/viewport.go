package editor

import (
	"strings"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Measurer measures text in the editor's font. A widget implements it over
// its toolkit's text engine; tests use a fixed-width one.
type Measurer interface {
	// Width is the advance of s (already tab-expanded) in pixels.
	Width(s string) float32
}

// Viewport is the toolkit-agnostic half of drawing a document: scroll
// offsets, the visible line range, pixel positions of offsets and the
// offset under a point. Lines that are ASCII without tabs are placed by
// column times the font's advance; other lines are measured, so a
// fallback font for CJK or emoji with a different advance still lines up
// with the caret.
type Viewport struct {
	ScrollX float32
	// ScrollY is a float64: in a text of a million lines a float32 has no
	// single pixels left.
	ScrollY float64
	// Width and Height are the text area's size (without gutter).
	Width, Height float32
	LineHeight    float32
	CharWidth     float32
	Measure       Measurer
	// ContentWidth is the widest line seen so far (pixels), for the
	// horizontal scroll range; it grows as wider lines are drawn.
	ContentWidth float32
}

// Ready reports whether the metrics are known.
func (v *Viewport) Ready() bool { return v.LineHeight > 0 && v.CharWidth > 0 }

// VisibleLines returns the first and last line (inclusive) to draw.
func (v *Viewport) VisibleLines(lines int) (int, int) {
	if !v.Ready() {
		return 0, -1
	}
	first := max(0, int(v.ScrollY/float64(v.LineHeight)))
	last := min(lines-1, int((v.ScrollY+float64(v.Height))/float64(v.LineHeight)))
	return first, last
}

// PageLines is how many lines a page motion moves.
func (v *Viewport) PageLines() int {
	if !v.Ready() {
		return 20
	}
	return max(1, int(v.Height/v.LineHeight)-1)
}

// LineY is the y of line's top relative to the text area.
func (v *Viewport) LineY(line int) float32 {
	return float32(float64(line)*float64(v.LineHeight) - v.ScrollY)
}

func plainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] == '\t' {
			return false
		}
	}
	return true
}

// X is the x of byte offset i within line s, relative to the text area's
// left edge (scroll applied).
func (v *Viewport) X(s string, i, tab int) float32 { return v.XUnscrolled(s, i, tab) - v.ScrollX }

// XUnscrolled is X without the horizontal scroll.
func (v *Viewport) XUnscrolled(s string, i, tab int) float32 {
	i = min(i, len(s))
	if plainASCII(s[:i]) {
		return float32(i) * v.CharWidth
	}
	at := float32(0)
	v.runs(s, tab, func(from, to int, x, w float32) bool {
		if i >= to {
			at = x + w
			return i > to
		}
		at = x + w*float32(i-from)/float32(to-from)
		return false
	})
	return at
}

// runs calls fn for the parts of s whose bytes are all as wide as each other:
// ASCII in one piece, and every other cluster by itself, until fn returns
// false. Each is measured alone, so that a long line costs one pass and not
// one for each cluster.
func (v *Viewport) runs(s string, tab int, fn func(from, to int, x, w float32) bool) {
	x, col := float32(0), 0
	tabs := strings.IndexByte(s, '\t') >= 0 || v.Measure == nil // else no column counts
	for from := 0; from < len(s); {
		to := from
		for to < len(s) && s[to] < utf8.RuneSelf && s[to] != '\t' {
			to++
		}
		if to < len(s) && s[to] != '\t' && to > from {
			to-- // what follows may combine with it
		}
		var w float32
		if to > from {
			w = float32(to-from) * v.CharWidth
			col += to - from
		} else {
			to = text.NextGrapheme(s, from)
			cells := 0
			if s[from] == '\t' {
				cells = tab - col%tab
			} else if tabs {
				cells = text.DisplayCol(s[from:to], to-from, tab)
			}
			if w = float32(cells) * v.CharWidth; v.Measure != nil && s[from] != '\t' {
				w = v.Measure.Width(s[from:to])
			}
			col += cells
		}
		if !fn(from, to, x, w) {
			return
		}
		x += w
		from = to
	}
}

// LineWidth is the drawn width of s.
func (v *Viewport) LineWidth(s string, tab int) float32 { return v.XUnscrolled(s, len(s), tab) }

// OffsetInLine is the cluster boundary in s nearest to x (text-area
// relative, scroll applied).
func (v *Viewport) OffsetInLine(s string, x float32, tab int) int {
	x += v.ScrollX
	if x <= 0 {
		return 0
	}
	if plainASCII(s) {
		return min(len(s), int(x/v.CharWidth+0.5))
	}
	at := len(s)
	v.runs(s, tab, func(from, to int, start, w float32) bool {
		if start+w < x {
			return true
		}
		if n := to - from; w > 0 && plainASCII(s[from:to]) {
			at = min(from+int((x-start)/w*float32(n)+0.5), to)
		} else if at = to; x-start < start+w-x {
			at = from
		}
		return false
	})
	return at
}

// LineAt is the line under y (clamped), relative to the text area.
func (v *Viewport) LineAt(y float32, lines int) int {
	if !v.Ready() {
		return 0
	}
	l := int((float64(y) + v.ScrollY) / float64(v.LineHeight))
	return max(0, min(l, lines-1))
}

// Clamp keeps the scroll offsets in range for a document of lines lines.
func (v *Viewport) Clamp(lines int) {
	maxY := max(0, float64(lines+1)*float64(v.LineHeight)-float64(v.Height))
	v.ScrollY = max(0, min(v.ScrollY, maxY))
	maxX := max(0, v.ContentWidth-v.Width+4*v.CharWidth)
	v.ScrollX = max(0, min(v.ScrollX, maxX))
}

// Reveal scrolls the least needed to show offset i of line (s its text),
// keeping a margin of a line vertically and a few columns horizontally.
func (v *Viewport) Reveal(line int, s string, i, tab int) {
	if !v.Ready() {
		return
	}
	height := float64(v.LineHeight)
	top := float64(line) * height
	switch {
	case top < v.ScrollY:
		v.ScrollY = top
	case top+height > v.ScrollY+float64(v.Height):
		v.ScrollY = top + height - float64(v.Height)
	}
	x := v.XUnscrolled(s, i, tab)
	margin := 4 * v.CharWidth
	v.ContentWidth = max(v.ContentWidth, x+v.CharWidth)
	switch {
	case x < v.ScrollX+margin:
		v.ScrollX = max(0, x-margin)
	case x > v.ScrollX+v.Width-margin:
		v.ScrollX = x - v.Width + margin
	}
}
