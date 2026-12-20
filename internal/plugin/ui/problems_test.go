package ui

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

var update = flag.Bool("update", false, "rewrite the expected problems of testdata/ui-conformance/problems")

// problemsDir is the corpus of broken templates: one directory per mistake,
// each a plugin (its own manifest.json, or the shared one) with
// expected.txt listing every problem exactly as `klados plugin check`
// prints it.
func problemsDir(t testing.TB) string {
	return filepath.Join(repoRoot(t), "testdata", "ui-conformance", "problems")
}

func loadCase(t testing.TB, dir string) *Set {
	t.Helper()
	mpath := filepath.Join(dir, "manifest.json")
	if _, err := os.Stat(mpath); err != nil {
		mpath = filepath.Join(filepath.Dir(dir), "manifest.json")
	}
	m, err := os.ReadFile(mpath)
	testza.AssertNoError(t, err)
	return loadPlugin(t, dir, manifest(t, string(m)))
}

// Every case of the corpus reports exactly its expected problems: file,
// line, column, path, message and fix. All but ten-problems hold one
// mistake, and report one problem.
func TestProblemCorpus(t *testing.T) {
	entries, err := os.ReadDir(problemsDir(t))
	testza.AssertNoError(t, err)
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		n++
		name := e.Name()
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(problemsDir(t), name)
			set := loadCase(t, dir)
			got := problemLines(set.Problems)
			golden := filepath.Join(dir, "expected.txt")
			if *update {
				testza.AssertNoError(t, os.WriteFile(golden, []byte(got), 0o640))
				return
			}
			want, err := os.ReadFile(golden)
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, string(want), got)
			if name == "ten-problems" {
				testza.AssertEqual(t, 10, len(set.Problems))
			} else {
				testza.AssertEqual(t, 1, len(set.Problems), got)
			}
			for _, f := range set.Files {
				if f.Errors > 0 {
					testza.AssertFalse(t, f.Loaded, f.File)
				}
			}
		})
	}
	testza.AssertTrue(t, n >= 50, "the corpus holds every kind of mistake")
}
