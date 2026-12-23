package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
)

// The settings that older builds of the native client had in fields of their own are
// with the others.
func TestLoadNative_TakesOverTheSettings(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	path := filepath.Join(xdg.StateHome, "klados", nativeFile)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testza.AssertNoError(t, os.WriteFile(path, []byte(`{"schemaVersion":1,"theme":"light","compactRows":{"":true,"k1":false},"favoriteNamespaces":{"k1":["a"]},"columns":{"k1":{"core.v1.pods":null}},"settings":{"k1":{"readOnly":true}}}`), 0o600))
	want := config.Overlay{
		"":   {"theme": json.RawMessage(`"light"`), "compactRows": json.RawMessage(`true`)},
		"k1": {"compactRows": json.RawMessage(`false`), "favoriteNamespaces": json.RawMessage(`["a"]`), "columnPrefs/core.v1.pods": json.RawMessage(`null`), "readOnly": json.RawMessage(`true`)},
	}
	text := func(o config.Overlay) string {
		out, err := json.Marshal(o)
		testza.AssertNoError(t, err)
		return string(out)
	}
	s, err := LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, text(want), text(s.Settings))
	testza.AssertNoError(t, s.Close())
	s, err = LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, text(want), text(s.Settings))
	testza.AssertNil(t, s.Columns)
	s.KeepSetting("k1", "readOnly", nil)
	testza.AssertFalse(t, len(s.Settings["k1"]) == 4)
}
