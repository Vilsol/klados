package ui

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The packages under internal/ui, with everything they and their tests
// import, have no toolkit in them: not go-gui, nor the native module that
// draws with it, nor Wails.
//
// This package has no testenv: the go command needs the real module cache,
// and nothing here writes a file.
func TestToolkitFree(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-test", "./...").Output()
	testza.AssertNoError(t, err)
	deps := strings.Fields(string(out))
	testza.AssertContains(t, deps, "github.com/Vilsol/klados/internal/ui/boot")
	for _, dep := range deps {
		for _, toolkit := range []string{"github.com/go-gui-org/", "github.com/Vilsol/go-gui", "github.com/Vilsol/klados/internal/native", "github.com/wailsapp/"} {
			testza.AssertFalse(t, strings.HasPrefix(dep, toolkit), "internal/ui depends on %s", dep)
		}
	}
}
