package portforward

import (
	"os"
	"testing"

	"github.com/adrg/xdg"
)

// config.DefaultConfig() saves to the XDG config path; without this the tests
// would overwrite the developer's real klados config.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "klados-portforward-test")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XDG_CONFIG_HOME", dir)
	xdg.Reload()
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
