package author

import (
	"os"
	"testing"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	_ = plugin.SetCompilationCacheDir(os.Getenv("KLADOS_TEST_WASM"))
	testenv.Main(m)
}
