package author

import (
	"flag"
	"os"
	"testing"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/testenv"
)

var update = flag.Bool("update", false, "rewrite the expected files")

func TestMain(m *testing.M) {
	_ = plugin.SetCompilationCacheDir(os.Getenv("KLADOS_TEST_WASM"))
	testenv.Main(m)
}
