package look

import "github.com/go-gui-org/go-gui/gui"

// Field is how a line to type into looks, without what it is for; small is one in a bar.
func Field(c *Colors, small bool) gui.InputCfg {
	size, y, x, radius := FieldText, FieldPadY, FieldPadX, FieldRadius
	if small {
		size, y, x, radius = SmallFieldText, SmallFieldPadY, SmallFieldPadX, SmallFieldRadius
	}
	return gui.InputCfg{
		TextStyle: PlainStyle(c.Fg, size.Set()), PlaceholderStyle: PlainStyle(c.Muted, size.Set()), Padding: Pad(y, x), Radius: radius.Radius(),
		Colors: gui.ColorSet{Base: c.Bg, Border: c.Border, BorderFocus: c.Accent},
	}
}
