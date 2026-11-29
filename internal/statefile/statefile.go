// Package statefile writes klados' own state files so that a crash or full
// disk never leaves a truncated file behind.
package statefile

import (
	"os"
	"path/filepath"
	"time"
)

// Write replaces path with data via a synced temp file and a rename, so
// readers see either the old or the new content, never a partial file.
func Write(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// SetAside renames an unreadable file to <path>.corrupt-<UTC timestamp> so a
// fresh file can take its place without destroying what was there.
func SetAside(path string) (string, error) {
	aside := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := os.Rename(path, aside); err != nil {
		return "", err
	}
	return aside, nil
}
