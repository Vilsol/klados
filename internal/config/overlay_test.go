package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

// layered is the config.json of a user, with over on it.
func layered(t *testing.T, file string, over Overlay) (*Layered, *Config, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	path := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testza.AssertNoError(t, os.WriteFile(path, []byte(file), 0o600))
	cfg, err := LoadDetached()
	testza.AssertNoError(t, err)
	l, err := Layer(cfg, over)
	testza.AssertNoError(t, err)
	return l, cfg, path
}

func TestLayered_ValueByValue(t *testing.T) {
	const file = `{"schemaVersion":1,"theme":"dark","fontSize":14,"volumeBrowser":{"image":"busybox"},"clusters":{"k1":{"compactRows":true,"metrics":{"prometheusUrl":"http://one"}}},"futureThing":{"a":12345678901234567890}}`
	l, cfg, path := layered(t, file, Overlay{
		"":   {"theme": json.RawMessage(`"light"`), "volumeBrowser/resources/limits/cpu": json.RawMessage(`"1"`), "fontSize": json.RawMessage(`"large"`)},
		"k1": {"compactRows": json.RawMessage(`null`)},
	})
	testza.AssertEqual(t, "light", cfg.Theme)
	testza.AssertEqual(t, 14, cfg.FontSize, "one that is no value is left out")
	testza.AssertEqual(t, "busybox", cfg.VolumeBrowser.Image, "nobody changed it")
	testza.AssertEqual(t, "1", cfg.VolumeBrowser.Resources.Limits["cpu"])
	testza.AssertFalse(t, cfg.ResolveForCluster("k1").CompactRows)
	testza.AssertEqual(t, "http://one", cfg.ResolveForCluster("k1").Metrics.PrometheusURL)

	testza.AssertEqual(t, Value{Now: json.RawMessage(`"light"`), File: json.RawMessage(`"dark"`), Own: true}, l.Get("", "theme"))
	testza.AssertEqual(t, Value{File: json.RawMessage(`true`), Own: true}, l.Get("k1", "compactRows"))
	testza.AssertEqual(t, Value{Now: json.RawMessage(`14`), File: json.RawMessage(`14`)}, l.Get("", "fontSize"))
	testza.AssertEqual(t, Value{}, l.Get("k2", "compactRows"))

	testza.AssertNoError(t, l.Set("k2", "columnPrefs/core.v1.pods", &GVRColumnPrefs{Order: []string{"Name"}}))
	testza.AssertEqual(t, []string{"Name"}, cfg.ResolveForCluster("k2").ColumnPrefs["core.v1.pods"].Order)
	testza.AssertEqual(t, []string{"columnPrefs/core.v1.pods"}, l.Paths("k2", "columnPrefs"))
	testza.AssertNotNil(t, l.Set("", "theme", 7))
	testza.AssertEqual(t, "light", cfg.Theme)

	testza.AssertNoError(t, l.Set("", "fontSize", 15))
	testza.AssertTrue(t, l.Get("", "fontSize").Own)
	testza.AssertNoError(t, l.Set("", "fontSize", 14))
	testza.AssertFalse(t, l.Get("", "fontSize").Own, "as in config.json")

	for _, r := range [][2]string{{"", "theme"}, {"", "volumeBrowser/resources/limits/cpu"}, {"k1", "compactRows"}, {"k2", "columnPrefs/core.v1.pods"}} {
		testza.AssertNoError(t, l.Reset(r[0], r[1]))
	}
	testza.AssertEqual(t, "dark", cfg.Theme)
	testza.AssertNil(t, cfg.VolumeBrowser.Resources)
	testza.AssertTrue(t, cfg.ResolveForCluster("k1").CompactRows)
	testza.AssertNil(t, cfg.Clusters["k2"])
	now, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, file, string(now))
}

// What protects in config.json stays, whatever this client has.
func TestLayered_OnlyStricter(t *testing.T) {
	no, yes := json.RawMessage("false"), json.RawMessage("true")
	l, cfg, _ := layered(t, `{"schemaVersion":1,"clusters":{"prod":{"readOnly":true},"dev":{"readOnly":false}}}`, Overlay{
		"prod": {"readOnly": no}, "dev": {"readOnly": yes, "volumeBrowser/readOnly": yes},
	})
	testza.AssertTrue(t, cfg.ResolveForCluster("prod").ReadOnly)
	testza.AssertTrue(t, cfg.ResolveForCluster("dev").ReadOnly)
	testza.AssertTrue(t, *cfg.ResolveForCluster("dev").VolumeBrowser.ReadOnly)
	testza.AssertTrue(t, l.Get("prod", "readOnly").Locked)
	testza.AssertNotNil(t, l.Set("prod", "readOnly", false))
	testza.AssertNotNil(t, l.Set("prod", "readOnly", nil))
	testza.AssertTrue(t, cfg.ResolveForCluster("prod").ReadOnly)

	// All but one, which config.json has as writable.
	testza.AssertNoError(t, l.Set("", "readOnly", true))
	testza.AssertTrue(t, cfg.ResolveForCluster("other").ReadOnly)
	testza.AssertNoError(t, l.Set("other", "readOnly", false))
	testza.AssertFalse(t, cfg.ResolveForCluster("other").ReadOnly)

	l, cfg, _ = layered(t, `{"schemaVersion":1,"readOnly":true}`, Overlay{"": {"readOnly": no}, "a": {"readOnly": no}})
	testza.AssertTrue(t, cfg.ResolveForCluster("a").ReadOnly)
	testza.AssertTrue(t, l.Get("a", "readOnly").Locked)
}

// Nor is there a way around it: another path to the same place, or to what holds
// the contexts of a name read-only.
func TestLayered_NoWayAround(t *testing.T) {
	no := json.RawMessage("false")
	_, cfg, _ := layered(t, `{"schemaVersion":1,"volumeBrowser":{"readOnly":true},"clusters":{"prod":{"readOnly":true}},"heldContextNames":["held"],"legacyContexts":{"held":{"cluster":{"readOnly":true}}}}`, Overlay{
		"":     {"clusters/prod/readOnly": no, "clusters": json.RawMessage(`{}`), "heldContextNames": json.RawMessage(`[]`), "legacyContexts": json.RawMessage(`null`), "volumeBrowser": json.RawMessage(`{"image":"a"}`)},
		"prod": {"readonly": no},
	})
	testza.AssertTrue(t, cfg.ResolveForCluster("prod").ReadOnly)
	testza.AssertTrue(t, *cfg.ResolveForCluster("prod").VolumeBrowser.ReadOnly)
	testza.AssertTrue(t, cfg.HeldReadOnly("held"))
}

// What is merged from the park counts as config.json's, below the user's changes.
func TestLayered_ParkedStateIsConfigJSONs(t *testing.T) {
	const file = `{"schemaVersion":1,"heldContextNames":["prod"],"legacyContexts":{"prod":{"cluster":{"readOnly":true,"compactRows":false,"accentColor":"#ff0000"}}}}`
	l, cfg, _ := layered(t, file, Overlay{"k1": {"compactRows": json.RawMessage("true")}})
	testza.AssertNoError(t, cfg.MergeParked("prod", "k1"))
	testza.AssertTrue(t, l.Get("k1", "readOnly").Locked)
	testza.AssertEqual(t, Value{Now: json.RawMessage(`"#ff0000"`), File: json.RawMessage(`"#ff0000"`)}, l.Get("k1", "accentColor"))
	testza.AssertEqual(t, Value{Now: json.RawMessage("true"), File: json.RawMessage("false"), Own: true}, l.Get("k1", "compactRows"))
	testza.AssertNoError(t, l.Reset("k1", "compactRows"))
	cfg.Read(func(c *Config) { testza.AssertFalse(t, *c.Clusters["k1"].CompactRows) })
}

// What the desktop app saves holds at once, with what this client has over it.
func TestLayered_Follow(t *testing.T) {
	l, cfg, path := layered(t, `{"schemaVersion":1,"theme":"dark","fontSize":13,"kubeconfigPaths":["/a"],"clusters":{"prod":{"readOnly":true}},"portForwards":{"prod":[{"id":"theirs","localPort":1}]}}`, Overlay{
		"":     {"theme": json.RawMessage(`"light"`)},
		"dev":  {"readOnly": json.RawMessage("false"), "compactRows": json.RawMessage("true")},
		"prod": {"columnPrefs/core.v1.pods": json.RawMessage("null")},
	})
	testza.AssertNoError(t, cfg.Update(func(c *Config) {
		c.PortForwards = map[string][]SavedPortForward{"prod": {{ID: "own"}}}
		c.KubeconfigPaths = append(c.KubeconfigPaths, "/own")
	}))
	saved := func(text string) bool {
		t.Helper()
		testza.AssertNoError(t, os.WriteFile(path, []byte(text), 0o600))
		changed, err := l.Follow()
		testza.AssertNoError(t, err)
		return changed
	}
	changed, err := l.Follow()
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, changed)

	const next = `{"schemaVersion":1,"theme":"system","fontSize":15,"kubeconfigPaths":["/a","/b"],"savedFilters":{"core.v1.pods":[{"name":"broken","search":"Error"}]},"clusters":{"new":{"readOnly":true}},` +
		`"portForwards":{"prod":[{"id":"theirs","localPort":2},{"id":"another"}]}}`
	testza.AssertTrue(t, saved(next))
	testza.AssertEqual(t, "light", cfg.Theme, "it is set here")
	testza.AssertEqual(t, json.RawMessage(`"system"`), l.Get("", "theme").File)
	testza.AssertEqual(t, 15, cfg.FontSize)
	testza.AssertEqual(t, []string{"/a", "/b", "/own"}, cfg.KubeconfigPaths)
	testza.AssertEqual(t, "broken", cfg.ResolveForCluster("dev").SavedFilters["core.v1.pods"][0].Name)
	testza.AssertFalse(t, cfg.ResolveForCluster("prod").ReadOnly)
	testza.AssertTrue(t, cfg.ResolveForCluster("new").ReadOnly)
	testza.AssertTrue(t, cfg.ResolveForCluster("dev").CompactRows)
	testza.AssertLen(t, cfg.PortForwards["prod"], 1, "its own alone")
	testza.AssertContains(t, string(l.Get("", "portForwards/prod").File), "another")
	testza.AssertFalse(t, saved(next))

	// What protects from now on is nothing that this client can have off.
	testza.AssertTrue(t, saved(`{"schemaVersion":1,"readOnly":true,"theme":"light","columnPrefs":{"core.v1.pods":{"order":["Name"]}}}`))
	testza.AssertTrue(t, cfg.ResolveForCluster("dev").ReadOnly)
	testza.AssertFalse(t, l.Get("dev", "readOnly").Own)
	testza.AssertNil(t, cfg.ResolveForCluster("prod").ColumnPrefs["core.v1.pods"], "reset here")
	testza.AssertEqual(t, []string{"/own"}, cfg.KubeconfigPaths)

	// A file that cannot be read, or that a newer klados wrote, changes nothing.
	testza.AssertFalse(t, saved(`{"schemaVersion":1,"fontSize`))
	testza.AssertFalse(t, saved(`{"schemaVersion":99,"fontSize":20}`))
	testza.AssertNotEqual(t, 20, cfg.FontSize)
	testza.AssertTrue(t, saved(`{"schemaVersion":1,"theme":"dark"}`))
	testza.AssertEqual(t, "light", cfg.Theme, "also after both had the same")
	testza.AssertFalse(t, cfg.ResolveForCluster("dev").ReadOnly)
}
