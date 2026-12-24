//go:build !headless

package cmd

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/session"
)

type place [4]int

func (p place) Size() (int, int)     { return p[0], p[1] }
func (p place) Position() (int, int) { return p[2], p[3] }

// Wails has no size for a window that is closed, as it is when the session ends
// while klados is quitting.
func TestSaveGeometry_NotOfAClosedWindow(t *testing.T) {
	sess, err := session.Load()
	testza.AssertNoError(t, err)
	want := session.WindowState{X: 10, Y: 20, Width: 1280, Height: 800}
	for _, p := range []place{{1280, 800, 10, 20}, {}} {
		saveGeometry(p, sess)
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
