package app

import (
	"cmp"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/notices"
	textview "github.com/Vilsol/klados/internal/native/widgets/editor"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/prefs"
)

const setLicences = setID + "licences"

func (a *App) onLicences() bool { return a.prefs.page == prefs.Licences && a.prefs.Query == "" }

// licences is the page of the settings with the licences of what others made.
func (a *App) licences(w *gui.Window, c *look.Colors, head []gui.View) gui.View {
	if a.prefs.licences == nil {
		text := cmp.Or(notices.Text(), "klados is licensed under the Apache License, Version 2.0.\nThis build has no list of the software of others in it. The packages of klados do.")
		a.prefs.licences = textview.New(core.NewSession(text), textview.Options{ID: setLicences, Label: prefs.Licences, Plain: true})
	}
	border := c.Border
	if w.IsFocus(setLicences) {
		border = c.Accent
	}
	return gui.Column(gui.ContainerCfg{
		ID: setBody, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.NewPadding(14, 24, 20, 20), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		Content: append(head, gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFill, Clip: true, Padding: gui.PaddingNone, ColorBorder: border, SizeBorder: gui.BorderPx(1), Content: []gui.View{a.prefs.licences.View(w)},
		})),
	})
}
