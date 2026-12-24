package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/gofrs/flock"
)

// disk is a file that grows up to max and is then set aside as old, in place of
// the one before.
type disk struct {
	path, old string
	// crash is where Go writes when the process crashes (File.crashed).
	crash string
	max   int64
	// lock is held as long as the process lives. Its file is beside the log, since
	// on Windows nobody could read a locked one, and is never removed: whoever holds a
	// removed one would not see who holds the next.
	lock *flock.Flock

	file *os.File
	info os.FileInfo
	// torn: the file does not end with a whole line, as far as is known.
	torn bool
}

// openFree opens the first log that no other process has.
func openFree(dir, name string) (*disk, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for n := 1; n < 10; n++ {
		base := filepath.Join(dir, name)
		if n > 1 {
			base = fmt.Sprintf("%s-%d", base, n)
		}
		lock := flock.New(base+".log.lock", flock.SetPermissions(0o600))
		free, err := lock.TryLock()
		if err != nil {
			_ = lock.Close()
			return nil, err
		}
		if !free {
			_ = lock.Close()
			continue
		}
		d := &disk{path: base + ".log", old: base + ".old.log", crash: base + ".crash.log", max: maxSize, lock: lock}
		if _, err := d.open(); err != nil {
			_ = lock.Close()
			return nil, err
		}
		return d, nil
	}
	return nil, errAllTaken
}

func (d *disk) Write(line []byte) (int, error) {
	at, err := os.Stat(d.path)
	if d.file == nil || err != nil || !os.SameFile(at, d.info) {
		// Somebody removed or replaced it, or it could not be opened before.
		if at, err = d.open(); err != nil {
			return 0, err
		}
	}
	if at.Size() > 0 && at.Size()+int64(len(line)) > d.max {
		if err := d.rotate(); err != nil {
			return 0, err
		}
	}
	if d.torn {
		line = append([]byte{'\n'}, line...)
	}
	n, err := d.file.Write(line)
	d.torn = err != nil && (d.torn || n > 0)
	return n, err
}

func (d *disk) open() (os.FileInfo, error) {
	d.letGo()
	if at, err := os.Stat(d.path); err == nil && !at.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", d.path) // opening a pipe would wait for its reader
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(d.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	d.file, d.info = file, info
	// What was there may end in the middle of a line. If not, an empty line between
	// two runs does no harm.
	d.torn = info.Size() > 0
	d.catchCrash()
	return info, nil
}

func (d *disk) catchCrash() {
	file, err := os.OpenFile(d.crash, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = debug.SetCrashOutput(file, debug.CrashOptions{}) // it has a copy of its own
	_ = file.Close()
}

func (d *disk) rotate() error {
	d.letGo()
	if err := os.Rename(d.path, d.old); err != nil {
		// A folder that cannot be written, or on Windows a program that has the old file
		// open. That the file stays small comes first.
		if err := os.Truncate(d.path, 0); err != nil {
			return err
		}
	}
	_, err := d.open()
	return err
}

func (d *disk) letGo() {
	if d.file == nil {
		return
	}
	_ = d.file.Close()
	d.file = nil
}

// Close keeps the crash output, as klados may still crash while it ends.
func (d *disk) Close() error {
	if d.file == nil {
		return d.lock.Close()
	}
	err := d.file.Close()
	d.file = nil
	_ = d.lock.Close()
	return err
}
