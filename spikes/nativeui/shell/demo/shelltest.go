package main

import "github.com/go-gui-org/go-gui/gui"

// shellTest runs the scripted SHELLTEST measurements (SHELLTEST=1).
type shellTest struct {
	d  *demo
	on bool
}

func newShellTest(d *demo) *shellTest { return &shellTest{d: d} }

func (t *shellTest) presented(w *gui.Window) {}

// listFirst is the scroll position the test sets for a list page, or -1.
func (t *shellTest) listFirst(*listPage) int { return -1 }
