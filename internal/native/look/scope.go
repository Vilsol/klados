package look

import "github.com/go-gui-org/go-gui/gui"

// Scope is how a part of the window is drawn that is not as the rest of it: a Theme, with
// the sizes of the user or, whatever these are, klados' own.
//
// It holds while the views of the part are made. What is asked for later, as a canvas is
// drawn or an event comes, is that of the window: a widget that can be in a Scope asks for
// sizes and colours in its View.
type Scope struct {
	Dark bool
	// Text is a size of the settings.
	Text int
	Own  Own
	// Usual: klados' own sizes.
	Usual bool
}

// drawnIn are the last themes of a Scope with the user's sizes, and with klados': one takes
// a while to make, and the same is asked for in each frame.
var drawnIn [2]struct {
	in    Scope
	sizes string
	theme gui.Theme
}

func (s Scope) theme() gui.Theme {
	last, sizes := &drawnIn[0], ownSizes
	if s.Usual {
		last, sizes = &drawnIn[1], ""
	}
	if last.in != s || last.sizes != sizes || last.theme.Name == "" {
		last.in, last.sizes, last.theme = s, sizes, Theme(s.Dark, s.Text, s.Own)
	}
	return last.theme
}

// View is what build makes, which may be made only then: a view has its sizes from the time
// at which it is made.
func (s Scope) View(build func(*gui.Window) gui.View) gui.View { return scoped{s, build} }

type scoped struct {
	Scope
	build func(*gui.Window) gui.View
}

func (s scoped) GenerateLayout(w *gui.Window) gui.Layout {
	defer func(was bool) { usual = was }(usual)
	usual = s.Usual
	return gui.GenerateViewLayout(gui.Themed(s.theme(), s.build), w)
}
