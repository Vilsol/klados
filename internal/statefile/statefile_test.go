package statefile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Main(m)
}

func compact(t *testing.T, s string) string {
	t.Helper()
	var v any
	testza.AssertNoError(t, json.Unmarshal([]byte(s), &v))
	out, err := json.Marshal(v)
	testza.AssertNoError(t, err)
	return string(out)
}

func TestObject_KeepsOrderAndRenamesInPlace(t *testing.T) {
	o, err := ParseObject([]byte(`{"b": 1, "a": {"x": [1, 2]}, "b": 3, "c": null}`))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"b", "a", "c"}, o.Keys())
	v, _ := o.Get("b")
	testza.AssertEqual(t, "3", string(v), "the last value of a repeated key, as encoding/json reads it")

	o.Rename("a", "z")
	o.SetFirst("v", json.RawMessage(`1`))
	o.Delete("c")
	o.Set("d", json.RawMessage(`"x"`))
	out, err := o.MarshalJSON()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"v":1,"b":3,"z":{"x":[1,2]},"d":"x"}`, string(out))

	for _, bad := range []string{``, `null`, `[1]`, `"s"`, `{"a":`, `{"a":1}}`} {
		_, err := ParseObject([]byte(bad))
		testza.AssertNotNil(t, err, bad)
	}
}

type inner struct {
	Name  string            `json:"name"`
	Extra map[string]string `json:"extra,omitempty"`
}

type outer struct {
	Version int               `json:"version"`
	Things  map[string]*inner `json:"things,omitempty"`
	List    []inner           `json:"list"`
	Raw     json.RawMessage   `json:"raw,omitempty"`
	Any     []map[string]any  `json:"any,omitempty"`
	Gone    string            `json:"-"`
}

func merge(t *testing.T, prev string, next outer, retired ...string) string {
	t.Helper()
	data, err := json.MarshalIndent(next, "", "  ")
	testza.AssertNoError(t, err)
	out, err := KeepUnknown([]byte(prev), data, reflect.TypeFor[outer](), retired...)
	testza.AssertNoError(t, err)
	return string(out)
}

func TestKeepUnknown(t *testing.T) {
	prev := `{
		"version": 1,
		"future": {"a": [1, {"b": 2}]},
		"things": {"x": {"name": "x", "colour": "red"}, "gone": {"name": "g", "colour": "blue"}},
		"list": [{"name": "kept", "pinned": true}, {"name": "changed", "pinned": true}],
		"retiredSetting": true,
		"Gone": "x"
	}`
	next := outer{
		Version: 2,
		Things:  map[string]*inner{"x": {Name: "x"}, "new": {Name: "n"}},
		List:    []inner{{Name: "kept"}, {Name: "other"}, {Name: "added"}},
	}
	got := merge(t, prev, next, "retiredSetting")
	testza.AssertEqual(t, compact(t, `{
		"version": 2,
		"things": {"new": {"name": "n"}, "x": {"name": "x", "colour": "red"}},
		"list": [{"name": "kept", "pinned": true}, {"name": "other"}, {"name": "added"}],
		"future": {"a": [1, {"b": 2}]},
		"Gone": "x"
	}`), compact(t, got))
	testza.AssertContains(t, got, "\n  \"version\": 2,", "indented like the state files")
}

func TestKeepUnknown_KnownFieldsMatchCaseInsensitively(t *testing.T) {
	got := merge(t, `{"Version": 1, "LIST": []}`, outer{Version: 3})
	testza.AssertEqual(t, compact(t, `{"version": 3, "list": null}`), compact(t, got))
}

func TestKeepUnknown_NonObjectsAndNulls(t *testing.T) {
	for _, prev := range []string{`null`, `[]`, `{"things": null, "list": null, "raw": [1], "any": [{"k": "v"}]}`} {
		next := outer{Things: map[string]*inner{"a": {Name: "a"}}, List: []inner{{Name: "l"}}, Raw: json.RawMessage(`{"r":1}`)}
		got := merge(t, prev, next)
		testza.AssertEqual(t, compact(t, `{"version":0,"things":{"a":{"name":"a"}},"list":[{"name":"l"}],"raw":{"r":1}}`), compact(t, got), prev)
	}
}

func TestBackup_NeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")

	first, err := Backup(p, []byte("one"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, p+".bak", first)

	again, err := Backup(p, []byte("one"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, first, again, "the same content reuses its backup")

	second, err := Backup(p, []byte("two"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, p+".bak.2", second)

	third, err := Backup(p, []byte("three"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, p+".bak.3", third)

	for path, want := range map[string]string{first: "one", second: "two", third: "three"} {
		data, err := os.ReadFile(path)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, string(data))
		info, err := os.Stat(path)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestBackup_ReadOnlyDirectory(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err := Backup(filepath.Join(dir, "config.json"), []byte("x"))
	testza.AssertNotNil(t, err)
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, entries, 0)
}

// An existing backup that cannot be read (owned by root after a sudo run,
// say; here a directory, unreadable as a file for every user) does not block
// every save: the copy goes to the next number.
func TestBackup_UnreadableBackupTakesNextNumber(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	testza.AssertNoError(t, os.Mkdir(p+".bak", 0o700))
	bak, err := Backup(p, []byte("current"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, p+".bak.2", bak)
	data, err := os.ReadFile(bak)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "current", string(data))
}
