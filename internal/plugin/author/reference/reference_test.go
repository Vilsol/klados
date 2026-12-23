package reference

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/testenv"
)

var update = flag.Bool("update", false, "write docs/plugin-ui")

func TestMain(m *testing.M) { testenv.Main(m) }

// docs/plugin-ui is what the schema, the specification and the suite give now.
func TestPages(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	pages, err := Pages(t.Context(), root)
	testza.AssertNoError(t, err)
	for name, want := range pages {
		file := filepath.Join(root, "docs", "plugin-ui", name)
		if *update {
			testza.AssertNoError(t, os.WriteFile(file, []byte(want), 0o644))
			continue
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != want {
			t.Errorf("docs/plugin-ui/%s is not up to date; run: mise run docs:plugin-ui", name)
		}
	}
}
