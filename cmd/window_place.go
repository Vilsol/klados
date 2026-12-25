//go:build !headless

package cmd

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/Vilsol/klados/internal/session"
)

// titleBar is how much of the title bar of a window has to be on a screen: enough to
// drag it by.
var titleBar = application.Size{Width: 100, Height: 16}

// reachable reports whether the user could take hold of a window that is at a place.
func reachable(at application.Rect, screens []application.Rect) bool {
	bar := application.Rect{X: at.X, Y: at.Y, Width: at.Width, Height: 2 * titleBar.Height}
	for _, s := range screens {
		if on := bar.Intersect(s); on.Width >= min(titleBar.Width, at.Width) && on.Height >= titleBar.Height {
			return true
		}
	}
	return false
}

// largest is how far a window can be sized on Linux. X11 knows no longer side than 32767.
const largest = 16384

// fillsAny has win fill any screen: without a limit of ours, Wails takes the size of the
// screen that is the first when it makes the window, on Linux. That is good for how large
// it opens, but the window could then not fill a larger screen beside it.
func fillsAny(win *application.WebviewWindow) {
	if runtime.GOOS == "linux" {
		win.SetMaxSize(largest, largest)
	}
}

// defaultSize is that of a new session.
var defaultSize = application.Size{Width: 1280, Height: 800}

// openedSize is how large a window opens that was saved. An older klados saved what
// Windows says of a minimised one, which is a strip.
func openedSize(saved session.WindowState) application.Size {
	if saved.Width < 200 || saved.Height < 100 {
		return defaultSize
	}
	return application.Size{Width: saved.Width, Height: saved.Height}
}

// openedAt is where a window opens that was saved. ok is false if that is not known, or
// on none of the screens.
func openedAt(saved session.WindowState, screens []application.Rect) (x, y int, ok bool) {
	size := openedSize(saved)
	at := application.Rect{X: saved.X, Y: saved.Y, Width: size.Width, Height: size.Height}
	return saved.X, saved.Y, saved.Placed && reachable(at, screens)
}

// shownWindow is a window, as far as its place goes.
type shownWindow interface {
	Bounds() application.Rect
	IsMinimised() bool
	IsMaximised() bool
	IsFullscreen() bool
}

// placeOf is what the session keeps of a window that was opened with saved. The place
// and the size in it are those that the window has when it is not maximised. One that
// is minimised or full-screen, or closed already, changes nothing. screens is empty
// where the system alone decides on places (screensOf).
func placeOf(win shownWindow, saved session.WindowState, screens []application.Rect) session.WindowState {
	now := win.Bounds()
	if now.IsEmpty() {
		return saved
	}
	if win.IsMinimised() || win.IsFullscreen() {
		return saved
	}
	if len(screens) == 0 {
		// Wayland says no place, and a compositor may call maximised what it only tiles.
		saved.Width, saved.Height = now.Width, now.Height
		return saved
	}
	if !win.IsMaximised() {
		return session.WindowState{X: now.X, Y: now.Y, Width: now.Width, Height: now.Height, Placed: true}
	}
	size := openedSize(saved)
	saved.Width, saved.Height, saved.Maximised = size.Width, size.Height, true
	if _, _, ok := openedAt(saved, []application.Rect{now}); !ok {
		// It was moved to this screen before it was maximised.
		saved.X = now.X + (now.Width-size.Width)/2
		saved.Y = now.Y + max(0, (now.Height-size.Height)/2)
		saved.Placed = true
	}
	return saved
}
