package statefile

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/gofrs/flock"
)

// Owner is the right to write files that several klados on one computer, or on
// one network home, use. It is a lock on a file beside each, so the system lets
// go of it with the process, however that ends. The lock files are never removed
// by klados: whoever holds a removed one does not see who holds the next.
//
// A cleaner may remove one all the same, and a network home may let go of a lock.
// So whoever locks the files writes a mark into them, by which the one before sees
// that they are no longer its own (Check).
type Owner struct {
	paths []string
	lost  chan struct{}

	mu    sync.Mutex
	files []*flock.Flock
	// mark is in all lock files of this process, "" while it has none.
	mark  string
	ended bool
}

// ErrOwned: another process has the files.
var ErrOwned = errors.New("another klados on this computer has it")

// markAt leaves out the byte that is locked, which on Windows nobody else can read.
const markAt = 1

// NewOwner is of nothing until Check.
func NewOwner(locks ...string) *Owner {
	return &Owner{paths: locks, lost: make(chan struct{}, 1)}
}

// Own makes this process the owner of all the lock files, or says that another one
// has one of them (ErrOwned). Any other error is of a system that cannot tell.
func Own(locks ...string) (*Owner, error) {
	o := NewOwner(locks...)
	if _, err := o.Check(); err != nil {
		return nil, err
	}
	return o, nil
}

// Check is for before each write. If the lock files are not this process's, it takes
// all of them, with the errors of Own. The mark is another one than the last time if
// they were not its own in between: somebody else may have written the files.
func (o *Owner) Check() (mark string, err error) {
	if o == nil {
		return "", nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ended {
		return "", ErrOwned
	}
	if o.mark != "" {
		if !slices.ContainsFunc(o.paths, o.taken) {
			return o.mark, nil
		}
		select {
		case o.lost <- struct{}{}:
		default:
		}
	}
	o.letGo()
	mark = rand.Text()
	for _, path := range o.paths {
		if err := o.lock(path, mark); err != nil {
			o.letGo()
			return "", err
		}
	}
	o.mark = mark
	return mark, nil
}

func (o *Owner) lock(path, mark string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file := flock.New(path, flock.SetPermissions(0o600))
	o.files = append(o.files, file)
	if ok, err := file.TryLock(); err != nil {
		return err
	} else if !ok {
		return ErrOwned
	}
	at, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = at.WriteAt([]byte(mark), markAt)
	return errors.Join(err, at.Close())
}

// taken is whether the lock file is gone or has the mark of another process. One
// that cannot be read tells nothing.
func (o *Owner) taken(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer func() { _ = file.Close() }()
	is := make([]byte, len(o.mark))
	n, err := file.ReadAt(is, markAt)
	return (err == nil || errors.Is(err, io.EOF)) && string(is[:n]) != o.mark
}

// Lost says when Check found that the files were no longer this process's.
func (o *Owner) Lost() <-chan struct{} {
	if o == nil {
		return nil
	}
	return o.lost
}

// Release lets the next one have them, for good.
func (o *Owner) Release() {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ended = true
	o.letGo()
}

func (o *Owner) letGo() {
	for _, f := range o.files {
		_ = f.Close()
	}
	o.files, o.mark = nil, ""
}
