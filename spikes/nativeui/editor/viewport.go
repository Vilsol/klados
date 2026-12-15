package editor

import (
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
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
	ScrollX, ScrollY float32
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
	first := max(0, int(v.ScrollY/v.LineHeight))
	last := min(lines-1, int((v.ScrollY+v.Height)/v.LineHeight))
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
func (v *Viewport) LineY(line int) float32 { return float32(line)*v.LineHeight - v.ScrollY }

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
	if v.Measure == nil {
		return float32(text.DisplayCol(s, i, tab)) * v.CharWidth
	}
	return v.Measure.Width(text.ExpandTabs(s[:i], tab))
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
	prevX, prev := float32(0), 0
	for j := 0; j < len(s); {
		n := text.NextGrapheme(s, j)
		nx := v.XUnscrolled(s, n, tab)
		if nx >= x {
			if x-prevX < nx-x {
				return prev
			}
			return n
		}
		prevX, prev, j = nx, n, n
	}
	return len(s)
}

// LineAt is the line under y (clamped), relative to the text area.
func (v *Viewport) LineAt(y float32, lines int) int {
	if !v.Ready() {
		return 0
	}
	l := int((y + v.ScrollY) / v.LineHeight)
	return max(0, min(l, lines-1))
}

// Clamp keeps the scroll offsets in range for a document of lines lines.
func (v *Viewport) Clamp(lines int) {
	maxY := max(0, float32(lines)*v.LineHeight-v.Height+v.LineHeight)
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
	top := float32(line) * v.LineHeight
	switch {
	case top < v.ScrollY:
		v.ScrollY = top
	case top+v.LineHeight > v.ScrollY+v.Height:
		v.ScrollY = top + v.LineHeight - v.Height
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
