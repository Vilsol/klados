package config

import (
	"encoding/json"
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
	testza.AssertNoError(t, cfg.AttachLegacy(map[string]string{"prod": "k1"}))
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

func TestAttachLegacy(t *testing.T) {
	cfg, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	before := members(t, members(t, fileBytes(t, p))["legacyContexts"])

	testza.AssertNoError(t, cfg.AttachLegacy(map[string]string{"gone-context": "k0000000007", "unrelated": "k9"}))
	got := members(t, fileBytes(t, p))
	gone := members(t, before["gone-context"])
	sameJSON(t, gone["cluster"], members(t, got["clusters"])["k0000000007"])
	sameJSON(t, gone["metrics"], members(t, got["metrics"])["k0000000007"])
	sameJSON(t, gone["portForwards"], members(t, got["portForwards"])["k0000000007"])
	_, hasStartup := got["startupCluster"]
	testza.AssertFalse(t, hasStartup, "a legacy startup cluster never attaches: it would connect at the next start")
	sameJSON(t, json.RawMessage(`{"in-cluster": {"cluster": {"readOnly": true}}}`), got["legacyContexts"])
	testza.AssertEqual(t, "Gone", *cfg.Clusters["k0000000007"].DisplayName)
	testza.AssertEqual(t, "", cfg.StartupCluster)
	testza.AssertEqual(t, []string{"in-cluster"}, cfg.LegacyNames())
}

// Attached saved port-forwards are disabled: attaching never opens one.
func TestAttachLegacy_ForwardsAttachDisabled(t *testing.T) {
	fwd := `"id": "pf", "namespace": "db", "resource": "pods", "targetKind": "pod", "targetName": "pg-0", "localPort": 5432, "remotePort": 5432, "future": 1`
	cfg, p := loadFile(t, []byte(`{"portForwards": {"prod": [{`+fwd+`, "enabled": true}]}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{}, nil))
	testza.AssertNoError(t, cfg.AttachLegacy(map[string]string{"prod": "k1"}))
	sameJSON(t, json.RawMessage(`[{`+fwd+`, "enabled": false}]`), members(t, members(t, fileBytes(t, p))["portForwards"])["k1"])
	testza.AssertFalse(t, cfg.PortForwards["k1"][0].Enabled)
}

// A file newer than this version, or one not migrated, is never attached to.
func TestAttachLegacy_OnlyCurrentVersion(t *testing.T) {
	for _, file := range []string{
		`{"schemaVersion": 2, "legacyContexts": {"prod": {"cluster": {"displayName": "P"}}}}`,
		`{"legacyContexts": {"prod": {"cluster": {"displayName": "P"}}}}`,
	} {
		cfg, p := loadFile(t, []byte(file))
		before := fileBytes(t, p)
		_ = cfg.AttachLegacy(map[string]string{"prod": "k1"})
		testza.AssertNil(t, cfg.Clusters["k1"], file)
		testza.AssertEqual(t, []string{"prod"}, cfg.LegacyNames())
		testza.AssertEqual(t, string(before), string(fileBytes(t, p)))
	}
}

func TestAttachLegacy_NeverOverwrites(t *testing.T) {
	cfg, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, cfg.MigrateContextKeys(fixtureIDs, nil))
	testza.AssertNoError(t, cfg.Update(func(c *Config) {
		c.Clusters["k7"] = &ClusterPrefs{DisplayName: new("set since")}
		c.StartupCluster = eksID
	}))

	testza.AssertNoError(t, cfg.AttachLegacy(map[string]string{"gone-context": "k7"}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"displayName": "set since"}`), members(t, got["clusters"])["k7"])
	sameJSON(t, json.RawMessage(`"`+eksID+`"`), got["startupCluster"], "a startup cluster chosen since wins")
	testza.AssertNotNil(t, members(t, got["metrics"])["k7"])
	legacy := members(t, got["legacyContexts"])
	sameJSON(t, json.RawMessage(`{"cluster": {"displayName": "Gone"}}`), legacy["gone-context"], "the entry that did not attach stays")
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

// A held name stays under the name, recorded as held (one list, for both
// files), until it is released: then it moves to the id, the held entry
// winning over one the id has meanwhile (that one becomes legacy), or
// becomes legacy state, once.
func TestHeldNames_MigrateAndRelease(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"startupCluster": "prod", "clusters": {"prod": {"displayName": "P"}, "dev": {"displayName": "D"}, "gone": {"displayName": "G"}, "k1": {"displayName": "id"}}, "metrics": {"dev": {"prometheusUrl": "http://d"}}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{"k1": "k1"}, []string{"prod", "dev", "absent"}))
	testza.AssertNoError(t, cfg.HoldNames([]string{"prod", "dev", "absent"}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"prod": {"displayName": "P"}, "dev": {"displayName": "D"}, "k1": {"displayName": "id"}}`), got["clusters"])
	sameJSON(t, json.RawMessage(`"prod"`), got["startupCluster"])
	sameJSON(t, json.RawMessage(`["absent", "dev", "prod"]`), got["heldContextNames"], "every held name: the session may store under it")
	sameJSON(t, json.RawMessage(`{"gone": {"cluster": {"displayName": "G"}}}`), got["legacyContexts"])

	// An edit during the hold goes to the held entry.
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Clusters["prod"].AccentColor = new("#ff0000") }))
	// dev's id got an entry meanwhile (a write by id): the held one wins.
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Clusters["k-dev"] = &ClusterPrefs{DisplayName: new("since")} }))

	testza.AssertNoError(t, cfg.ReleaseHeld(map[string]string{"prod": "k-prod"}, nil))
	got = members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"displayName": "P", "accentColor": "#ff0000"}`), members(t, got["clusters"])["k-prod"])
	sameJSON(t, json.RawMessage(`"k-prod"`), got["startupCluster"], "the startup cluster moves with the name")
	sameJSON(t, json.RawMessage(`["absent", "dev"]`), got["heldContextNames"])
	testza.AssertEqual(t, []string{"absent", "dev"}, cfg.HeldNames())

	testza.AssertNoError(t, cfg.ReleaseHeld(map[string]string{"dev": "k-dev"}, []string{"absent"}))
	got = members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"displayName": "D"}`), members(t, got["clusters"])["k-dev"], "the entry in effect during the hold wins")
	sameJSON(t, json.RawMessage(`{"prometheusUrl": "http://d"}`), members(t, got["metrics"])["k-dev"])
	sameJSON(t, json.RawMessage(`{"cluster": {"displayName": "since"}}`), members(t, got["legacyContexts"])["dev"], "the other is kept as legacy state")
	_, still := got["heldContextNames"]
	testza.AssertFalse(t, still, "the marks are cleared")
	testza.AssertLen(t, cfg.HeldNames(), 0)

	// Released names never move again.
	before := fileBytes(t, p)
	testza.AssertNoError(t, cfg.ReleaseHeld(map[string]string{"prod": "k-other", "dev": "k-other"}, []string{"prod"}))
	testza.AssertEqual(t, string(before), string(fileBytes(t, p)))
}

// A held name released with no context to move to becomes legacy state.
func TestHeldNames_ReleaseToLegacy(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"startupCluster": "prod", "clusters": {"prod": {"displayName": "P"}}}`))
	testza.AssertNoError(t, cfg.MigrateContextKeys(map[string]string{}, []string{"prod"}))
	testza.AssertNoError(t, cfg.HoldNames([]string{"prod"}))
	testza.AssertNoError(t, cfg.ReleaseHeld(nil, []string{"prod"}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"prod": {"cluster": {"displayName": "P"}, "startupCluster": true}}`), got["legacyContexts"])
	testza.AssertLen(t, cfg.HeldNames(), 0)
}
