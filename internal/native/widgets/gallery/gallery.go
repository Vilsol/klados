// Package gallery shows the components that have sizes of their own (look.Components), each
// in its states: on the page of the settings where the user changes these, and in pictures.
//
// What is shown is drawn by the functions that klados draws it with, and never by a copy:
// it can be pointed at, pressed and typed into, and does nothing else. It is drawn in a
// look.Scope, so a demo is made anew each time, with the theme and the sizes of then.
package gallery

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// Demo is a component in one state.
type Demo struct {
	// State is what the user reads above it, "" for nothing.
	State string
	View  gui.View
}

// Stand is where the demos of a component are made.
type Stand struct {
	*gui.Window
	// Width is all that there is, for what takes it; the others are beside each other.
	Width float32
	shelf *Shelf
}

var all = map[string]func(Stand) []Demo{}

// Register says how a component is shown, by its ID in look.
func Register(component string, demos func(Stand) []Demo) {
	if all[component] != nil {
		panic("two galleries of " + component)
	}
	all[component] = demos
}

// Has says whether a component can be shown.
func Has(component string) bool { return all[component] != nil }

// Shelf shows the demos of one component after another in a window. What these need from
// one frame to the next, and what the user did to them, it keeps for as long as they are
// shown.
type Shelf struct {
	of   string
	kept map[string]any
	ends []func()
}

// Of are the demos of a component, none if nothing is registered for it.
func (s *Shelf) Of(component string, w *gui.Window, width float32) []Demo {
	if s.of != component {
		s.Close()
		s.of, s.kept = component, map[string]any{}
	}
	if demos := all[component]; demos != nil {
		return demos(Stand{w, width, s})
	}
	return nil
}

// Close forgets what was shown, and ends what it does by itself.
func (s *Shelf) Close() {
	for _, end := range s.ends {
		end()
	}
	*s = Shelf{}
}

// keep is what a demo needs from one frame to the next, by a name of its own. What build
// returns with it ends it, nil if there is nothing to end.
func keep[T any](at Stand, name string, build func() (T, func())) T {
	if v, ok := at.shelf.kept[name]; ok {
		return v.(T)
	}
	v, end := build()
	if at.shelf.kept[name] = v; end != nil {
		at.shelf.ends = append(at.shelf.ends, end)
	}
	return v
}

const id = "gallery:"

func nothing(*gui.Window) {}

func button(b look.Button) gui.View {
	b.ID, b.Do = id+"button-"+b.ID, nothing
	return b.View(look.Current())
}

// wide is a component across the width that it is given.
func wide(width float32, view gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{view}})
}
