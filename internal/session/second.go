package session

import (
	"path/filepath"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/statefile"
)

// LockFile is what a klados that writes session.json holds (services.LoadState).
func LockFile() string { return filepath.Join(xdg.StateHome, "klados", file+".lock") }

// LoadSecond reads session.json for a klados that runs beside the one that has the
// file: it begins with the same, and nothing of it is saved until TakeOver.
func LoadSecond() (*Session, error) {
	s, err := load(file, true)
	if err != nil {
		return nil, err
	}
	s.path, s.needsBackup, s.writeBlocked = "", false, nil
	s.theirs, err = s.currentLocked()
	return s, err
}

// TakeOver has the session saved from now on, as the other klados has ended. This
// one goes on, so what changed here holds, and what the other one left otherwise.
func (s *Session) TakeOver() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.theirs == nil {
		return nil
	}
	fresh, err := Load()
	if err != nil {
		return err
	}
	if fresh.raw != nil { // else there is no file, or one that could not be read
		theirs, err := fresh.currentLocked()
		if err != nil {
			return err
		}
		mine, err := s.currentLocked()
		if err != nil {
			return err
		}
		merged, err := statefile.Rules{Keys: []string{"id"}}.Merge(s.theirs, mine, theirs)
		if err != nil {
			return err
		}
		if err := s.replaceLocked(merged); err != nil {
			return err
		}
	}
	s.theirs = nil
	s.path, s.needsBackup, s.writeBlocked = fresh.path, fresh.needsBackup, fresh.writeBlocked
	_ = s.saveLocked() // it says so
	return nil
}
