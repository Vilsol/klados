//go:build !headless

package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/server"
)

// File dialogs try the XDG desktop portal first (Linux), then the in-process
// GTK chooser only when GTK can open one without aborting the app, then a
// non-dialog fallback. On macOS and Windows the platform dialog is used.

type fileFilter struct {
	name     string
	patterns []string
}

func (d *wailsDesktop) openFile(title string, filter fileFilter) (string, error) {
	path, err := portalOpenFile(title, filter)
	if !errors.Is(err, errPortalUnavailable) {
		return path, err
	}
	slox.Debug(d.ctx, "file chooser portal unavailable", "error", err)
	if !gtkFileChooserUsable(d.ctx) {
		return "", server.ErrNoFileDialog
	}
	return d.app.Dialog.OpenFile().
		SetTitle(title).
		AddFilter(filter.name, strings.Join(filter.patterns, ";")).
		PromptForSingleSelection()
}

// SaveFile returns where to save. Every dialog it may show asks before
// replacing an existing file; without any dialog it picks a new name in the
// downloads folder, which the caller reports back to the user.
func (d *wailsDesktop) SaveFile(suggestedName string) (string, error) {
	const title = "Save File"
	path, err := portalSaveFile(title, suggestedName)
	if !errors.Is(err, errPortalUnavailable) {
		return path, err
	}
	slox.Debug(d.ctx, "file chooser portal unavailable", "error", err)
	if gtkFileChooserUsable(d.ctx) {
		return d.nativeSaveFile(title, suggestedName)
	}
	path, err = reserveDownload(xdg.UserDirs.Download, suggestedName)
	if err != nil {
		return "", err
	}
	slox.Warn(d.ctx, "no file dialog available, saving into the downloads folder", "path", path)
	return path, nil
}

// reserveDownload creates an empty file for name in dir under a name that is
// not taken yet, so nothing existing is overwritten.
func reserveDownload(dir, name string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name = filepath.Base(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		candidate := name
		if i > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		path := filepath.Join(dir, candidate)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return path, f.Close()
	}
	return "", fmt.Errorf("no free file name for %s in %s", name, dir)
}
