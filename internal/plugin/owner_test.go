package plugin_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

func TestOneOwnerAtATime(t *testing.T) {
	first, err := plugin.Own("owned")
	testza.AssertNoError(t, err)
	_, err = plugin.Own("owned")
	testza.AssertErrorIs(t, err, plugin.ErrNotOwner)
	other, err := plugin.Own("another")
	testza.AssertNoError(t, err)
	defer other.Release()

	free := make(chan bool, 1)
	go func() { free <- plugin.AwaitOwnerless(t.Context(), "owned", time.Millisecond) }()
	first.Release()
	testza.AssertTrue(t, <-free)
	next, err := plugin.Own("owned")
	testza.AssertNoError(t, err)
	next.Release()
}

// A klados that does not own the plugin sees what the owner stores and changes
// nothing, however it tries.
func TestSecondStorageOnlyReads(t *testing.T) {
	st, err := plugin.NewPluginStorage("two-storages")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, st.Set("a", "1"))
	testza.AssertNoError(t, st.Set("gone", "1"))
	testza.AssertNoError(t, st.Flush())

	second := plugin.NewSecondStorage("two-storages")
	told := map[string]int{}
	second.OnSet(func(key string) { told[key]++ })
	v, _ := second.Get("a")
	testza.AssertEqual(t, "1", v)
	testza.AssertErrorIs(t, second.Set("a", "2"), plugin.ErrNotOwner)
	testza.AssertErrorIs(t, second.Delete("a"), plugin.ErrNotOwner)

	testza.AssertNoError(t, st.Set("a", "3"))
	testza.AssertNoError(t, st.Delete("gone"))
	testza.AssertNoError(t, st.Flush())
	testza.AssertNoError(t, second.Flush())
	second.Reread()
	v, _ = second.Get("a")
	testza.AssertEqual(t, "3", v)
	testza.AssertEqual(t, []string{"a"}, second.List())
	testza.AssertEqual(t, map[string]int{"a": 1, "gone": 1}, told)
	data, err := os.ReadFile(filepath.Join(xdg.DataHome, "klados", "plugins", "two-storages", "storage.json"))
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(data), `"a": "3"`)
}

func TestSecondWritesNothingByItself(t *testing.T) {
	yes := true
	set := plugin.NewPermissionSet(&types.Permissions{BackgroundWrites: &yes})
	testza.AssertTrue(t, set.AllowsBackgroundWrites())
	testza.AssertFalse(t, set.Second().AllowsBackgroundWrites())
}
