package sessiontest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Main(m)
}

// The pending save lands when the test that scheduled it ends, not 500ms into
// whichever test runs next.
func TestLoad_ClosesAtCleanup(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	path := filepath.Join(xdg.StateHome, "klados", "session.json")

	t.Run("schedule", func(t *testing.T) {
		s := sessiontest.Load(t)
		s.Update(func(s *session.Session) { s.LastActiveContext = "ctx" })
	})

	_, err := os.Stat(path)
	testza.AssertNoError(t, err)
	loaded, err := session.Load()
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = loaded.Close() })
	var got string
	loaded.Read(func(s *session.Session) { got = s.LastActiveContext })
	testza.AssertEqual(t, "ctx", got)
}
