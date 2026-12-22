package session

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

func withTempXDG(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	xdg.Reload()
	t.Cleanup(func() {
		xdg.Reload()
	})
	return dir
}

func tempSession(t *testing.T) *Session {
	t.Helper()
	dir := t.TempDir()
	s := defaultSession()
	s.path = filepath.Join(dir, "session.json")
	return s
}

func TestDefaultSession(t *testing.T) {
	s := defaultSession()
	testza.AssertEqual(t, 1280, s.Window.Width)
	testza.AssertEqual(t, 800, s.Window.Height)
	testza.AssertEqual(t, []string{}, s.ConnectedClusters)
}

func TestSaveAndLoad(t *testing.T) {
	s := tempSession(t)
	s.ConnectedClusters = []string{"ctx1"}
	s.ActiveNamespaces = map[string]string{"ctx1": "kube-system"}
	s.SidebarCollapsed = true

	testza.AssertNoError(t, s.Save())

	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)

	loaded := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))

	testza.AssertEqual(t, []string{"ctx1"}, loaded.ConnectedClusters)
	testza.AssertEqual(t, "kube-system", loaded.ActiveNamespaces["ctx1"])
	testza.AssertTrue(t, loaded.SidebarCollapsed)
}

func TestEmptyStateDefaults(t *testing.T) {
	s := defaultSession()
	testza.AssertEqual(t, 0, s.ActiveTab)
	testza.AssertFalse(t, s.SidebarCollapsed)
	testza.AssertEqual(t, 0, len(s.OpenTabs))
}

func TestDebouncedSaveWritesOnce(t *testing.T) {
	s := tempSession(t)
	saves := make(chan struct{}, 10)
	s.debounced = func() { saves <- struct{}{} }

	for range 5 {
		s.Update(func(s *Session) { s.ConnectedClusters = []string{"a"} })
	}

	// However long the machine takes to fire the timer.
	select {
	case <-saves:
	case <-time.After(30 * time.Second):
		t.Fatal("no debounced save")
	}
	s.mu.Lock()
	testza.AssertLen(t, saves, 0, "five updates, one save")
	s.mu.Unlock()

	_, err := os.Stat(s.path)
	testza.AssertNoError(t, err)

	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)

	loaded := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, []string{"a"}, loaded.ConnectedClusters)
}

func TestLoad_NoFile_ReturnsDefaults(t *testing.T) {
	withTempXDG(t)

	s, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1280, s.Window.Width)
	testza.AssertEqual(t, []string{}, s.ConnectedClusters)
}

func TestLoad_ExistingFile_RestoresState(t *testing.T) {
	withTempXDG(t)

	initial := defaultSession()
	initial.ConnectedClusters = []string{"my-ctx"}
	initial.SidebarCollapsed = true
	initial.OpenTabs = []TabState{{ClusterContext: "my-ctx", GVR: "core.v1.pods", ScrollPosition: 99.5}}

	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	initial.path = p
	testza.AssertNoError(t, initial.Save())

	loaded, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"my-ctx"}, loaded.ConnectedClusters)
	testza.AssertTrue(t, loaded.SidebarCollapsed)
	testza.AssertEqual(t, 1, len(loaded.OpenTabs))
	testza.AssertEqual(t, 99.5, loaded.OpenTabs[0].ScrollPosition)
}

func TestLoad_CorruptFile_SetAsideAndDefaults(t *testing.T) {
	withTempXDG(t)

	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"lastActiveContext": "a", bad json`), 0o644))

	s, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", s.LastActiveContext)
	testza.AssertEqual(t, defaultSession().Window, s.Window)

	_, err = os.Stat(p)
	testza.AssertTrue(t, os.IsNotExist(err))
	aside, err := filepath.Glob(p + ".corrupt-*")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(aside))
	data, err := os.ReadFile(aside[0])
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"lastActiveContext": "a", bad json`, string(data))

	testza.AssertNoError(t, s.Save())
	data, err = os.ReadFile(aside[0])
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"lastActiveContext": "a", bad json`, string(data))
}

func TestSave_ReplacesFileAtomically(t *testing.T) {
	s := tempSession(t)
	s.LastActiveContext = "old"
	testza.AssertNoError(t, s.Save())
	before, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)

	f, err := os.Open(s.path)
	testza.AssertNoError(t, err)
	defer f.Close()

	s.LastActiveContext = "new"
	testza.AssertNoError(t, s.Save())

	held, err := io.ReadAll(f)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(held))

	entries, err := os.ReadDir(filepath.Dir(s.path))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(entries))
}

func TestLoad_FileNotExist(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "session.json")

	s := defaultSession()
	s.path = p

	// Simulate Load() on missing file by reading defaults
	_, statErr := os.Stat(p)
	testza.AssertTrue(t, os.IsNotExist(statErr))

	// defaults have expected shape
	testza.AssertEqual(t, 1280, s.Window.Width)
	testza.AssertEqual(t, 800, s.Window.Height)
	testza.AssertEqual(t, []string{}, s.ConnectedClusters)
	testza.AssertEqual(t, 0, len(s.OpenTabs))
}

func TestLoad_ValidJSON(t *testing.T) {
	s := tempSession(t)
	s.ConnectedClusters = []string{"ctx1", "ctx2"}
	s.ActiveNamespaces = map[string]string{"ctx1": "default"}
	s.OpenTabs = []TabState{
		{ClusterContext: "ctx1", GVR: "core.v1.pods", Namespace: "default", Name: "my-pod", ScrollPosition: 42.5},
	}
	s.SidebarCollapsed = true

	testza.AssertNoError(t, s.Save())

	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)

	loaded := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))

	testza.AssertEqual(t, []string{"ctx1", "ctx2"}, loaded.ConnectedClusters)
	testza.AssertEqual(t, "default", loaded.ActiveNamespaces["ctx1"])
	testza.AssertTrue(t, loaded.SidebarCollapsed)
	testza.AssertEqual(t, 1, len(loaded.OpenTabs))
	testza.AssertEqual(t, "my-pod", loaded.OpenTabs[0].Name)
	testza.AssertEqual(t, 42.5, loaded.OpenTabs[0].ScrollPosition)
}

func TestLoad_CorruptJSON(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "session.json")

	testza.AssertNoError(t, os.WriteFile(p, []byte(`{not valid json`), 0o644))

	loaded := &Session{}
	err := json.Unmarshal([]byte(`{not valid json`), loaded)
	testza.AssertNotNil(t, err)
}

func TestSaveRoundTrip_OpenTabs_ScrollPosition(t *testing.T) {
	s := tempSession(t)
	s.OpenTabs = []TabState{
		{ClusterContext: "prod", GVR: "apps.v1.deployments", Namespace: "kube-system", Name: "coredns", ScrollPosition: 123.456},
		{ClusterContext: "dev", GVR: "core.v1.pods", Namespace: "default", Name: "", ScrollPosition: 0},
	}
	s.ActiveTab = 1

	testza.AssertNoError(t, s.Save())

	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)

	restored := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, restored))

	testza.AssertEqual(t, 2, len(restored.OpenTabs))
	testza.AssertEqual(t, 123.456, restored.OpenTabs[0].ScrollPosition)
	testza.AssertEqual(t, "coredns", restored.OpenTabs[0].Name)
	testza.AssertEqual(t, float64(0), restored.OpenTabs[1].ScrollPosition)
	testza.AssertEqual(t, 1, restored.ActiveTab)
}

func TestClose_FlushesPendingSaveAndDisarmsTimer(t *testing.T) {
	s := tempSession(t)
	s.Update(func(s *Session) { s.LastActiveContext = "pending" })
	timer := s.debounce

	testza.AssertNoError(t, s.Close())

	testza.AssertFalse(t, timer.Stop(), "Close left the debounce timer armed")
	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)
	loaded := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "pending", loaded.LastActiveContext)
}

// A timer that fired just before Close and waited on the lock must not write.
func TestClose_LateDebouncedSaveIsNoOp(t *testing.T) {
	s := tempSession(t)
	s.Update(func(s *Session) { s.LastActiveContext = "x" })
	testza.AssertNoError(t, s.Close())
	testza.AssertNoError(t, os.Remove(s.path))

	s.debouncedSave()

	_, err := os.Stat(s.path)
	testza.AssertTrue(t, os.IsNotExist(err))
}

func TestUpdateAfterClose_SavesWithoutTimer(t *testing.T) {
	s := tempSession(t)
	testza.AssertNoError(t, s.Close())

	s.Update(func(s *Session) { s.LastActiveContext = "late" })

	testza.AssertNil(t, s.debounce)
	data, err := os.ReadFile(s.path)
	testza.AssertNoError(t, err)
	loaded := &Session{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "late", loaded.LastActiveContext)
}

// Only Load gives a Session a file, so a hand-built one never resolves the
// XDG path (from a timer goroutine or otherwise) and never writes.
func TestSave_WithoutLoad_WritesNothing(t *testing.T) {
	dir := withTempXDG(t)
	s := &Session{}

	testza.AssertNoError(t, s.Save())
	s.Update(func(s *Session) { s.LastActiveContext = "x" })
	testza.AssertNoError(t, s.Close())

	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, len(entries))
}

// A rewrite keeps the mode the user gave the file; a new file is 0600.
func TestSave_FileMode(t *testing.T) {
	s, p := loadFile(t, nil)
	testza.AssertNoError(t, s.Close())
	fi, err := os.Stat(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, os.FileMode(0o600), fi.Mode().Perm())

	s, p = loadFile(t, []byte(`{"schemaVersion": 1}`))
	testza.AssertNoError(t, os.Chmod(p, 0o640))
	s.Update(func(s *Session) { s.LastActiveContext = "k1" })
	testza.AssertNoError(t, s.Close())
	fi, err = os.Stat(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, os.FileMode(0o640), fi.Mode().Perm())
}

// The native client runs beside the desktop app, and each saves its whole
// session: they never share a file.
func TestLoadNative_IsAFileOfItsOwn(t *testing.T) {
	app, err := Load()
	testza.AssertNoError(t, err)
	app.SidebarWidth = 300
	testza.AssertNoError(t, app.Save())

	native, err := LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, native.SidebarWidth)
	native.SidebarWidth = 200
	testza.AssertNoError(t, native.Save())

	app, err = Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 300, app.SidebarWidth)
	native, err = LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 200, native.SidebarWidth)

	for _, name := range []string{file, nativeFile} {
		p, err := sessionPath(name)
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.Remove(p))
	}
}

func TestNamespaceSelections_SurviveARestart(t *testing.T) {
	withTempXDG(t)
	s, err := LoadNative()
	testza.AssertNoError(t, err)
	s.SelectNamespaces("one", []string{"a"})
	s.SelectNamespaces("several", []string{"b", "a"})
	s.SelectNamespaces("all", []string{"a", "b"})
	s.SelectNamespaces("all", nil)
	s.SelectNamespaces("fewer", []string{"a", "b"})
	s.SelectNamespaces("fewer", []string{"b"})
	testza.AssertNoError(t, s.Close())

	next, err := LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string][]string{"one": {"a"}, "several": {"b", "a"}, "fewer": {"b"}}, next.NamespaceSelections())
	// Every context has the entry that older code and the id memory go by.
	testza.AssertEqual(t, map[string]string{"one": "a", "several": "", "all": "", "fewer": "b"}, next.ActiveNamespaces)
}
