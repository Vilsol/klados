package plugin_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
)

// Panels follow the plugin's settings (host.settings), also when the plugin or
// the user deletes them.
func TestDeletedSettingsAreAnnounced(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	st, err := plugin.NewPluginStorage("announces-deletes")
	testza.AssertNoError(t, err)
	var told []string
	st.OnSet(func(key string) { told = append(told, key) })
	st.Set("settings", `{"unit":"GiB"}`)
	st.Delete("settings")
	testza.AssertEqual(t, []string{"settings", "settings"}, told)
}
