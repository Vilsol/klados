package looktest

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

// The two that look for sizes find what they are for.
func TestGrownAndCramped(t *testing.T) {
	drawn := func(text, pad, dot, width float32) Drawn {
		w := gui.NewTestWindow(t, gui.WindowCfg{Width: 400, Height: 200})
		w.SetTextMeasurer(Metrics{})
		w.SetView(func(*gui.Window) gui.View {
			style := gui.CurrentTheme().TextStyleBody
			style.Size = text
			return gui.Row(gui.ContainerCfg{
				ID: "box", Sizing: gui.FixedFit, Width: width, Padding: gui.PadAll(pad), Spacing: gui.SpacingPx(pad), SizeBorder: gui.BorderPx(1), ColorBorder: gui.Hex(0xffffff), Radius: gui.NoRadius, Clip: true,
				Content: []gui.View{
					gui.Text(gui.TextCfg{Text: "Pods", TextStyle: style}),
					gui.Row(gui.ContainerCfg{ID: "dot", Sizing: gui.FixedFixed, Width: dot, Height: dot, Color: gui.Hex(0xff0000), Radius: gui.RadiusPx(dot / 2), SizeBorder: gui.NoBorder, Padding: gui.PaddingNone}),
				},
			})
		})
		w.FrameFn()
		return Take(w.TestRender(nil))
	}
	usual := drawn(10, 8, 10, 100)
	grown := func(large Drawn) []string {
		wrong, flips := Grown(usual, large, 2)
		testza.AssertLen(t, flips, 0)
		return wrong
	}
	testza.AssertLen(t, grown(drawn(20, 16, 20, 200)), 0)
	testza.AssertLen(t, grown(drawn(20, 16, 10, 200)), 3, "the dot stayed as it was: its width, its height and its corners")
	testza.AssertLen(t, grown(drawn(20, 8, 20, 200)), 5, "the space stayed as it was, on four sides and between")
	testza.AssertLen(t, Cramped(usual, 3), 0)
	testza.AssertLen(t, Cramped(drawn(10, 1, 10, 100), 3), 1, "the text touches the line")
	testza.AssertLen(t, Cramped(drawn(10, 8, 10, 20), 3), 1, "the text is cut")
}
