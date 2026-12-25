//go:build !linux && !headless

package cmd

import (
	"context"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func configureWebKitRenderer(context.Context) (confirm, exit func()) {
	return func() {}, func() {}
}

// followPage has the user asked before the window closes if klados would leave something half done with it. halfDone
// says what, and is nil for a window that is not the main one.
func followPage(_ context.Context, win *application.WebviewWindow, _ func() bool, halfDone func() string) {
	if halfDone == nil {
		return
	}
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if text := halfDone(); text != "" && !asksToQuit(win, text) {
			e.Cancel()
		}
	})
}

var asking atomic.Bool

// asksToQuit has the user agree in a dialog of the system. It says no while it is asking. Windows has no other buttons
// than these for a question, and Wails knows them by their names.
func asksToQuit(_ *application.WebviewWindow, text string) bool {
	if !asking.CompareAndSwap(false, true) {
		return false
	}
	defer asking.Store(false)
	answer := make(chan bool, 1)
	d := application.Get().Dialog.Question().SetTitle(quitTitle).SetMessage(text)
	d.AddButton("Yes").OnClick(func() { answer <- true })
	d.AddButton("No").SetAsDefault().OnClick(func() { answer <- false })
	d.Show()
	return <-answer
}

// screensOf are the screens on which klados can place a window.
func screensOf(app *application.App) []application.Rect {
	var screens []application.Rect
	for _, s := range app.Screen.GetAll() {
		screens = append(screens, s.Bounds)
	}
	return screens
}

func openURL(app *application.App, url string) error {
	return app.Browser.OpenURL(url)
}

func showFile(app *application.App, path string) error {
	return app.Env.OpenFileManager(path, true)
}
