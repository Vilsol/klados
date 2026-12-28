package look

import "github.com/go-gui-org/go-gui/gui"

// Field is how a line to type into looks, without what it is for; small is one in a bar.
func Field(c *Colors, small bool) gui.InputCfg {
	size, y, x, radius, border := FieldText, FieldPadY, FieldPadX, FieldRadius, FieldBorder
	if small {
		size, y, x, radius, border = SmallFieldText, SmallFieldPadY, SmallFieldPadX, SmallFieldRadius, SmallFieldBorder
	}
	return gui.InputCfg{
		TextStyle: PlainStyle(c.Fg, size.Set()), PlaceholderStyle: PlainStyle(c.Muted, size.Set()), Padding: Pad(y, x), Radius: radius.Radius(), SizeBorder: border.Border(),
		Colors: gui.ColorSet{Base: c.Bg, Hover: c.Bg, Focus: c.Bg, Click: c.Bg, Border: c.Border, BorderFocus: c.Accent},
	}
}

// Typed is cfg with the look of a Field. What it says of its text and colours stays.
func Typed(c *Colors, small bool, cfg gui.InputCfg) gui.InputCfg {
	f := Field(c, small)
	cfg.Padding, cfg.Radius, cfg.SizeBorder = f.Padding, f.Radius, f.SizeBorder
	if cfg.TextStyle == (gui.TextStyle{}) {
		cfg.TextStyle, cfg.PlaceholderStyle = f.TextStyle, f.PlaceholderStyle
	}
	if cfg.Colors == (gui.ColorSet{}) {
		cfg.Colors = f.Colors
	}
	return cfg
}
