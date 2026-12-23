package look

import "github.com/go-gui-org/go-gui/gui"

// Scroller is what l scrolls up and down in, l itself or something around it.
func Scroller(l *gui.Layout) *gui.Layout {
	for ; l != nil; l = l.Parent {
		if s := l.Shape; s.Scrollable && s.ScrollMode != gui.ScrollHorizontalOnly {
			return l
		}
	}
	return nil
}

// RevealFocus scrolls to what got the keyboard in panel, if that is out of sight: the
// toolkit does not. What scrolls by itself inside the panel sees to its own
// parts. last is what had the keyboard when it was called before.
func RevealFocus(w *gui.Window, panel *gui.Layout, last *string) {
	focus := w.FocusID()
	if focus == *last {
		return
	}
	*last = focus
	around := Scroller(panel.Parent)
	to, in := panel.FindByID(focus)
	if !in || around == nil {
		return
	}
	for up := Scroller(to.Parent); up != nil && up != around; up = Scroller(up.Parent) {
		to = up
	}
	const room = 4 // for the line around it
	s, v := to.Shape, around.Shape
	above, below := v.Y+v.Padding.Top+room-s.Y, s.Y+s.Height+room-(v.Y+v.Height-v.Padding.Bottom)
	if by := min(below, -above); below > 0 && by > 0 {
		w.QueueCommand(func(w *gui.Window) { w.ScrollVerticalBy(v.ID, -by) })
	} else if by := min(above, -below); above > 0 && by > 0 {
		w.QueueCommand(func(w *gui.Window) { w.ScrollVerticalBy(v.ID, by) })
	}
}
