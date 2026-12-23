//go:build !linux && !headless

package cmd

import "context"

func gtkFileChooserUsable(context.Context) bool { return true }

// The macOS and Windows save panels confirm overwriting on their own.
func (d *wailsDesktop) nativeSaveFile(_, suggestedName string) (string, error) {
	return d.app.Dialog.SaveFile().
		SetFilename(suggestedName).
		CanCreateDirectories(true).
		PromptForSingleSelection()
}
