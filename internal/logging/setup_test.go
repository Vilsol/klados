package logging

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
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
