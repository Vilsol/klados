package app

import (
	"cmp"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// The text sizes of the settings page of the desktop app, in pixels.
const minText, maxText = 10, 24

// theme is "system", "light" or "dark".
func (a *App) theme() string { return cmp.Or(a.b.Settings("").Theme, "system") }

func (a *App) textSize() int {
	return min(max(cmp.Or(a.b.Settings("").FontSize, look.UsualSize), minText), maxText)
}

// dress gives the window its colours and its text size.
func (a *App) dress(w *gui.Window) {
	size := a.textSize()
	light, dark := look.Theme(false, size), look.Theme(true, size)
	switch a.theme() {
	case "light":
		w.SetTheme(light)
	case "dark":
		w.SetTheme(dark)
	default:
		w.FollowSystemAppearance(light, dark)
	}
}

func (a *App) setTheme(w *gui.Window, name string) {
	_ = a.b.SaveSetting("", "theme", name)
	a.dress(w)
}

// setTextSize has text of px pixels, 0 for as large as in config.json.
func (a *App) setTextSize(w *gui.Window, px int) {
	if px == 0 {
		a.b.ResetSetting("", "fontSize")
	} else {
		_ = a.b.SaveSetting("", "fontSize", px)
	}
	a.dress(w)
	a.sh.Say("The text is " + strconv.Itoa(a.textSize()) + " pixels now")
}
