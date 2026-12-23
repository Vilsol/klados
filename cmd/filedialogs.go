//go:build !headless

package cmd

import (
	"errors"
	"strings"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/desktop/portal"
	"github.com/Vilsol/klados/internal/server"
)

// File dialogs try the XDG desktop portal first (Linux), then the in-process
// GTK chooser only when GTK can open one without aborting the app, then a
// non-dialog fallback. On macOS and Windows the platform dialog is used.

func (d *wailsDesktop) openFile(title string, filter portal.Filter) (string, error) {
	path, err := portal.OpenFile(d.ctx, title, filter)
	if !errors.Is(err, portal.ErrUnavailable) {
		return path, err
	}
	slox.Debug(d.ctx, "file chooser portal unavailable", "error", err)
	if !gtkFileChooserUsable(d.ctx) {
		return "", server.ErrNoFileDialog
	}
	return d.app.Dialog.OpenFile().
		SetTitle(title).
		AddFilter(filter.Name, strings.Join(filter.Patterns, ";")).
		PromptForSingleSelection()
}

// SaveFile returns where to save. Every dialog it may show asks before
// replacing an existing file; without any dialog it picks a new name in the
// downloads folder, which the caller reports back to the user.
func (d *wailsDesktop) SaveFile(suggestedName string) (string, error) {
	const title = "Save File"
	path, err := portal.SaveFile(d.ctx, title, suggestedName)
	if !errors.Is(err, portal.ErrUnavailable) {
		return path, err
	}
	slox.Debug(d.ctx, "file chooser portal unavailable", "error", err)
	if gtkFileChooserUsable(d.ctx) {
		return d.nativeSaveFile(title, suggestedName)
	}
	path, err = portal.ReserveDownload(xdg.UserDirs.Download, suggestedName)
	if err != nil {
		return "", err
	}
	slox.Warn(d.ctx, "no file dialog available, saving into the downloads folder", "path", path)
	return path, nil
}
