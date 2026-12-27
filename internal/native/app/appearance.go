package app

import (
	"cmp"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/ui/prefs"
)

var minText, maxText = prefs.TextSizes[0], prefs.TextSizes[1]

// theme is "system", "light" or "dark".
func (a *App) theme() string { return cmp.Or(a.b.Settings("").Theme, "system") }

func (a *App) textSize() int {
	return min(max(cmp.Or(a.b.Settings("").FontSize, look.UsualSize), minText), maxText)
}

// dress gives the window its text size and its colours, those of the cluster on
// screen if that has its own.
func (a *App) dress(w *gui.Window) {
	size, own := a.textSize(), a.ownColors()
	look.SetSizes(a.ownSizes())
	light, dark := look.Theme(false, size, own), look.Theme(true, size, own)
	switch a.theme() {
	case "light":
		w.SetTheme(light)
	case "dark":
		w.SetTheme(dark)
	default:
		w.FollowSystemAppearance(light, dark)
	}
	if a.sh != nil {
		a.sh.SetRowHeights(look.Room(list.RowHeight), look.Room(list.CompactRowHeight))
	}
	for _, p := range a.popped {
		if p.w != nil {
			p.w.SetTheme(w.Theme())
			p.redraw()
		}
	}
}

func (a *App) ownColors() look.Own {
	set := a.b.Settings("")
	if a.sh != nil {
		set = a.b.Settings(a.sh.Place().Context)
	}
	own := look.Own{Accent: set.AccentColor}
	if s := set.ContainerStateColors; s != nil {
		own.Creating, own.Starting, own.Healthy = s.Creating, s.Starting, s.Healthy
	}
	return own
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
