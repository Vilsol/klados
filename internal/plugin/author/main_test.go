package author

import (
	"flag"
	"testing"

	"github.com/Vilsol/klados/internal/testenv"
)

var update = flag.Bool("update", false, "rewrite the expected files")

func TestMain(m *testing.M) {
	testenv.Main(m)
}
