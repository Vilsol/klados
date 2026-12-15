package main

import (
	"github.com/go-gui-org/go-gui/gui"
)

// installSchema wires completion and validation for the open object's kind.
func (a *App) installSchema(w *gui.Window, k kindInfo, s map[string]any) {
	a.schema = "schema: " + k.Kind
}
