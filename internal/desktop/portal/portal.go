// Package portal has the file dialogs of the XDG desktop portal, and the
// downloads folder for where there are none. Both desktop apps use it.
package portal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrUnavailable: there is no portal with a file chooser here.
var ErrUnavailable = errors.New("no XDG desktop portal file chooser")

// Filter is a kind of file to choose from.
type Filter struct {
	Name     string
	Patterns []string // globs
}

// OpenFile has the user choose a file, and returns its path, "" if they
// cancelled, or an error wrapping ErrUnavailable. It waits for them until ctx
// ends.
func OpenFile(ctx context.Context, title string, filter Filter) (string, error) {
	return openFile(ctx, title, filter)
}

// SaveFile is OpenFile for a file to write. It leaves confirming an overwrite
// to the portal backend, which asks itself (the GTK, GNOME and KDE backends all
// do).
func SaveFile(ctx context.Context, title, suggestedName string) (string, error) {
	return saveFile(ctx, title, suggestedName)
}

// ReserveDownload creates an empty file for name in dir under a name that is
// not taken yet, so nothing existing is overwritten.
func ReserveDownload(dir, name string) (string, error) {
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
