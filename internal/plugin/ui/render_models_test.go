package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// testdata/ui-conformance/render holds models written by hand, for the
// renderers only: elements and states no template of the suite produces. They
// must be models the host could send.
func TestRenderModelsValidate(t *testing.T) {
	files, err := filepath.Glob(conformanceDir(t, "render", "*", "model.json"))
	testza.AssertNoError(t, err)
	testza.AssertGreater(t, len(files), 10)
	for _, file := range files {
		t.Run(filepath.Base(filepath.Dir(file)), func(t *testing.T) {
			js, err := os.ReadFile(file)
			testza.AssertNoError(t, err)
			assertValidModel(t, js)
		})
	}
}
