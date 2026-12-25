package plugin_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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

// The lock file of the owner is removed, by a cleaner or a network home, and another
// klados has the plugin for a while, or for good.
func TestStorage_AsksWhetherItIsStillTheOwners(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	const name = "lost-lock"
	lock := filepath.Join(xdg.DataHome, "klados", "plugin-owners", name+".lock")
	stored := func() map[string]string {
		data, err := os.ReadFile(storagePathForName(name))
		testza.AssertNoError(t, err)
		var out map[string]string
		testza.AssertNoError(t, json.Unmarshal(data, &out))
		return out
	}
	open := func(lost func()) (*plugin.Owner, *plugin.PluginStorage) {
		owner, err := plugin.Own(name)
		testza.AssertNoError(t, err)
		st, err := plugin.StorageOf(name, "", owner, lost)
		testza.AssertNoError(t, err)
		return owner, st
	}
	lost := 0
	owner, st := open(func() { lost++ })
	defer owner.Release()
	for _, k := range []string{"a", "gone", "theirs"} {
		testza.AssertNoError(t, st.Set(k, "1"))
	}
	testza.AssertNoError(t, st.Flush())

	// For a while: what each of the two changed holds.
	testza.AssertNoError(t, os.Remove(lock))
	other, there := open(nil)
	testza.AssertNoError(t, there.Set("theirs", "2"))
	testza.AssertNoError(t, there.Set("new", "2"))
	testza.AssertNoError(t, there.Flush())
	other.Release()
	told := map[string]int{}
	st.OnSet(func(key string) { told[key]++ })
	testza.AssertNoError(t, st.Set("a", "3"))
	testza.AssertNoError(t, st.Delete("gone"))
	testza.AssertNoError(t, st.Flush())
	testza.AssertEqual(t, map[string]string{"a": "3", "theirs": "2", "new": "2"}, stored())
	v, _ := st.Get("new")
	testza.AssertEqual(t, "2", v)
	testza.AssertEqual(t, map[string]int{"a": 1, "gone": 1, "theirs": 1, "new": 1}, told)
	testza.AssertEqual(t, 0, lost)

	// For good: this one is the second from now on.
	testza.AssertNoError(t, os.Remove(lock))
	other, there = open(nil)
	defer other.Release()
	testza.AssertNoError(t, there.Set("a", "4"))
	testza.AssertNoError(t, there.Flush())
	testza.AssertNoError(t, st.Set("new", "5"))
	testza.AssertNoError(t, st.Flush())
	want := map[string]string{"a": "4", "theirs": "2", "new": "2"}
	testza.AssertEqual(t, want, stored())
	testza.AssertEqual(t, 1, lost)
	for k, w := range want {
		v, _ := st.Get(k)
		testza.AssertEqual(t, w, v, k)
	}
	testza.AssertErrorIs(t, st.Set("a", "6"), plugin.ErrNotOwner)
	testza.AssertErrorIs(t, st.Delete("a"), plugin.ErrNotOwner)
}

// Another klados had the plugin for a while, and left a file that cannot be read: what
// this one has is all there is.
func TestStorage_AnUnreadableFileTakesNothingAway(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	const name = "lost-file"
	owner, err := plugin.Own(name)
	testza.AssertNoError(t, err)
	defer owner.Release()
	st, err := plugin.StorageOf(name, "", owner, nil)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, st.Set("a", "1"))
	testza.AssertNoError(t, st.Flush())
	testza.AssertNoError(t, os.Remove(filepath.Join(xdg.DataHome, "klados", "plugin-owners", name+".lock")))
	testza.AssertNoError(t, os.WriteFile(storagePathForName(name), []byte(`{"a": "1`), 0o600))
	testza.AssertNoError(t, st.Set("b", "2"))
	testza.AssertNoError(t, st.Flush())
	again, err := plugin.NewPluginStorage(name)
	testza.AssertNoError(t, err)
	a, _ := again.Get("a")
	b, _ := again.Get("b")
	testza.AssertEqual(t, "1 2", a+" "+b)
}
