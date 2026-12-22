// Package look is what klados' own widgets have in common: the colours of the
// two themes, coordinates on whole pixels, and a scroll bar.
package look

import (
	"math"

	"github.com/go-gui-org/go-gui/gui"
)

// Colors of a theme. The text colours (Fg, Muted, Info, Warn, Bad) have a
// contrast of 4.5:1 or more on Bg and on Surface (TestContrast).
type Colors struct {
	Dark                    bool
	Bg, Surface, Hover      gui.Color
	Fg, Muted               gui.Color
	Border                  gui.Color
	Accent, Info, Warn, Bad gui.Color
	Thumb, ThumbHot         gui.Color
}

// Dark and Light are the web app's colours (packages/ui/src/lib/theme.css),
// with what is too faint there made readable.
var (
	Dark = Colors{
		Dark: true,
		Bg:   gui.Hex(0x0f172a), Surface: gui.Hex(0x1e293b), Hover: gui.Hex(0x334155),
		Fg: gui.Hex(0xf8fafc), Muted: gui.Hex(0xa3b1c6),
		Border: gui.Hex(0x334155),
		Accent: gui.Hex(0x3b82f6), Info: gui.Hex(0x93c5fd), Warn: gui.Hex(0xfcd34d), Bad: gui.Hex(0xfca5a5),
		Thumb: gui.Hex(0x475569), ThumbHot: gui.Hex(0x64748b),
	}
	Light = Colors{
		Bg: gui.Hex(0xffffff), Surface: gui.Hex(0xf8fafc), Hover: gui.Hex(0xf1f5f9),
		Fg: gui.Hex(0x0f172a), Muted: gui.Hex(0x526074),
		Border: gui.Hex(0xcbd5e1),
		Accent: gui.Hex(0x2563eb), Info: gui.Hex(0x1d4ed8), Warn: gui.Hex(0x854d0e), Bad: gui.Hex(0xb91c1c),
		Thumb: gui.Hex(0xb6c2d1), ThumbHot: gui.Hex(0x94a3b8),
	}
)

// Current is Dark or Light, whichever goes with go-gui's theme.
func Current() *Colors {
	bg := gui.CurrentTheme().Cfg.ColorBackground
	if int(bg.R)+int(bg.G)+int(bg.B) > 3*128 {
		return &Light
	}
	return &Dark
}

// Snap moves a coordinate to a whole pixel of the screen, where text and lines
// are sharp.
func Snap(dc *gui.DrawContext, v float32) float32 {
	return float32(math.Round(float64(v*dc.Scale))) / dc.Scale
}

// Contrast of two opaque colours, from 1 to 21 (WCAG 2).
func Contrast(a, b gui.Color) float64 {
	luminance := func(c gui.Color) float64 {
		part := func(v uint8) float64 {
			f := float64(v) / 255
			if f <= 0.03928 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*part(c.R) + 0.7152*part(c.G) + 0.0722*part(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}
