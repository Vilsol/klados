// Package statefile writes klados' own state files so that a crash or full
// disk never leaves a truncated file behind.
package statefile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"
)

// beforeWrite, when set, runs before every Write (SetBeforeWrite).
var beforeWrite atomic.Pointer[func(path string)]

// SetBeforeWrite makes every Write call fn first, with the path it is about
// to replace; nil removes it. For tests that cut a run short between two
// writes, as a crash would.
func SetBeforeWrite(fn func(path string)) {
	if fn == nil {
		beforeWrite.Store(nil)
		return
	}
	beforeWrite.Store(&fn)
}

// Write replaces path with data via a synced temp file and a rename, so
// readers see either the old or the new content, never a partial file.
func Write(path string, data []byte, perm os.FileMode) error {
	if fn := beforeWrite.Load(); fn != nil {
		(*fn)(path)
	}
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

// Mode is the permission bits of the file at path, or perm when it does not
// exist: a rewrite keeps the mode the user gave the file.
func Mode(path string, perm os.FileMode) os.FileMode {
	if fi, err := os.Stat(path); err == nil {
		return fi.Mode().Perm()
	}
	return perm
}

// Backup copies data, the current content of path, to path.bak before a
// rewrite that older versions cannot read. A backup is never overwritten:
// when path.bak holds other content, or cannot be read, the copy goes to
// path.bak.2, .3, ...; one that already holds data is reused.
func Backup(path string, data []byte) (string, error) {
	var unreadable error
	for n := 1; n <= 100; n++ {
		p := path + ".bak"
		if n > 1 {
			p += "." + strconv.Itoa(n)
		}
		existing, err := os.ReadFile(p)
		if err == nil {
			if bytes.Equal(existing, data) {
				return p, nil
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			unreadable = err
			continue
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(p)
			return "", err
		}
		return p, nil
	}
	if unreadable != nil {
		return "", fmt.Errorf("%s: no backup name free among 100: %w", path, unreadable)
	}
	return "", fmt.Errorf("%s has 100 backups already", path)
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
