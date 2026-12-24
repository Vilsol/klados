package statefile_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	return string(data)
}

// Somebody removes the lock file of the owner, or a network home lets go of the lock
// and another process takes it.
func TestOwner_SeesThatItsLockIsGone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	path := filepath.Join(t.TempDir(), "a.lock")
	first, second := statefile.NewOwner(path), statefile.NewOwner(path)
	mark, err := first.Check()
	testza.AssertNoError(t, err)
	again, err := first.Check()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, mark, again)
	_, err = second.Check()
	testza.AssertErrorIs(t, err, statefile.ErrOwned)
	testza.AssertLen(t, first.Lost(), 0)

	testza.AssertNoError(t, os.Remove(path))
	again, err = first.Check()
	testza.AssertNoError(t, err, "nobody else has it")
	testza.AssertNotEqual(t, mark, again, "but may have had it")
	testza.AssertLen(t, first.Lost(), 1)
	_, err = second.Check()
	testza.AssertErrorIs(t, err, statefile.ErrOwned, "it is locked again")

	testza.AssertNoError(t, os.Remove(path))
	_, err = second.Check()
	testza.AssertNoError(t, err)
	_, err = first.Check()
	testza.AssertErrorIs(t, err, statefile.ErrOwned)
	second.Release()
	_, err = first.Check()
	testza.AssertNoError(t, err)

	// The same file with the mark of another one, as after a lock that was lost.
	testza.AssertNoError(t, os.WriteFile(path, []byte("\x00"+strings.Repeat("A", len(read(t, path))-1)), 0o600))
	before, err := first.Check()
	testza.AssertNoError(t, err)
	testza.AssertContains(t, read(t, path), before)

	first.Release()
	_, err = first.Check()
	testza.AssertErrorIs(t, err, statefile.ErrOwned, "released for good")
	_, err = second.Check()
	testza.AssertErrorIs(t, err, statefile.ErrOwned)
}
