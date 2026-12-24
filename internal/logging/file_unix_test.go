//go:build unix

package logging

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
)

func init() {
	// As GTK does when it gives up.
	childJobs["abort"] = func(context.Context, *File) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGABRT)
		time.Sleep(10 * time.Second)
	}
	// The limit is what a full disk is: a line is written in part, the next not at all.
	childJobs["full"] = func(ctx context.Context, f *File) {
		signal.Ignore(syscall.SIGXFSZ)
		var before syscall.Rlimit
		_ = syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before)
		at, _ := os.Stat(f.Path())
		_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: uint64(at.Size()) + 200, Max: before.Max})
		for range 10 {
			slox.Info(ctx, "while it is full")
		}
		time.Sleep(100 * time.Millisecond)
		_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before)
		slox.Info(ctx, "there is room again")
		f.Close(nil)
	}
}

func TestFile_HasTheCrashOfALibrary(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNotNil(t, inChild(t, dir, "abort").Run())
	_, f := toFile(t, dir)
	f.Close(nil)
	testza.AssertContains(t, read(t, f.Path()), `msg="klados crashed" reason="SIGABRT: abort`)
}

func TestFile_GoesOnAfterAFullDisk(t *testing.T) {
	dir := t.TempDir()
	out, err := inChild(t, dir, "full").CombinedOutput()
	testza.AssertNoError(t, err, string(out))
	file := read(t, filepath.Join(dir, "klados", "klados.log"))
	testza.AssertRegexp(t, `\ntime=\S+ level=INFO msg="there is room again"\n`, file)
	testza.AssertRegexp(t, `\ntime=\S+ level=WARN msg="lines were left out[^\n]* lines=\d\n`, file)
}

func TestDisk_AFolderThatCannotBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := filepath.Join(t.TempDir(), "klados")
	d, err := openFree(dir, "klados")
	testza.AssertNoError(t, err)
	defer func() { _ = d.Close() }()
	d.max = 100
	testza.AssertNoError(t, os.Chmod(dir, 0o500))
	defer func() { _ = os.Chmod(dir, 0o700) }()
	for range 100 {
		_, err := io.WriteString(d, "a line\n")
		testza.AssertNoError(t, err)
	}
	testza.AssertTrue(t, len(read(t, d.path)) <= 100)

	_, err = openFree(dir, "klados-native")
	testza.AssertNotNil(t, err)
}

// Opening a pipe waits for somebody who reads it.
func TestDisk_APipeInItsPlace(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, syscall.Mkfifo(filepath.Join(dir, "klados.log"), 0o600))
	_, err := openFree(dir, "klados")
	testza.AssertNotNil(t, err)
}
