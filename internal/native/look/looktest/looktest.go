// Package looktest is for tests of what is drawn.
package looktest

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"
)

// Metrics measure texts where there are no fonts: every letter is as wide.
type Metrics struct{}

func (Metrics) TextWidth(text string, s gui.TextStyle) float32 {
	return float32(utf8.RuneCountInString(strings.ReplaceAll(text, "\u200b", ""))) * s.Size * 0.6
}
func (Metrics) TextHeight(_ string, s gui.TextStyle) float32 { return s.Size * 1.2 }
func (Metrics) FontHeight(s gui.TextStyle) float32           { return s.Size * 1.2 }
func (Metrics) FontAscent(s gui.TextStyle) float32           { return s.Size }
func (m Metrics) LayoutText(text string, s gui.TextStyle, wrap float32) (glyph.Layout, error) {
	return m.LayoutRichText(glyph.RichText{Runs: []glyph.StyleRun{{Text: text, Style: s.ToGlyphStyle()}}}, glyph.TextConfig{Block: glyph.BlockStyle{Width: wrap}})
}

// LayoutRichText breaks lines at spaces, and has an item for every word.
func (m Metrics) LayoutRichText(rich glyph.RichText, cfg glyph.TextConfig) (glyph.Layout, error) {
	var l glyph.Layout
	x, y, high, start := float32(0), float32(0), float32(12), 0
	end := func(at int) {
		l.Lines = append(l.Lines, glyph.Line{StartIndex: start, Length: at - start, Rect: glyph.Rect{Y: y, Width: x, Height: high * 1.2}})
		l.Width = max(l.Width, x)
		x, y, start = 0, y+high*1.2, at
	}
	for _, run := range rich.Runs {
		high = run.Style.Size
		for _, word := range regexp.MustCompile("\n|\u200b|[^ \n\u200b]+ *| +").FindAllString(run.Text, -1) {
			at := len(l.Text)
			if l.Text += word; word == "\n" {
				end(at + 1)
				continue
			}
			width := m.TextWidth(word, gui.TextStyle{Size: high})
			if bare := m.TextWidth(strings.TrimRight(word, " "), gui.TextStyle{Size: high}); cfg.Block.Width > 0 && x > 0 && x+bare > cfg.Block.Width {
				end(at)
			}
			l.Items = append(l.Items, glyph.Item{RunText: word, StartIndex: at, Length: len(word), X: float64(x), Y: float64(y + high), Width: float64(width), Ascent: float64(high), Descent: float64(high * 0.2)})
			x += width
		}
	}
	end(len(l.Text))
	l.Height = y
	l.VisualWidth, l.VisualHeight = l.Width, l.Height
	return l, nil
}
