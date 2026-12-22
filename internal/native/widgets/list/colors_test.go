package list

import (
	"fmt"
	"math"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

func luminance(c gui.Color) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrast(a, b gui.Color) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func over(top, bottom gui.Color) gui.Color {
	mix := func(t, b uint8) uint8 {
		a := float64(top.A) / 255
		return uint8(math.Round(float64(t)*a + float64(b)*(1-a)))
	}
	return gui.RGB(mix(top.R, bottom.R), mix(top.G, bottom.G), mix(top.B, bottom.B))
}

func TestContrast(t *testing.T) {
	testza.AssertEqual(t, 21.0, math.Round(contrast(gui.Hex(0), gui.Hex(0xffffff))))
	for name, c := range map[string]Colors{"dark": Dark, "light": Light} {
		for on, bg := range map[string]gui.Color{"row": c.Bg, "hover": c.Hover, "selected": c.Selected, "selected, no focus": c.SelectedIdle} {
			check := func(what string, fg, bg gui.Color) {
				if r := contrast(fg, bg); r < 4.5 {
					t.Errorf("%s, %s on %s: %.2f", name, what, on, r)
				}
			}
			check("text", c.Fg, bg)
			check("muted", c.Muted, bg)
			for i, tone := range c.Tones {
				check(fmt.Sprint("tone ", i), tone.Text, over(tone.Fill, bg))
			}
		}
	}
}
