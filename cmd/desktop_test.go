//go:build !headless

package cmd

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The WindowClosing hook cannot distinguish a pop-in (we close the window) from
// the user clicking the X (the tab should go away). ClosePanelWindow marks the
// former; the hook consumes the mark.
func TestWailsDesktop_CloseSuppression(t *testing.T) {
	t.Run("unmarked close emits", func(t *testing.T) {
		d := &wailsDesktop{}
		testza.AssertFalse(t, d.consumeSuppressed("panel-1"))
	})

	t.Run("marked close is suppressed exactly once", func(t *testing.T) {
		d := &wailsDesktop{}
		d.suppressClose("panel-1")
		testza.AssertTrue(t, d.consumeSuppressed("panel-1"))
		// Popping out again and closing by hand must still take the tab down.
		testza.AssertFalse(t, d.consumeSuppressed("panel-1"))
	})

	t.Run("marks are per panel", func(t *testing.T) {
		d := &wailsDesktop{}
		d.suppressClose("panel-1")
		testza.AssertFalse(t, d.consumeSuppressed("panel-2"))
		testza.AssertTrue(t, d.consumeSuppressed("panel-1"))
	})
}
