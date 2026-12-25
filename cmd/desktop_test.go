//go:build !headless

package cmd

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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

// Quitting without a window that closes, which only macOS has, asks once and beside the
// main thread, and not at all when nothing is lost or the main window is gone.
func TestWailsDesktop_MayQuit(t *testing.T) {
	const text = "Roll back shop to revision 1 is not done."
	nothing, helm := func() string { return "" }, func() string { return text }
	for _, tc := range []struct {
		name     string
		ended    bool
		halfDone func() string
		agrees   bool
		may      bool
		asked    bool
	}{
		{name: "nothing is at work", halfDone: nothing, may: true},
		{name: "the user stays", halfDone: helm, asked: true},
		{name: "the user quits", halfDone: helm, agrees: true, asked: true},
		{name: "the window is closed, or a signal came", halfDone: helm, ended: true, may: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := &wailsDesktop{ended: tc.ended}
				var asked, quits atomic.Int32
				testza.AssertEqual(t, tc.may, d.mayQuit(tc.halfDone, func(got string) bool {
					time.Sleep(time.Minute)
					testza.AssertEqual(t, text, got)
					asked.Add(1)
					return tc.agrees
				}, func() {
					quits.Add(1)
					testza.AssertTrue(t, d.mayQuit(tc.halfDone, nil, nil), "it asks again")
				}))
				testza.AssertEqual(t, int32(0), asked.Load(), "it waits for the user")
				time.Sleep(2 * time.Minute)
				testza.AssertEqual(t, tc.asked, asked.Load() == 1)
				testza.AssertEqual(t, tc.agrees, quits.Load() == 1)
			})
		})
	}
}
