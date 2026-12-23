package list

import (
	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/list"
)

func (l *List) sideWidth() float32 {
	if l.opt.Side == nil {
		return 0
	}
	return l.opt.Side.Width
}

// side has the right end of every row on screen, before the bar to scroll with.
func (l *List) side(bar gui.View) gui.View {
	if l.sideWidth() == 0 {
		return bar
	}
	selected, _ := l.T.Selected()
	var out []gui.View
	l.T.Rows(func(i int, y float32, r *core.Row) {
		if r == nil {
			return
		}
		cfg := gui.ContainerCfg{
			Sizing: gui.FixedFixed, Y: y, Width: l.sideWidth(), Height: l.T.RowHeight(), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
			HAlign: gui.HAlignRight, VAlign: gui.VAlignMiddle, Content: []gui.View{l.opt.Side.Row(r.Key)},
		}
		switch {
		case r.Key.UID == selected.UID && l.focused:
			cfg.Color = l.c.Selected
		case r.Key.UID == selected.UID, l.T.IsPicked(r.Key.UID):
			cfg.Color = l.c.SelectedIdle
		case i == l.T.Hovered():
			cfg.Color = l.c.Hover
		}
		out = append(out, gui.Row(cfg))
	})
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Content: []gui.View{
			gui.Canvas(gui.ContainerCfg{
				ID: l.id("side"), Sizing: gui.FixedFill, Width: l.sideWidth(), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, OnMouseScroll: l.onWheel, Content: out,
			}),
			bar,
		},
	})
}
