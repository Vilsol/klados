package look

import "github.com/go-gui-org/go-gui/gui"

// small is the size of the text in bars and on the buttons there.
const small = 12

// Text is a line of text.
func Text(s string, c gui.Color, size float32) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = c, size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style})
}

// Small is a line of text for a bar.
func Small(s string, c gui.Color) gui.View { return Text(s, c, small) }

// Button is a small button for a bar.
type Button struct {
	ID, Label string
	// Says is its name for a screen reader, if that is not the Label.
	Says string
	// On: it is a switch that is on, or the thing to do now.
	On       bool
	Disabled bool
	MinWidth float32
	Do       func(*gui.Window)
}

// View is the button in the colours c.
func (b Button) View(c *Colors) gui.View {
	colors := gui.ColorSet{Base: c.Bg, Hover: c.Hover, Click: c.Hover, Focus: c.Bg, Border: c.Border, BorderFocus: c.Accent}
	ink := c.Fg
	if b.On {
		fill := gui.Hex(0x2563eb)
		colors = gui.ColorSet{Base: fill, Hover: gui.Hex(0x1d4ed8), Click: gui.Hex(0x1d4ed8), Focus: fill, Border: fill, BorderFocus: c.Fg}
		ink = gui.Hex(0xffffff)
	}
	if b.Disabled {
		ink = c.Muted
	}
	state := gui.AccessStateNone
	if b.On {
		state = gui.AccessStateSelected
	}
	if b.Says == "" {
		b.Says = b.Label
	}
	return gui.Button(gui.ButtonCfg{
		ID: b.ID, Disabled: b.Disabled, MinWidth: b.MinWidth, Colors: colors, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
		Padding: gui.NewPadding(4, 10, 4, 10), A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: b.Says},
		Content: []gui.View{Small(b.Label, ink)},
		OnClick: func(ctx gui.EventCtx) {
			b.Do(ctx.Window)
			ctx.Consume()
		},
	})
}

// Strip is a bar across the width of what it belongs to.
func Strip(id string, c *Colors, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(5, 10, 5, 10), Spacing: gui.SpacingPx(6),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})
}

// Rule is a line between two parts of a column.
func Rule(c *Colors) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: 1, Color: c.Border, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
	})
}
