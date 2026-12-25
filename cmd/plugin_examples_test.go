package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The examples of the repository are in order, and their cases give what is expected.
func TestExamples(t *testing.T) {
	sdk, err := filepath.Abs("../sdk/go")
	testza.AssertNoError(t, err)
	examples, err := filepath.Glob("../examples/*/manifest.json")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 4, len(examples))
	for _, manifest := range examples {
		t.Run(filepath.Base(filepath.Dir(manifest)), func(t *testing.T) {
			dir := t.TempDir()
			testza.AssertNoError(t, os.CopyFS(dir, os.DirFS(filepath.Dir(manifest))))
			tested := func() (string, int) { return run(t, newPluginTestCmd(), dir) }
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				goIn(t, dir, nil, "mod", "edit", "-replace=github.com/Vilsol/klados-plugin-sdk="+sdk)
				testza.AssertNoError(t, os.RemoveAll(filepath.Join(dir, "dist")))
				// Its Go tests build it and run the cases.
				tested = func() (string, int) {
					return goIn(t, dir, []string{"KLADOS=" + filepath.Join(kladosIn(t), "klados")}, "test", "-v", "./..."), 0
				}
			}
			out, status := tested()
			testza.AssertEqual(t, 0, status, out)
			testza.AssertContains(t, strings.ToLower(out), "pass")
			out, status = run(t, newPluginCheckCmd(), dir, "--strict")
			testza.AssertEqual(t, 0, status, out)
		})
	}
}
