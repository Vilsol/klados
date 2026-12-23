package app

import (
	"cmp"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/session"
)

// The text sizes of the settings page of the desktop app, in pixels.
const minText, maxText = 10, 24

// theme is "system", "light" or "dark": what was chosen here, or in the
// settings.
func (a *App) theme() (name string) {
	a.svc.Session.Read(func(s *session.Session) { name = s.Theme })
	return cmp.Or(name, a.b.Settings("").Theme, "system")
}

func (a *App) textSize() (px int) {
	a.svc.Session.Read(func(s *session.Session) { px = s.FontSize })
	return min(max(cmp.Or(px, a.b.Settings("").FontSize, look.UsualSize), minText), maxText)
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
	for _, p := range a.popped {
		if p.w != nil {
			p.w.SetTheme(w.Theme())
			p.redraw()
		}
	}
}

// setTheme and setTextSize hold in this client from now on. What the settings
// say too is not kept, so that it follows them.
func (a *App) setTheme(w *gui.Window, name string) {
	if name == cmp.Or(a.b.Settings("").Theme, "system") {
		name = ""
	}
	a.svc.Session.Update(func(s *session.Session) { s.Theme = name })
	a.dress(w)
}

func (a *App) setTextSize(w *gui.Window, px int) {
	a.svc.Session.Update(func(s *session.Session) { s.FontSize = px })
	a.dress(w)
	a.sh.Say("The text is " + strconv.Itoa(a.textSize()) + " pixels now")
}
