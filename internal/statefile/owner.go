package statefile

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// Owner is the right to write files that several klados on one computer, or on
// one network home, use. It is a lock on a file beside each, so the system lets
// go of it with the process, however that ends. The lock files are never removed:
// whoever holds a removed one would not see who holds the next.
type Owner struct{ files []*flock.Flock }

// ErrOwned: another process has the files.
var ErrOwned = errors.New("another klados on this computer has it")

// Own makes this process the owner of all the lock files, or says that another one
// has one of them (ErrOwned). Any other error is of a system that cannot tell.
func Own(locks ...string) (*Owner, error) {
	o := &Owner{}
	for _, path := range locks {
		file := flock.New(path, flock.SetPermissions(0o600))
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			var ok bool
			if ok, err = file.TryLock(); err == nil && !ok {
				err = ErrOwned
			}
		}
		if err != nil {
			o.Release()
			return nil, err
		}
		o.files = append(o.files, file)
	}
	return o, nil
}

// Release lets the next one have them.
func (o *Owner) Release() {
	if o == nil {
		return
	}
	for _, f := range o.files {
		_ = f.Close()
	}
}
