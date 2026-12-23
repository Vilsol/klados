package volumebrowser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/gofrs/flock"
)

// sessions tells whether the klados that made a pod still runs, and says so of
// this one. A klados holds a lock on a file named after its session from before
// its first pod to its end, however that comes: the system lets go of the lock
// with the process. The file stays if a pod may have stayed.
type sessions struct {
	dir string
	own string

	mu   sync.Mutex
	held *flock.Flock
}

type fate int

const (
	// unknown: there is no file. The pod is of a klados from before there were
	// any, or of one that keeps its state elsewhere: maybe on another machine
	// whose host and user have the same names.
	unknown fate = iota
	alive
	over
)

func (s *sessions) path(session string) string { return filepath.Join(s.dir, session+".lock") }

func (s *sessions) of(session string) fate {
	if session == "" || session != filepath.Base(session) {
		return unknown // a label is anybody's to write
	}
	// Shared, so that two that ask at once do not take each other for the owner.
	file := flock.New(s.path(session), flock.SetFlag(os.O_RDONLY))
	defer func() { _ = file.Close() }()
	switch free, err := file.TryRLock(); {
	case err != nil:
		return unknown
	case free:
		return over
	}
	return alive
}

func (s *sessions) hold() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held != nil {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	file := flock.New(s.path(s.own), flock.SetPermissions(0o600))
	ok, err := file.TryLock()
	if err == nil && !ok {
		err = errors.New("another process has it")
	}
	if err != nil {
		return fmt.Errorf("locking %s: %w", file.Path(), err)
	}
	s.held = file
	return nil
}

// end lets go of the file, and removes it unless a pod may have stayed.
func (s *sessions) end(podsLeft bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		return
	}
	_ = s.held.Close()
	if !podsLeft {
		_ = os.Remove(s.held.Path())
	}
	s.held = nil
}
