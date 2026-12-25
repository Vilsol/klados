//go:build !headless

package cmd

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/Vilsol/klados/internal/session"
)

// Wails has no size for a window that is closed, as it is when the session ends
// while klados is quitting.
func TestSavePlace_NotOfAClosedWindow(t *testing.T) {
	sess, err := session.Load()
	testza.AssertNoError(t, err)
	want := session.WindowState{X: 10, Y: 20, Width: 1280, Height: 800, Placed: true}
	for _, w := range []fakeWindow{{at: application.Rect{X: 10, Y: 20, Width: 1280, Height: 800}}, {}} {
		savePlace(w, oneScreen, sess)
		sess.Read(func(s *session.Session) { testza.AssertEqual(t, want, s.Window) })
	}
}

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
