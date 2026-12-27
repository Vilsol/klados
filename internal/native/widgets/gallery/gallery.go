// Package gallery shows the components that have sizes of their own (look.Components), each
// in its states: on the page of the settings where the user changes these, and in pictures.
//
// What is shown is drawn by the functions that klados draws it with, and never by a copy:
// it can be pointed at, pressed and typed into, and does nothing else. It is drawn in a
// look.Scope, so a demo is made anew each time, with the theme and the sizes of then.
package gallery

import "github.com/go-gui-org/go-gui/gui"

// Demo is a component in one state.
type Demo struct {
	// State is what the user reads above it, "" for nothing.
	State string
	View  gui.View
}

var all = map[string]func(w *gui.Window, width float32) []Demo{}

// Register says how a component is shown, by its ID in look. One that takes all the width
// that there is gets width; the others are beside each other.
func Register(component string, demos func(w *gui.Window, width float32) []Demo) {
	if all[component] != nil {
		panic("two galleries of " + component)
	}
	all[component] = demos
}

// Of are the demos of a component, none if nothing is registered for it.
func Of(component string, w *gui.Window, width float32) []Demo {
	if demos := all[component]; demos != nil {
		return demos(w, width)
	}
	return nil
}
