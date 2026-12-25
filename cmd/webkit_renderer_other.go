//go:build !linux && !headless

package cmd

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func configureWebKitRenderer(context.Context) (confirm, exit func()) {
	return func() {}, func() {}
}

func followPage(context.Context, *application.WebviewWindow, func() bool) {}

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
