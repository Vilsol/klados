//go:build !linux && !headless

package cmd

import (
	"context"
	"errors"
)

var errPortalUnavailable = errors.New("no XDG desktop portal on this platform")

func portalOpenFile(string, fileFilter) (string, error) { return "", errPortalUnavailable }

func portalSaveFile(string, string) (string, error) { return "", errPortalUnavailable }

func gtkFileChooserUsable(context.Context) bool { return true }

// The macOS and Windows save panels confirm overwriting on their own.
func (d *wailsDesktop) nativeSaveFile(_, suggestedName string) (string, error) {
	return d.app.Dialog.SaveFile().
		SetFilename(suggestedName).
		CanCreateDirectories(true).
		PromptForSingleSelection()
}
