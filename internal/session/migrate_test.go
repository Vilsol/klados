package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const eksName = "arn:aws:eks:eu-west-1:123456789012:cluster/prod"

// fixtureIDs is what cluster.Manager.ResolveName gives the fixture's names
// (internal/config/migrate_test.go has the same table).
var fixtureIDs = map[string]string{
	eksName:           "k0000000001",
	"team/dev":        "k0000000002",
	"admin@kind-kind": "k0000000003",
	"my cluster":      "k0000000004",
	"生产-クラスター":        "k0000000005",
	"shared":          "k0000000006",
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "session-v0.json"))
	testza.AssertNoError(t, err)
	return data
}

// loadFile writes data as session.json in a fresh XDG_STATE_HOME and loads
// it. The session is not closed at cleanup: Close saves.
func loadFile(t *testing.T, data []byte) (*Session, string) {
	t.Helper()
	withTempXDG(t)
	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	if data != nil {
		testza.AssertNoError(t, os.WriteFile(p, data, 0o644))
	}
	s, err := Load()
	testza.AssertNoError(t, err)
	return s, p
}

func members(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(data, &m))
	return m
}

func sameJSON(t *testing.T, want string, got json.RawMessage, msg ...any) {
	t.Helper()
	var a, b any
	testza.AssertNoError(t, json.Unmarshal([]byte(want), &a))
	testza.AssertNoError(t, json.Unmarshal(got, &b), msg...)
	testza.AssertEqual(t, a, b, msg...)
}

func fileBytes(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	return data
}

func tabJSON(t *testing.T, fixture []byte, i int) string {
	t.Helper()
	var tabs []json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(members(t, fixture)["openTabs"], &tabs))
	return string(tabs[i])
}

func TestMigrateContextKeys_Fixture(t *testing.T) {
	fixture := readFixture(t)
	s, p := loadFile(t, fixture)
	testza.AssertEqual(t, 0, s.SchemaVersion)
	testza.AssertEqual(t, []string{"admin@kind-kind", eksName, "gone-context", "in-cluster", "my cluster", "shared", "team/dev", "生产-クラスター"}, s.PendingContextKeys())

	testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))

	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p+".bak")))
	got := members(t, fileBytes(t, p))
	sameJSON(t, `1`, got["schemaVersion"])
	sameJSON(t, `["k0000000001", "k0000000002", "k0000000006"]`, got["connectedClusters"])
	_, hasLast := got["lastActiveContext"]
	testza.AssertFalse(t, hasLast)
	sameJSON(t, `{"k0000000001": "payments", "k0000000002": "default", "k0000000005": "生产"}`, got["activeNamespaces"])
	sameJSON(t, `[
		{"clusterContext": "k0000000001", "gvr": "core.v1.pods", "namespace": "payments", "name": "", "scrollPosition": 120.5},
		{"clusterContext": "k0000000004", "gvr": "core.v1.pods", "namespace": "default", "name": "web-0", "futureTabField": true},
		{"clusterContext": "k0000000003", "gvr": "core.v1.services", "namespace": "default", "name": ""}
	]`, got["openTabs"])
	sameJSON(t, `1`, got["activeTab"], "still the tab it pointed at")
	sameJSON(t, `{
		"gone-context": {"connected": true, "lastActive": true, "activeNamespace": "legacy-ns", "openTabs": [`+tabJSON(t, fixture, 1)+`]},
		"in-cluster": {"activeNamespace": "klados"}
	}`, got["legacyContexts"])
	old := members(t, fixture)
	for _, key := range []string{"sidebarCollapsed", "terminalFontSize", "sidebarWidth", "window", "futureSessionField"} {
		sameJSON(t, string(old[key]), got[key], key)
	}

	testza.AssertEqual(t, CurrentSchemaVersion, s.SchemaVersion)
	testza.AssertEqual(t, "payments", s.ActiveNamespaces["k0000000001"])
	testza.AssertEqual(t, "k0000000004", s.OpenTabs[1].ClusterContext)
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, s.LegacyNames())
	testza.AssertNil(t, s.PendingContextKeys())
}

func TestMigrateContextKeys_ActiveTabMoved(t *testing.T) {
	for _, tc := range []struct {
		name         string
		tabs         string
		active, want int
	}{
		{"the active tab is legacy: the next one", `[{"clusterContext":"a"},{"clusterContext":"x"},{"clusterContext":"b"}]`, 1, 1},
		{"the last tab is active and legacy", `[{"clusterContext":"a"},{"clusterContext":"x"}]`, 1, 0},
		{"every tab is legacy", `[{"clusterContext":"x"},{"clusterContext":"y"}]`, 1, 0},
		{"tabs after the active one are legacy", `[{"clusterContext":"a"},{"clusterContext":"x"}]`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := loadFile(t, fmt.Appendf(nil, `{"openTabs": %s, "activeTab": %d}`, tc.tabs, tc.active))
			testza.AssertNoError(t, s.MigrateContextKeys(map[string]string{"a": "ka", "b": "kb"}))
			sameJSON(t, fmt.Sprint(tc.want), members(t, fileBytes(t, p))["activeTab"])
		})
	}
}

func TestMigrateContextKeys_IsDoneOnce(t *testing.T) {
	s, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))
	migrated := fileBytes(t, p)
	testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))
	testza.AssertEqual(t, string(migrated), string(fileBytes(t, p)))

	again, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertNil(t, again.PendingContextKeys())
	testza.AssertNoError(t, again.MigrateContextKeys(fixtureIDs))
	testza.AssertEqual(t, string(migrated), string(fileBytes(t, p)))
	again.Update(func(s *Session) { s.SidebarWidth = 300 })
	testza.AssertNoError(t, again.Close())
	saved := members(t, fileBytes(t, p))
	sameJSON(t, `300`, saved["sidebarWidth"])
	for _, key := range []string{"openTabs", "legacyContexts", "futureSessionField", "activeNamespaces"} {
		sameJSON(t, string(members(t, migrated)[key]), saved[key], key)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, entries, 2, "session.json and one backup")
}

func TestMigrateContextKeys_BackupFails(t *testing.T) {
	fixture := readFixture(t)
	s, p := loadFile(t, fixture)
	dir := filepath.Dir(p)
	testza.AssertNoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	testza.AssertNotNil(t, s.MigrateContextKeys(fixtureIDs))
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p)))
	testza.AssertEqual(t, "payments", s.ActiveNamespaces["k0000000001"], "the process runs on the migrated state")
	testza.AssertNoError(t, os.Chmod(dir, 0o755))
	err := s.Close()
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, string(fixture), string(fileBytes(t, p)))
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, entries, 1)
}

func TestMigrateContextKeys_NewerFileIsNeverWritten(t *testing.T) {
	file := []byte(`{"schemaVersion": 7, "lastActiveContext": "prod", "connectedClusters": ["prod"], "fromTheFuture": 1}`)
	s, p := loadFile(t, file)
	testza.AssertNil(t, s.PendingContextKeys())
	testza.AssertNoError(t, s.MigrateContextKeys(map[string]string{"prod": "k1"}))
	testza.AssertNoError(t, s.MergeParked("prod", "k1", true))
	testza.AssertNoError(t, s.Park([]string{"prod"}))
	s.Update(func(s *Session) { s.SidebarWidth = 1 })
	err := s.Close()
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "newer")
	testza.AssertEqual(t, string(file), string(fileBytes(t, p)))
	_, err = os.Stat(p + ".bak")
	testza.AssertTrue(t, os.IsNotExist(err))
}

func TestMigrateContextKeys_NoUsableFile(t *testing.T) {
	for name, data := range map[string][]byte{"missing": nil, "empty": {}, "corrupt": []byte(`{"openTabs": [`)} {
		t.Run(name, func(t *testing.T) {
			s, p := loadFile(t, data)
			testza.AssertEqual(t, CurrentSchemaVersion, s.SchemaVersion)
			testza.AssertNil(t, s.PendingContextKeys())
			testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))
			testza.AssertNoError(t, s.Close())
			sameJSON(t, `1`, members(t, fileBytes(t, p))["schemaVersion"])
			entries, err := os.ReadDir(filepath.Dir(p))
			testza.AssertNoError(t, err)
			if data == nil {
				testza.AssertLen(t, entries, 1)
			} else {
				testza.AssertLen(t, entries, 2, "the unreadable file is kept aside")
			}
		})
	}
}

// Merging parked state never connects and never makes a context the one
// reconnected at start; its namespace goes where the id has none; its tabs
// reopen at once at a start, else at the next start.
func TestMergeParked(t *testing.T) {
	fixture := readFixture(t)
	for _, withTabs := range []bool{true, false} {
		t.Run(fmt.Sprint("tabs ", withTabs), func(t *testing.T) {
			s, p := loadFile(t, fixture)
			testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))
			testza.AssertEqual(t, ParkedState{Namespace: true, Tabs: 1, Connected: true}, s.Parked("gone-context"))
			testza.AssertNoError(t, s.MergeParked("gone-context", "k7", withTabs))
			got := members(t, fileBytes(t, p))
			sameJSON(t, `["k0000000001", "k0000000002", "k0000000006"]`, got["connectedClusters"], "merging never connects")
			_, hasLast := got["lastActiveContext"]
			testza.AssertFalse(t, hasLast, "merging never makes a context the one reconnected at start")
			sameJSON(t, `"legacy-ns"`, members(t, got["activeNamespaces"])["k7"])
			sameJSON(t, `{"in-cluster": {"activeNamespace": "klados"}}`, got["legacyContexts"])
			var tabs []map[string]any
			testza.AssertNoError(t, json.Unmarshal(got["openTabs"], &tabs))
			want := map[string]any{"clusterContext": "k7", "gvr": "apps.v1.deployments", "namespace": "", "name": ""}
			if withTabs {
				testza.AssertLen(t, tabs, 4)
				testza.AssertEqual(t, want, tabs[3])
				_, pending := got["pendingTabs"]
				testza.AssertFalse(t, pending)
				return
			}
			testza.AssertLen(t, tabs, 3, "a running frontend saves its own tabs: they wait for a start")
			s.RestorePendingTabs()
			testza.AssertLen(t, s.OpenTabs, 4)
			testza.AssertEqual(t, "k7", s.OpenTabs[3].ClusterContext)
			testza.AssertNil(t, s.PendingTabs)
		})
	}
}

// The context's own state wins: a namespace chosen since stays, and the
// parked one is merged away.
func TestMergeParked_NeverOverwrites(t *testing.T) {
	s, p := loadFile(t, readFixture(t))
	testza.AssertNoError(t, s.MigrateContextKeys(fixtureIDs))
	s.Update(func(s *Session) {
		s.LastActiveContext = "k0000000002"
		s.ActiveNamespaces["k7"] = "chosen since"
	})
	testza.AssertNoError(t, s.MergeParked("gone-context", "k7", true))
	got := members(t, fileBytes(t, p))
	sameJSON(t, `"k0000000002"`, got["lastActiveContext"], "a context active since wins")
	sameJSON(t, `"chosen since"`, members(t, got["activeNamespaces"])["k7"])
	_, parked := members(t, got["legacyContexts"])["gone-context"]
	testza.AssertFalse(t, parked)
	testza.AssertNoError(t, s.Close())
}

// A file an older version wrote after a downgrade holds a name and the id it
// resolves to: the id's entry stays and the name's becomes legacy.
func TestMigrateContextKeys_ActiveNamespaceConflict(t *testing.T) {
	s, p := loadFile(t, []byte(`{"activeNamespaces": {"k1": "since", "prod": "before"}}`))
	testza.AssertNoError(t, s.MigrateContextKeys(map[string]string{"k1": "k1", "prod": "k1"}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, `{"k1": "since"}`, got["activeNamespaces"])
	sameJSON(t, `{"prod": {"activeNamespace": "before"}}`, got["legacyContexts"])
	testza.AssertNoError(t, s.Close())
}

// The migration parks a name's state wherever it is (connection, last
// active context, namespace, tabs); Park does the same for a migrated file
// that keeps state under a name (an older build's), keeping earlier parked
// tabs; Discard deletes it.
func TestPark(t *testing.T) {
	s, p := loadFile(t, []byte(`{"connectedClusters": ["prod", "k1"], "lastActiveContext": "prod", "activeNamespaces": {"prod": "ns"}, "openTabs": [{"clusterContext": "prod", "gvr": "core.v1.pods"}, {"clusterContext": "k1", "gvr": "core.v1.pods"}], "activeTab": 1}`))
	testza.AssertNoError(t, s.MigrateContextKeys(map[string]string{"k1": "k1"}))
	got := members(t, fileBytes(t, p))
	sameJSON(t, `["k1"]`, got["connectedClusters"])
	_, last := got["lastActiveContext"]
	testza.AssertFalse(t, last)
	sameJSON(t, `{}`, got["activeNamespaces"])
	testza.AssertEqual(t, []string{"k1"}, s.ContextKeys())
	testza.AssertEqual(t, 0, s.ActiveTab, "follows its tab")
	testza.AssertEqual(t, ParkedState{Namespace: true, Tabs: 1, Connected: true}, s.Parked("prod"))

	s.Update(func(s *Session) {
		s.LastActiveContext = "prod"
		s.ActiveNamespaces["prod"] = "newer"
		s.OpenTabs = append(s.OpenTabs, TabState{ClusterContext: "prod", GVR: "apps.v1.deployments"})
	})
	testza.AssertEqual(t, []string{"k1", "prod"}, s.ContextKeys())
	testza.AssertNoError(t, s.Park([]string{"prod"}))
	got = members(t, fileBytes(t, p))
	sameJSON(t, `{"prod": {"connected": true, "lastActive": true, "activeNamespace": "newer", "openTabs": [{"clusterContext": "prod", "gvr": "core.v1.pods", "namespace": "", "name": ""}, {"clusterContext": "prod", "gvr": "apps.v1.deployments", "namespace": "", "name": ""}]}}`, got["legacyContexts"])
	testza.AssertEqual(t, []string{"k1"}, s.ContextKeys())

	testza.AssertNoError(t, s.DiscardParked("prod"))
	got = members(t, fileBytes(t, p))
	_, parked := got["legacyContexts"]
	testza.AssertFalse(t, parked)
	testza.AssertNoError(t, s.Close())
}
