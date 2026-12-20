package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const (
	eksName = "arn:aws:eks:eu-west-1:123456789012:cluster/prod"
	eksID   = "k0000000001"
)

// fixtureIDs is what cluster.Manager.ResolveName gives the fixture's names
// with the fixture kubeconfigs loaded: shared is defined twice and resolves
// to the first; in-cluster and gone-context are not loaded.
var fixtureIDs = map[string]string{
	eksName:           eksID,
	"team/dev":        "k0000000002",
	"admin@kind-kind": "k0000000003",
	"my cluster":      "k0000000004",
	"生产-クラスター":        "k0000000005",
	"shared":          "k0000000006",
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "config-v0.json"))
	testza.AssertNoError(t, err)
	return data
}

// loadFile writes data as config.json in a fresh XDG_CONFIG_HOME and loads it.
func loadFile(t *testing.T, data []byte) (*Config, string) {
	t.Helper()
	withTempXDG(t)
	p, err := configPath()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	if data != nil {
		testza.AssertNoError(t, os.WriteFile(p, data, 0o644))
	}
	cfg, err := Load()
	testza.AssertNoError(t, err)
	return cfg, p
}

func members(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(data, &m))
	return m
}

func sameJSON(t *testing.T, want, got json.RawMessage, msg ...any) {
	t.Helper()
	var a, b any
	testza.AssertNoError(t, json.Unmarshal(want, &a))
	testza.AssertNoError(t, json.Unmarshal(got, &b))
	testza.AssertEqual(t, a, b, msg...)
}

func fileBytes(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	return data
}

func TestMigrateContextKeys_Fixture(t *testing.T) {
	fixture := readFixture(t)
	cfg, p := loadFile(t, fixture)
	testza.AssertEqual(t, 0, cfg.SchemaVersion)
	testza.AssertEqual(t, []string{"admin@kind-kind", eksName, "gone-context", "in-cluster", "my cluster", "shared", "team/dev", "生产-クラスター"}, cfg.PendingContextKeys())

	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))

	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p+".bak")), "the backup is the file as it was")
	old, got := members(t, fixture), members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage("1"), got["schemaVersion"])

	clusters, oldClusters := members(t, got["clusters"]), members(t, old["clusters"])
	testza.AssertEqual(t, []string{eksID, "k0000000002", "k0000000004", "k0000000005", "k0000000006"}, slices.Sorted(maps.Keys(clusters)))
	for name, id := range fixtureIDs {
		if v, ok := oldClusters[name]; ok {
			sameJSON(t, v, clusters[id], name)
		}
	}
	sameJSON(t, members(t, old["metrics"])[eksName], members(t, got["metrics"])[eksID])
	testza.AssertLen(t, members(t, got["metrics"]), 1)
	forwards := members(t, got["portForwards"])
	testza.AssertLen(t, forwards, 1)
	sameJSON(t, members(t, old["portForwards"])["admin@kind-kind"], forwards["k0000000003"], "an unknown field of a saved forward is kept")
	_, hasStartup := got["startupCluster"]
	testza.AssertFalse(t, hasStartup)

	legacy := members(t, got["legacyContexts"])
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, slices.Sorted(maps.Keys(legacy)))
	gone := members(t, legacy["gone-context"])
	sameJSON(t, oldClusters["gone-context"], gone["cluster"])
	sameJSON(t, members(t, old["metrics"])["gone-context"], gone["metrics"])
	sameJSON(t, members(t, old["portForwards"])["gone-context"], gone["portForwards"])
	sameJSON(t, json.RawMessage("true"), gone["startupCluster"])
	sameJSON(t, json.RawMessage(`{"cluster": {"readOnly": true}}`), legacy["in-cluster"])

	// Everything else is as it was, unknown members included; the retired
	// settings are dropped as every save drops them.
	for key, v := range old {
		switch key {
		case "clusters", "metrics", "portForwards", "startupCluster":
		case "experimental", "contextualAutocomplete":
			_, kept := got[key]
			testza.AssertFalse(t, kept, key)
		default:
			sameJSON(t, v, got[key], key)
		}
	}

	testza.AssertEqual(t, CurrentSchemaVersion, cfg.SchemaVersion)
	testza.AssertEqual(t, "Prod (EKS)", *cfg.Clusters[eksID].DisplayName)
	testza.AssertTrue(t, cfg.ResolveForCluster(eksID).ReadOnly)
	testza.AssertEqual(t, "http://prometheus.prod.svc:9090", cfg.ResolveForCluster(eksID).Metrics.PrometheusURL)
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepOnDemand}, cfg.LoadingSettings().For(eksID))
	testza.AssertEqual(t, "pf-web", cfg.PortForwards["k0000000003"][0].ID)
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, cfg.LegacyNames())
	testza.AssertNil(t, cfg.PendingContextKeys())
}

func TestMigrateContextKeys_IsDoneOnce(t *testing.T) {
	cfg, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	migrated := fileBytes(t, p)

	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{}, nil))
	testza.AssertEqual(t, string(migrated), string(fileBytes(t, p)))

	// The next start: nothing pending, nothing rewritten, no second backup.
	again, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertNil(t, again.PendingContextKeys())
	testza.AssertNoError(t, again.MigrateContextKeys(fixtureIDs, nil))
	testza.AssertEqual(t, string(migrated), string(fileBytes(t, p)))
	testza.AssertNoError(t, again.Update(func(c *Config) { c.FontSize = 15 }))
	entries, err := os.ReadDir(filepath.Dir(p))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"config.json", "config.json.bak"}, dirNames(entries))

	// A later save keeps what this version does not know.
	saved := members(t, fileBytes(t, p))
	sameJSON(t, members(t, migrated)["futureTopLevel"], saved["futureTopLevel"])
	sameJSON(t, members(t, migrated)["clusters"], saved["clusters"])
	sameJSON(t, members(t, migrated)["portForwards"], saved["portForwards"])
	sameJSON(t, members(t, migrated)["realtime"], saved["realtime"])
	sameJSON(t, json.RawMessage("15"), saved["fontSize"])
}

func dirNames(entries []os.DirEntry) []string {
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// A crash after the backup and before the migrated file landed: the next
// start migrates again and reuses the backup.
func TestMigrateContextKeys_AfterCrashReusesBackup(t *testing.T) {
	fixture := readFixture(t)
	cfg, p := loadFile(t, fixture)
	testza.AssertNoError(t, os.WriteFile(p+".bak", fixture, 0o600))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	entries, err := os.ReadDir(filepath.Dir(p))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"config.json", "config.json.bak"}, dirNames(entries))
	testza.AssertEqual(t, 1, cfg.SchemaVersion)
}

// A backup from an earlier run (an upgrade, a downgrade, the upgrade again)
// is never overwritten.
func TestMigrateContextKeys_KeepsEarlierBackup(t *testing.T) {
	cfg, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, os.WriteFile(p+".bak", []byte(`{"theme":"from an earlier run"}`), 0o600))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	testza.AssertEqual(t, `{"theme":"from an earlier run"}`, string(fileBytes(t, p+".bak")))
	testza.AssertEqual(t, string(readFixture(t)), string(fileBytes(t, p+".bak.2")))
}

// The first save of an old file (the id memory, before the migration runs)
// backs it up too.
func TestSave_BacksUpAnOldFileBeforeItsFirstRewrite(t *testing.T) {
	fixture := readFixture(t)
	cfg, p := loadFile(t, fixture)
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.KnownContexts = []KnownContext{{ID: eksID, Source: "/k", Name: eksName}} }))
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p+".bak")))
	testza.AssertEqual(t, 0, cfg.SchemaVersion, "saving is not migrating")
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p+".bak")))
	_, err := os.Stat(p + ".bak.2")
	testza.AssertTrue(t, os.IsNotExist(err))
	testza.AssertEqual(t, eksName, cfg.KnownContexts[0].Name)
}

func TestMigrateContextKeys_BackupFails(t *testing.T) {
	fixture := readFixture(t)
	cfg, p := loadFile(t, fixture)
	dir := filepath.Dir(p)
	testza.AssertNoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	testza.AssertNotNil(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p)), "the file is untouched")
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"config.json"}, dirNames(entries))

	// The process runs on the migrated state, and writes nothing.
	testza.AssertEqual(t, "Prod (EKS)", *cfg.Clusters[eksID].DisplayName)
	testza.AssertNoError(t, os.Chmod(dir, 0o755))
	err = cfg.Update(func(c *Config) { c.Theme = "light" })
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "backing it up")
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p)))
}

func TestMigrateContextKeys_ConflictKeepsBoth(t *testing.T) {
	// A file an older version wrote after a downgrade: the id key from the
	// first upgrade and the name key the older version added.
	cfg, p := loadFile(t, []byte(`{"clusters": {"prod": {"displayName": "by name"}, "k1": {"displayName": "by id"}}, "metrics": {"prod": {"prometheusUrl": "http://p"}}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"prod": "k1", "k1": "k1"}, nil))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"k1": {"displayName": "by id"}}`), got["clusters"])
	sameJSON(t, json.RawMessage(`{"k1": {"prometheusUrl": "http://p"}}`), got["metrics"])
	sameJSON(t, json.RawMessage(`{"prod": {"cluster": {"displayName": "by name"}}}`), got["legacyContexts"])
}

func TestMigrateContextKeys_NewerFileIsNeverWritten(t *testing.T) {
	file := []byte(`{"schemaVersion": 2, "theme": "dark", "clusters": {"prod": {"readOnly": true}}, "fromTheFuture": 1}`)
	cfg, p := loadFile(t, file)
	testza.AssertNil(t, cfg.PendingContextKeys())
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"prod": "k1"}, nil))
	testza.AssertNoError(t, cfg.MergeParked("prod", "k1"))
	testza.AssertNoError(t, cfg.Park([]string{"prod"}, map[string]HeldContext{"prod": {ID: "k1"}}))
	err := cfg.Update(func(c *Config) { c.Theme = "light" })
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "newer")
	testza.AssertEqual(t, string(file), string(fileBytes(t, p)))
	_, err = os.Stat(p + ".bak")
	testza.AssertTrue(t, os.IsNotExist(err))
	testza.AssertTrue(t, cfg.ResolveForCluster("prod").ReadOnly, "what this version understands is used")
}

func TestMigrateContextKeys_NoUsableFile(t *testing.T) {
	for name, data := range map[string][]byte{"missing": nil, "empty": {}, "corrupt": []byte(`{"clusters": {`)} {
		t.Run(name, func(t *testing.T) {
			cfg, p := loadFile(t, data)
			testza.AssertEqual(t, CurrentSchemaVersion, cfg.SchemaVersion)
			testza.AssertNil(t, cfg.PendingContextKeys())
			testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
			entries, err := os.ReadDir(filepath.Dir(p))
			testza.AssertNoError(t, err)
			if data == nil {
				testza.AssertLen(t, entries, 0, "nothing is written before a save")
			} else {
				testza.AssertLen(t, entries, 1)
				aside := filepath.Join(filepath.Dir(p), entries[0].Name())
				testza.AssertEqual(t, string(data), string(fileBytes(t, aside)), "the unreadable file is kept aside")
			}
			testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Theme = "light" }))
			sameJSON(t, json.RawMessage("1"), members(t, fileBytes(t, p))["schemaVersion"])
		})
	}
}

func TestMergeParked_Legacy(t *testing.T) {
	cfg, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	before := members(t, members(t, fileBytes(t, p))["legacyContexts"])

	testza.AssertNoError(t, cfg.MergeParked("gone-context", "k0000000007"))
	testza.AssertNoError(t, cfg.MergeParked("unrelated", "k9"), "nothing parked: nothing to do")
	got := members(t, fileBytes(t, p))
	gone := members(t, before["gone-context"])
	sameJSON(t, gone["cluster"], members(t, got["clusters"])["k0000000007"])
	sameJSON(t, gone["metrics"], members(t, got["metrics"])["k0000000007"])
	_, hasStartup := got["startupCluster"]
	testza.AssertFalse(t, hasStartup, "a parked startup cluster never merges")
	sameJSON(t, json.RawMessage(`{"in-cluster": {"cluster": {"readOnly": true}}}`), got["legacyContexts"])
	testza.AssertEqual(t, "Gone", *cfg.Clusters["k0000000007"].DisplayName)
	testza.AssertNil(t, cfg.Clusters["k9"])
	testza.AssertEqual(t, "", cfg.StartupCluster)
	testza.AssertEqual(t, []string{"in-cluster"}, cfg.LegacyNames())
}

// Merged saved port-forwards are disabled, every other member as it was:
// merging never opens one. One the context has under the same id stays.
func TestMergeParked_ForwardsJoinDisabled(t *testing.T) {
	fwd := `"id": "pf", "namespace": "db", "resource": "pods", "targetKind": "pod", "targetName": "pg-0", "localPort": 5432, "remotePort": 5432, "future": 1`
	own := `{"id": "mine", "namespace": "", "resource": "", "targetKind": "", "targetName": "", "localPort": 1, "remotePort": 0, "enabled": true}, {"id": "same", "namespace": "", "resource": "", "targetKind": "", "targetName": "", "localPort": 2, "remotePort": 0, "enabled": true}`
	cfg, p := loadFile(t, []byte(`{"portForwards": {"prod": [{`+fwd+`, "enabled": true}, {"id": "same", "localPort": 3, "enabled": true}], "k1": [`+own+`]}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"k1": "k1"}, nil))
	testza.AssertNoError(t, cfg.MergeParked("prod", "k1"))
	sameJSON(t, json.RawMessage(`[`+own+`, {`+fwd+`, "enabled": false}]`), members(t, members(t, fileBytes(t, p))["portForwards"])["k1"])
}

// A file newer than this version, or one not migrated, is never merged
// into.
func TestMergeParked_OnlyCurrentVersion(t *testing.T) {
	for _, file := range []string{
		`{"schemaVersion": 2, "legacyContexts": {"prod": {"cluster": {"displayName": "P"}}}}`,
		`{"legacyContexts": {"prod": {"cluster": {"displayName": "P"}}}}`,
	} {
		cfg, p := loadFile(t, []byte(file))
		before := fileBytes(t, p)
		_ = cfg.MergeParked("prod", "k1")
		_ = cfg.DiscardParked("prod")
		testza.AssertNil(t, cfg.Clusters["k1"], file)
		testza.AssertEqual(t, []string{"prod"}, cfg.LegacyNames())
		testza.AssertEqual(t, string(before), string(fileBytes(t, p)))
	}
}

// The conservative merge, for every kind of member: the context's own
// values win field by field at any depth; the parked ones fill only what it
// has not set; read-only is the more protective of the two; forwards join
// disabled; a startup cluster does not carry over.
func TestMergeParked_Conservative(t *testing.T) {
	parked := `{"readOnly": %s, "displayName": "P", "accentColor": "#111111", "favoriteNamespaces": ["p"],
		"metrics": {"prometheusUrl": "http://p"},
		"columnPrefs": {"core.v1.pods": {"order": ["P"]}, "apps.v1.deployments": {"order": ["D"]}},
		"savedFilters": {"core.v1.pods": [{"name": "p"}], "apps.v1.deployments": [{"name": "d"}]},
		"volumeBrowser": {"image": "p-img", "orphanCleanupOnStartup": "auto"},
		"realtime": {"loading": {"metadataFirst": true}}, "future": {"x": 1}}`
	own := `{%s "displayName": "O", "favoriteNamespaces": ["o"],
		"columnPrefs": {"core.v1.pods": {"order": ["O"]}},
		"savedFilters": {"core.v1.pods": [{"name": "o"}]},
		"volumeBrowser": {"image": "o-img"}}`
	want := `{%s "displayName": "O", "accentColor": "#111111", "favoriteNamespaces": ["o"],
		"metrics": {"prometheusUrl": "http://p"},
		"columnPrefs": {"core.v1.pods": {"columns": null, "order": ["O"]}, "apps.v1.deployments": {"columns": null, "order": ["D"]}},
		"savedFilters": {"core.v1.pods": [{"name": "o"}], "apps.v1.deployments": [{"name": "d"}]},
		"volumeBrowser": {"image": "o-img", "orphanCleanupOnStartup": "auto"},
		"realtime": {"loading": {"metadataFirst": true}}, "future": {"x": 1}}`
	for _, tc := range []struct {
		name, global, parked, own, want string
	}{
		{"parked read-only, own unset", ``, `true`, ``, `"readOnly": true,`},
		{"parked read-only, own writable", ``, `true`, `"readOnly": false,`, `"readOnly": true,`},
		{"own read-only, parked writable", ``, `false`, `"readOnly": true,`, `"readOnly": true,`},
		{"parked writable, own unset, global read-only: the global setting still applies", `"readOnly": true,`, `false`, ``, ``},
		{"parked unset under a global read-only, own writable", `"readOnly": true,`, `null`, `"readOnly": false,`, `"readOnly": true,`},
		{"parked unset, own writable, global writable", ``, `null`, `"readOnly": false,`, `"readOnly": false,`},
		{"neither", ``, `false`, ``, ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, p := loadFile(t, []byte(fmt.Sprintf(`{"schemaVersion": 1, %s "heldContextNames": ["prod"], "startupCluster": "k9",
				"clusters": {"k1": %s}, "metrics": {"k1": {"prometheusUrl": "http://o"}},
				"legacyContexts": {"prod": {"cluster": %s, "metrics": {"prometheusUrl": "http://p", "future": 2}, "startupCluster": true}}}`,
				tc.global, fmt.Sprintf(own, tc.own), fmt.Sprintf(parked, tc.parked))))
			testza.AssertNoError(t, cfg.MergeParked("prod", "k1"))
			got := members(t, fileBytes(t, p))
			sameJSON(t, json.RawMessage(fmt.Sprintf(want, tc.want)), members(t, got["clusters"])["k1"])
			sameJSON(t, json.RawMessage(`{"prometheusUrl": "http://o", "future": 2}`), members(t, got["metrics"])["k1"])
			sameJSON(t, json.RawMessage(`"k9"`), got["startupCluster"])
			_, held := got["heldContextNames"]
			testza.AssertFalse(t, held)
			_, parked := got["legacyContexts"]
			testza.AssertFalse(t, parked, "merged into exactly one context")
		})
	}
}

// A context with no entry of its own takes the parked one, read-only
// included.
func TestMergeParked_IntoNothing(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1, "legacyContexts": {"prod": {"cluster": {"readOnly": true, "displayName": "P"}, "metrics": {"prometheusUrl": "http://p"}}}}`))
	testza.AssertNoError(t, cfg.MergeParked("prod", "k1"))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"k1": {"readOnly": true, "displayName": "P"}}`), got["clusters"])
	sameJSON(t, json.RawMessage(`{"k1": {"prometheusUrl": "http://p"}}`), got["metrics"])
}

// A file this version wrote keeps, through a load and a save, every member
// it does not declare, at any depth.
func TestSave_KeepsUnknownMembers(t *testing.T) {
	file := []byte(`{
		"schemaVersion": 1,
		"theme": "dark",
		"future": {"a": 1},
		"clusters": {"k1": {"displayName": "x", "future": [1]}},
		"realtime": {"graceSeconds": 5, "future": "r", "userColumns": {"core.v1.pods": [{"name": "UID", "expr": "metadata.uid", "future": true}]}},
		"volumeBrowser": {"image": "alpine", "future": {"b": 2}},
		"knownContexts": [{"id": "k1", "source": "/a", "name": "n", "future": "kc"}],
		"legacyContexts": {"old": {"cluster": {"displayName": "o", "future": 3}, "future": 4}}
	}`)
	cfg, p := loadFile(t, file)
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.FontSize = 12 }))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"a": 1}`), got["future"])
	sameJSON(t, json.RawMessage(`{"k1": {"displayName": "x", "future": [1]}}`), got["clusters"])
	sameJSON(t, json.RawMessage(`{"graceSeconds": 5, "future": "r", "userColumns": {"core.v1.pods": [{"name": "UID", "expr": "metadata.uid", "future": true}]}}`), got["realtime"])
	sameJSON(t, json.RawMessage(`{"image": "alpine", "future": {"b": 2}}`), got["volumeBrowser"])
	sameJSON(t, json.RawMessage(`[{"id": "k1", "source": "/a", "name": "n", "future": "kc"}]`), got["knownContexts"])
	sameJSON(t, json.RawMessage(`{"old": {"cluster": {"displayName": "o", "future": 3}, "future": 4}}`), got["legacyContexts"])
	_, err := os.Stat(p + ".bak")
	testza.AssertTrue(t, os.IsNotExist(err), "a current file needs no backup")
}

// The migration parks a held name's state like any name no loaded context
// has, and lists it as held (one list, for both files).
func TestHeldNames_MigrationParks(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"startupCluster": "prod", "clusters": {"prod": {"displayName": "P"}, "gone": {"displayName": "G"}, "k1": {"displayName": "id"}}, "metrics": {"prod": {"prometheusUrl": "http://p"}}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"k1": "k1"}, map[string]HeldContext{"prod": {ID: "kb", Doubt: []string{"/a.yaml"}}, "absent": {ID: "kc"}}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"k1": {"displayName": "id"}}`), got["clusters"])
	_, startup := got["startupCluster"]
	testza.AssertFalse(t, startup)
	sameJSON(t, json.RawMessage(`["absent", "prod"]`), got["heldContextNames"], "every held name: the session may keep state under it")
	sameJSON(t, json.RawMessage(`{"prod": {"id": "kb", "doubt": ["/a.yaml"]}, "absent": {"id": "kc"}}`), got["heldContexts"], "with the context each belongs to")
	rec, recorded := cfg.Held("prod")
	testza.AssertTrue(t, recorded)
	testza.AssertEqual(t, HeldContext{ID: "kb", Doubt: []string{"/a.yaml"}}, rec)
	testza.AssertFalse(t, rec.Settled())
	sameJSON(t, json.RawMessage(`{"prod": {"cluster": {"displayName": "P"}, "metrics": {"prometheusUrl": "http://p"}, "startupCluster": true}, "gone": {"cluster": {"displayName": "G"}}}`), got["legacyContexts"])
	testza.AssertEqual(t, []string{"absent", "gone", "prod"}, cfg.ParkedNames())
	testza.AssertEqual(t, ParkedSettings{Settings: []string{"displayName"}, PrometheusURL: true, StartupCluster: true}, cfg.Parked("prod"))
}

// Park moves state stored under names (an older build's, an older copy's)
// into the park and holds the names given a record (never replacing one);
// a member parked before is merged: the newer value wins, the earlier
// fills, forwards are kept together.
func TestPark_NameKeyedStateOfAMigratedFile(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1, "heldContextNames": ["dev"], "startupCluster": "prod",
		"clusters": {"prod": {"displayName": "new"}, "k1": {"displayName": "id"}},
		"portForwards": {"prod": [{"id": "b", "namespace": "", "resource": "", "targetKind": "", "targetName": "", "localPort": 0, "remotePort": 0, "enabled": true}]},
		"legacyContexts": {"prod": {"cluster": {"displayName": "old", "accentColor": "#000000"}, "portForwards": [{"id": "a", "enabled": true}]}}}`))
	before := fileBytes(t, p)
	testza.AssertNoError(t, cfg.Park(nil, nil))
	testza.AssertEqual(t, string(before), string(fileBytes(t, p)), "nothing to park: nothing written")
	testza.AssertNoError(t, cfg.Park([]string{"prod"}, map[string]HeldContext{"prod": {ID: "kp"}}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"k1": {"displayName": "id"}}`), got["clusters"])
	sameJSON(t, json.RawMessage(`["dev", "prod"]`), got["heldContextNames"])
	sameJSON(t, json.RawMessage(`{"prod": {"cluster": {"displayName": "new", "accentColor": "#000000"}, "portForwards": [{"id": "b", "namespace": "", "resource": "", "targetKind": "", "targetName": "", "localPort": 0, "remotePort": 0, "enabled": true}, {"id": "a", "enabled": true}], "startupCluster": true}}`), got["legacyContexts"])
	_, startup := got["startupCluster"]
	testza.AssertFalse(t, startup)
	sameJSON(t, json.RawMessage(`{"prod": {"id": "kp"}}`), got["heldContexts"], "dev, held by an earlier build, has no record")
	testza.AssertNoError(t, cfg.Park(nil, map[string]HeldContext{"prod": {ID: "other"}}))
	rec, _ := cfg.Held("prod")
	testza.AssertEqual(t, "kp", rec.ID, "a record is never replaced")
	_, recorded := cfg.Held("dev")
	testza.AssertFalse(t, recorded)
}

// A held name's parked settings resolve to read-only as the build before
// ids resolved them: their own flag, else the global one. A name that is
// not held guards nothing.
func TestHeldReadOnly(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		want       bool
	}{
		{"held, read-only", `"heldContextNames": ["prod"], "legacyContexts": {"prod": {"cluster": {"readOnly": true}}}`, true},
		{"held, writable under a global read-only", `"readOnly": true, "heldContextNames": ["prod"], "legacyContexts": {"prod": {"cluster": {"readOnly": false}}}`, false},
		{"held, unset under a global read-only", `"readOnly": true, "heldContextNames": ["prod"], "legacyContexts": {"prod": {"cluster": {"displayName": "P"}}}`, true},
		{"held, nothing parked in config.json, global read-only", `"readOnly": true, "heldContextNames": ["prod"]`, true},
		{"held, unset", `"heldContextNames": ["prod"], "legacyContexts": {"prod": {"cluster": {}}}`, false},
		{"parked, not held", `"legacyContexts": {"prod": {"cluster": {"readOnly": true}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _ := loadFile(t, []byte(`{"schemaVersion": 1, `+tc.file+`}`))
			testza.AssertEqual(t, tc.want, cfg.HeldReadOnly("prod"))
			testza.AssertFalse(t, cfg.HeldReadOnly("other"))
		})
	}
}

// Discard deletes what is parked and ends the hold, and Merge merges it,
// each recording its outcome for session.json in the same write; a
// cleared outcome is gone.
func TestParkedOutcomes(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1, "heldContextNames": ["dev", "prod"], "heldContexts": {"prod": {"id": "kp"}, "dev": {"id": "kd"}}, "legacyContexts": {"prod": {"cluster": {"readOnly": true}}, "dev": {"cluster": {"displayName": "D"}}}}`))
	testza.AssertNoError(t, cfg.DiscardParked("prod"))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`["dev"]`), got["heldContextNames"])
	sameJSON(t, json.RawMessage(`{"dev": {"id": "kd"}}`), got["heldContexts"])
	sameJSON(t, json.RawMessage(`{"dev": {"cluster": {"displayName": "D"}}}`), got["legacyContexts"])
	sameJSON(t, json.RawMessage(`{"prod": {"discard": true}}`), got["parkedOutcomes"])
	testza.AssertNoError(t, cfg.MergeParked("dev", "kd"))
	got = members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"prod": {"discard": true}, "dev": {"into": "kd"}}`), got["parkedOutcomes"])
	_, held := got["heldContextNames"]
	testza.AssertFalse(t, held)
	testza.AssertEqual(t, map[string]ParkedOutcome{"prod": {Discard: true}, "dev": {Into: "kd"}}, cfg.Outcomes())
	testza.AssertNoError(t, cfg.ClearOutcome("prod"))
	testza.AssertNoError(t, cfg.ClearOutcome("dev"))
	_, left := members(t, fileBytes(t, p))["parkedOutcomes"]
	testza.AssertFalse(t, left)
	testza.AssertLen(t, cfg.ParkedNames(), 0)
}

// The merge preview names what fills and what the context's own values
// drop, by key; never values.
func TestPreviewMerge(t *testing.T) {
	cfg, _ := loadFile(t, []byte(`{"schemaVersion": 1, "clusters": {"k1": {"displayName": "own"}}, "metrics": {"k1": {"prometheusUrl": "http://own"}},
		"legacyContexts": {"prod": {"cluster": {"readOnly": true, "displayName": "P", "accentColor": "#111111"}, "metrics": {"prometheusUrl": "http://p"}, "portForwards": [{"id": "a"}, {"id": "b"}], "startupCluster": true}}}`))
	testza.AssertEqual(t, MergePreview{Fills: []string{"accentColor"}, Drops: []string{"displayName", "prometheusUrl"}, Forwards: 2, StartupCluster: true}, cfg.PreviewMerge("prod", "k1"))
	testza.AssertEqual(t, MergePreview{Fills: []string{"displayName", "accentColor", "prometheusUrl"}, Forwards: 2, StartupCluster: true}, cfg.PreviewMerge("prod", "k2"))
	testza.AssertTrue(t, cfg.MergedReadOnly("prod", "k1"))
	testza.AssertFalse(t, cfg.ResolveForCluster("k1").ReadOnly)
}

// A merge that cannot be saved changes nothing, in memory either.
func TestMergeParked_UnwritableChangesNothing(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1, "heldContextNames": ["prod"], "legacyContexts": {"prod": {"cluster": {"readOnly": true}}}}`))
	testza.AssertNoError(t, os.Chmod(filepath.Dir(p), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(p), 0o700) })
	testza.AssertNotNil(t, cfg.MergeParked("prod", "k1"))
	testza.AssertNil(t, cfg.Clusters["k1"])
	testza.AssertEqual(t, []string{"prod"}, cfg.HeldNames())
	testza.AssertTrue(t, cfg.HeldReadOnly("prod"))
}

// Parked twice under a global read-only setting, an older build's explicit
// writable entry does not lower a parked entry that set nothing (it
// resolved to read-only): the more protective wins (model seed 1708).
func TestPark_TwiceKeepsTheProtectiveReadOnly(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1, "readOnly": true, "heldContextNames": ["prod"], "heldContexts": {"prod": {"id": "kp"}},
		"clusters": {"prod": {"displayName": "new", "readOnly": false}},
		"legacyContexts": {"prod": {"cluster": {"displayName": "old"}}}}`))
	testza.AssertTrue(t, cfg.HeldReadOnly("prod"))
	testza.AssertNoError(t, cfg.Park([]string{"prod"}, nil))
	sameJSON(t, json.RawMessage(`{"prod": {"cluster": {"displayName": "new", "readOnly": true}}}`), members(t, fileBytes(t, p))["legacyContexts"])
	testza.AssertTrue(t, cfg.HeldReadOnly("prod"))
}
