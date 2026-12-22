package server

import (
	"os"
	"testing"

	"github.com/Vilsol/klados/internal/testenv"
)

// userEnv is the environment before testenv moves HOME, for the go command, so
// that building a guest uses the developer's build cache.
var userEnv []string

func TestMain(m *testing.M) {
	userEnv = os.Environ()
	testenv.Main(m)
}
