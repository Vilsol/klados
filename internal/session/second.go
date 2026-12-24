package session

import (
	"bytes"
	"encoding/json"
	"errors"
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
		if err := s.mergeLocked(s.theirs, fresh); err != nil {
			return err
		}
	}
	s.theirs = nil
	s.path, s.needsBackup, s.writeBlocked = fresh.path, fresh.needsBackup, fresh.writeBlocked
	_ = s.saveLocked() // it says so
	return nil
}

// SetOwner has each save ask first whether the file is still this klados'. mark is
// what owner.Check gave before the file was read.
func (s *Session) SetOwner(owner *statefile.Owner, mark string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owner, s.mark = owner, mark
}

// askOwnerLocked is as that of config.Config.
func (s *Session) askOwnerLocked() error {
	mark, err := s.owner.Check()
	if err == nil && mark == s.mark {
		return nil
	}
	second := errors.Is(err, statefile.ErrOwned)
	fresh, err := load(file, second)
	if err != nil {
		return err
	}
	if fresh.raw != nil && !bytes.Equal(fresh.raw, s.raw) {
		base := s.raw
		if base == nil {
			if base, err = json.Marshal(defaultSession()); err != nil {
				return err
			}
		}
		if err := s.mergeLocked(base, fresh); err != nil {
			return err
		}
		s.needsBackup, s.writeBlocked = fresh.needsBackup, fresh.writeBlocked
	}
	s.mark = mark
	if !second {
		return nil
	}
	s.path, s.needsBackup, s.writeBlocked = "", false, nil
	s.theirs, err = fresh.currentLocked()
	return err
}

// mergeLocked takes in fresh, which another klados made of base. What was changed
// here holds.
func (s *Session) mergeLocked(base []byte, fresh *Session) error {
	theirs, err := fresh.currentLocked()
	if err != nil {
		return err
	}
	mine, err := s.currentLocked()
	if err != nil {
		return err
	}
	merged, err := statefile.Rules{Keys: []string{"id"}}.Merge(base, mine, theirs)
	if err != nil {
		return err
	}
	if err := s.replaceLocked(merged); err != nil {
		return err
	}
	s.raw = fresh.raw // that much of the file is known here
	return nil
}
