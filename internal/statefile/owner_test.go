package statefile_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/statefile"
)

func TestOwn_AllOrNone(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a", "a.lock"), filepath.Join(dir, "b.lock")
	first, err := statefile.Own(b)
	testza.AssertNoError(t, err)
	_, err = statefile.Own(a, b)
	testza.AssertErrorIs(t, err, statefile.ErrOwned)
	other, err := statefile.Own(a)
	testza.AssertNoError(t, err, "one that did not get both holds neither")
	other.Release()
	first.Release()
	both, err := statefile.Own(a, b)
	testza.AssertNoError(t, err)
	both.Release()
}

// What is in the file means nothing. A place where no file can be is no other
// klados.
func TestOwn_AnUnusableLockFile(t *testing.T) {
	dir := t.TempDir()
	junk := filepath.Join(dir, "junk.lock")
	testza.AssertNoError(t, os.WriteFile(junk, []byte("\x00{{ 4711"), 0o600))
	o, err := statefile.Own(junk)
	testza.AssertNoError(t, err)
	o.Release()

	unusable := []string{filepath.Join(dir, "folder.lock"), filepath.Join(junk, "below.lock")}
	testza.AssertNoError(t, os.Mkdir(unusable[0], 0o700))
	if os.Getuid() != 0 {
		closed := filepath.Join(dir, "closed.lock")
		testza.AssertNoError(t, os.WriteFile(closed, nil, 0o000))
		unusable = append(unusable, closed)
	}
	for _, path := range unusable {
		o, err := statefile.Own(junk, path)
		testza.AssertNotNil(t, err, path)
		testza.AssertFalse(t, errors.Is(err, statefile.ErrOwned), path)
		testza.AssertNil(t, o)
	}
	o, err = statefile.Own(junk)
	testza.AssertNoError(t, err, "let go of after each")
	o.Release()
}
