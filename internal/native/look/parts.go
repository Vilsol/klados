package look

import "github.com/go-gui-org/go-gui/gui"

// Tick is a box to tick with its words, in a bar.
func Tick(id, label, says string, ink gui.Color, on bool, set func(w *gui.Window, on bool)) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.NewPadding(0, SpaceM.Px(), 0, 0), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Checkbox(gui.CheckboxCfg{
			ID: id, Label: label, Selected: on, TextStyleLabel: PlainStyle(ink, TextSmall.Set()), A11YCfg: gui.A11YCfg{A11YLabel: says},
			Size: gui.SomeF(CheckSize.Px()), Radius: CheckRadius.Radius(), SizeBorder: CheckBorder.Border(),
			OnClick: func(ctx gui.EventCtx) {
				ctx.Consume()
				set(ctx.Window, !on)
			},
		})},
	})
}

// Wrapped is a text of several lines, no wider than width as at the usual text size, 0
// for as wide as there is room.
func Wrapped(text string, c gui.Color, size, width float32, align gui.TextAlignment) gui.View {
	style := PlainStyle(c, size)
	style.Align = align
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: Px(width), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}
