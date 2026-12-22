package app

import (
	"fmt"

	"github.com/go-gui-org/go-gui/gui"
)

func (a *App) view(*gui.Window) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Spacing: gui.SpacingPx(0),
		Content: []gui.View{mark(), a.contextList()},
	})
}

// mark is the band that says what this window is. The shell keeps it.
func mark() gui.View {
	theme := gui.CurrentTheme()
	style := theme.TextStyleBody
	style.Color = theme.Cfg.ColorBackground
	return gui.Row(gui.ContainerCfg{
		ID:      "native-preview",
		Sizing:  gui.FillFit,
		Color:   theme.Cfg.ColorWarning,
		Radius:  gui.RadiusPx(0),
		Padding: gui.PadAll(6),
		HAlign:  gui.HAlignCenter,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: Mark, TextStyle: style})},
	})
}

func (a *App) contextList() gui.View {
	theme := gui.CurrentTheme()
	title, muted := theme.TextStyleBody, theme.TextStyleBody
	title.Size *= 1.5
	muted.Color = gui.Hex(0x94a3b8)
	text := func(s string, style gui.TextStyle) gui.View { return gui.Text(gui.TextCfg{Text: s, TextStyle: style}) }

	rows := []gui.View{text("Clusters", title), text(fmt.Sprintf("In the kubeconfigs: %d", len(a.contexts)), muted)}
	for _, c := range a.contexts {
		rows = append(rows, gui.Column(gui.ContainerCfg{
			ID:      "context-" + string(c.ID),
			Sizing:  gui.FillFit,
			Color:   theme.Cfg.ColorPanel,
			Padding: gui.PadAll(12),
			Spacing: gui.SpacingSmall,
			Content: []gui.View{
				text(c.DisplayName, theme.TextStyleBody),
				text(fmt.Sprintf("cluster %s · user %s · %s", c.Cluster, c.User, c.SourcePath), muted),
			},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		ID:         "contexts",
		Sizing:     gui.FillFill,
		Scrollable: true,
		Padding:    gui.PadAll(20),
		Spacing:    gui.SpacingMedium,
		Content:    rows,
	})
}
