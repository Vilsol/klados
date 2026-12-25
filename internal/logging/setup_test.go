package logging

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
)

func TestSetup_SaysThatALevelIsUnknown(t *testing.T) {
	stderr := os.Stderr
	defer func() { os.Stderr = stderr }()
	for level, warns := range map[string]bool{"": false, "Warn": false, "verbose": true} {
		out, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		testza.AssertNoError(t, err)
		os.Stderr = out
		t.Setenv("KLADOS_LOG_LEVEL", level)
		Setup()
		_ = out.Close()
		said, err := os.ReadFile(out.Name())
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, warns, len(said) > 0, level)
	}
}

// A container's log and a file are read later, and by programs.
func TestSetup_WithoutATerminalHasDatesAndNoColours(t *testing.T) {
	stderr := os.Stderr
	defer func() { os.Stderr = stderr }()
	out, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	testza.AssertNoError(t, err)
	os.Stderr = out
	slox.Info(Setup(), "hello", "to", "you")
	testza.AssertNoError(t, out.Close())
	said, err := os.ReadFile(out.Name())
	testza.AssertNoError(t, err)
	testza.AssertRegexp(t, `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}(Z|[+-]\d\d:\d\d) INF .*hello to=you\n$`, string(said))
}
