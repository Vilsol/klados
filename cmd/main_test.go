package cmd

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/testenv"
)

// asKlados has the test binary be klados: what the binary does, without building it.
const asKlados = "KLADOS_TEST_IS_KLADOS"

func TestMain(m *testing.M) {
	_ = plugin.SetCompilationCacheDir(os.Getenv("KLADOS_TEST_WASM"))
	if os.Getenv(asKlados) != "" {
		root := newRoot(embed.FS{})
		root.SetOut(os.NewFile(3, "stdout"))
		os.Exit(status(root.Execute()))
	}
	testenv.Main(m)
}

// kladosIn puts a klados into a new folder, and gives that.
func kladosIn(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	testza.AssertNoError(t, err)
	dir := t.TempDir()
	// testza greets on stdout.
	script := fmt.Sprintf("#!/bin/sh\n%s=1 exec '%s' \"$@\" 3>&1 >/dev/null\n", asKlados, self)
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "klados"), []byte(script), 0o700))
	return dir
}
