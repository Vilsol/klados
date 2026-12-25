package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

func withTempXDG(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	xdg.Reload()
	t.Cleanup(func() {
		xdg.Reload()
	})
}

func tempConfig(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	cfg := DefaultConfig()
	cfg.path = filepath.Join(dir, "config.json")
	return cfg
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	testza.AssertEqual(t, "system", cfg.Theme)
	testza.AssertEqual(t, []string{}, cfg.KubeconfigPaths)
}

func TestSaveAndLoad(t *testing.T) {
	cfg := tempConfig(t)
	cfg.Theme = "dark"
	cfg.KubeconfigPaths = []string{"/tmp/kube"}

	testza.AssertNoError(t, cfg.Save())

	loaded := &Config{path: cfg.path}
	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, loaded))

	testza.AssertEqual(t, "dark", loaded.Theme)
	testza.AssertEqual(t, []string{"/tmp/kube"}, loaded.KubeconfigPaths)
}

func TestSaveCreatesDirectories(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		Theme: "light",
		path:  filepath.Join(dir, "nested", "config.json"),
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "light", loaded.Theme)
}

func TestCorruptJSONReturnsError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	testza.AssertNoError(t, os.WriteFile(p, []byte("{invalid json"), 0o644))

	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, json.Unmarshal(data, &Config{}))
}

func TestUpdateConcurrency(t *testing.T) {
	cfg := tempConfig(t)

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cfg.Update(func(c *Config) {
				c.Theme = "dark"
			})
		}()
	}
	wg.Wait()

	testza.AssertEqual(t, "dark", cfg.Theme)
}

func TestLoad_CorruptFile_SetAsideAndDefaults(t *testing.T) {
	withTempXDG(t)

	p, err := configPath()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	corrupt := `{"theme": "dark", "kubeconfigPaths": [`
	testza.AssertNoError(t, os.WriteFile(p, []byte(corrupt), 0o644))

	cfg, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "system", cfg.Theme)
	testza.AssertEqual(t, defaultVolumeBrowser(), cfg.VolumeBrowser)

	_, err = os.Stat(p)
	testza.AssertTrue(t, os.IsNotExist(err))
	aside, err := filepath.Glob(p + ".corrupt-*")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(aside))
	data, err := os.ReadFile(aside[0])
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, corrupt, string(data))

	testza.AssertNoError(t, cfg.Save())
	data, err = os.ReadFile(aside[0])
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, corrupt, string(data))
}

func TestLoad_CorruptFileThatCannotBeMovedFails(t *testing.T) {
	withTempXDG(t)

	p, err := configPath()
	testza.AssertNoError(t, err)
	dir := filepath.Dir(p)
	testza.AssertNoError(t, os.MkdirAll(dir, 0o755))
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{bad json`), 0o644))
	testza.AssertNoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	_, err = Load()
	testza.AssertNotNil(t, err)
	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{bad json`, string(data))
}

func TestSave_ReplacesFileAtomically(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, cfg.Save())
	before, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	f, err := os.Open(cfg.path)
	testza.AssertNoError(t, err)
	defer f.Close()

	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Theme = "dark" }))

	held, err := io.ReadAll(f)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(held))

	entries, err := os.ReadDir(filepath.Dir(cfg.path))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(entries))
}

func TestLoad_NoFile_ReturnsDefaults(t *testing.T) {
	withTempXDG(t)

	cfg, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "system", cfg.Theme)
	testza.AssertEqual(t, []string{}, cfg.KubeconfigPaths)
}

func TestLoad_ExistingFile_RestoresState(t *testing.T) {
	withTempXDG(t)

	// Write config
	initial := DefaultConfig()
	initial.Theme = "dark"
	initial.KubeconfigPaths = []string{"/home/user/.kube/config"}

	p, err := configPath()
	testza.AssertNoError(t, err)
	initial.path = p
	testza.AssertNoError(t, initial.Save())

	loaded, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "dark", loaded.Theme)
	testza.AssertEqual(t, []string{"/home/user/.kube/config"}, loaded.KubeconfigPaths)
}

func TestInsecureRegistries_RoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNil(t, cfg.InsecureRegistries)

	cfg.InsecureRegistries = []string{"localhost:5000", "registry.internal"}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, []string{"localhost:5000", "registry.internal"}, loaded.InsecureRegistries)
}

func TestInsecureRegistries_NilOmitted(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(data), "insecureRegistries"))
}

func TestColumnPrefsRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.ColumnPrefs = map[string]*GVRColumnPrefs{
		"core.v1.pods": {
			Columns: map[string]ColumnSettings{
				"Name":      {Width: 200},
				"Namespace": {},
			},
			Order: []string{"Name", "Namespace", "Age"},
			Sort:  &SortPrefs{Column: "Name", Direction: "asc"},
		},
	}

	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, cfg.ColumnPrefs, loaded.ColumnPrefs)
}

func TestMissingColumnPrefsDefaultsGracefully(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"theme":"dark"}`), 0o644))

	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertNil(t, loaded.ColumnPrefs)
}

func TestCompactRowsDefault(t *testing.T) {
	cfg := DefaultConfig()
	testza.AssertFalse(t, cfg.CompactRows)
}

func TestReadOnly_RoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.ReadOnly = true
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.Contains(string(data), `"readOnly": true`))

	loaded := &Config{path: cfg.path}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertTrue(t, loaded.ReadOnly)

	// false (zero value) should be omitted
	cfg.ReadOnly = false
	testza.AssertNoError(t, cfg.Save())
	data, err = os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(data), `"readOnly": true`))
}

func TestClusterPrefsRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	readOnly := true
	accentColor := "#ff6b6b"
	displayName := "Production"
	cfg.Clusters = map[string]*ClusterPrefs{
		"prod": {
			ReadOnly:    &readOnly,
			AccentColor: &accentColor,
			DisplayName: &displayName,
			FavoriteNS:  []string{"default", "kube-system"},
		},
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertNotNil(t, loaded.Clusters)
	prefs := loaded.Clusters["prod"]
	testza.AssertNotNil(t, prefs)
	testza.AssertTrue(t, *prefs.ReadOnly)
	testza.AssertEqual(t, "#ff6b6b", *prefs.AccentColor)
	testza.AssertEqual(t, "Production", *prefs.DisplayName)
	testza.AssertEqual(t, []string{"default", "kube-system"}, prefs.FavoriteNS)
}

func TestSavedFiltersRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.SavedFilters = map[string][]SavedFilter{
		"core.v1.pods": {
			{
				Name:   "erroring",
				Labels: map[string]string{"app": "web"},
				Search: "CrashLoop",
			},
		},
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	filters := loaded.SavedFilters["core.v1.pods"]
	testza.AssertEqual(t, 1, len(filters))
	testza.AssertEqual(t, "erroring", filters[0].Name)
	testza.AssertEqual(t, map[string]string{"app": "web"}, filters[0].Labels)
	testza.AssertEqual(t, "CrashLoop", filters[0].Search)
}

func TestKeybindingsRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.Keybindings = map[string]string{
		"command-palette": "Control+p",
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "Control+p", loaded.Keybindings["command-palette"])
}

func TestNewFieldsOmittedWhenEmpty(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	s := string(data)
	testza.AssertFalse(t, strings.Contains(s, "clusters"))
	testza.AssertFalse(t, strings.Contains(s, "keybindings"))
	testza.AssertFalse(t, strings.Contains(s, "savedFilters"))
	testza.AssertFalse(t, strings.Contains(s, "startupBehavior"))
	testza.AssertFalse(t, strings.Contains(s, "accentColor"))
	testza.AssertFalse(t, strings.Contains(s, "fontSize"))
	testza.AssertFalse(t, strings.Contains(s, "containerStateColors"))
}

func TestContainerStateColorsRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.ContainerStateColors = &ContainerStateColors{
		Creating: "#111111",
		Starting: "#222222",
		Healthy:  "#333333",
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertNotNil(t, loaded.ContainerStateColors)
	testza.AssertEqual(t, "#111111", loaded.ContainerStateColors.Creating)
	testza.AssertEqual(t, "#222222", loaded.ContainerStateColors.Starting)
	testza.AssertEqual(t, "#333333", loaded.ContainerStateColors.Healthy)
}

// A partially-set struct must keep the unset hues empty so the stylesheet
// default applies to those, rather than serializing zero-value hex.
func TestContainerStateColorsPartialOmitsUnset(t *testing.T) {
	cfg := tempConfig(t)
	cfg.ContainerStateColors = &ContainerStateColors{Healthy: "#333333"}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	s := string(data)
	testza.AssertTrue(t, strings.Contains(s, "healthy"))
	testza.AssertFalse(t, strings.Contains(s, "creating"))
	testza.AssertFalse(t, strings.Contains(s, "starting"))
}

func TestDefaultConfig_VolumeBrowser(t *testing.T) {
	cfg := DefaultConfig()
	testza.AssertEqual(t, "alpine:3.25", cfg.VolumeBrowser.Image)
	testza.AssertEqual(t, "/mnt/volume", cfg.VolumeBrowser.MountPath)
	testza.AssertNotNil(t, cfg.VolumeBrowser.ReadOnly)
	testza.AssertFalse(t, *cfg.VolumeBrowser.ReadOnly)
	testza.AssertNotNil(t, cfg.VolumeBrowser.ActiveDeadlineSeconds)
	testza.AssertEqual(t, int64(3600), *cfg.VolumeBrowser.ActiveDeadlineSeconds)
	testza.AssertNil(t, cfg.VolumeBrowser.Resources)
	testza.AssertNil(t, cfg.VolumeBrowser.NodeSelector)
	testza.AssertNil(t, cfg.VolumeBrowser.Tolerations)
	testza.AssertNotNil(t, cfg.VolumeBrowser.PromptBeforeSpawn)
	testza.AssertFalse(t, *cfg.VolumeBrowser.PromptBeforeSpawn)
	testza.AssertEqual(t, "prompt", cfg.VolumeBrowser.OrphanCleanupOnStartup)
}

func TestVolumeBrowser_RoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	deadline := int64(7200)
	readOnly := true
	promptBeforeSpawn := true
	cfg.VolumeBrowser = VolumeBrowserConfig{
		Image:                 "busybox:latest",
		MountPath:             "/data",
		ReadOnly:              &readOnly,
		ActiveDeadlineSeconds: &deadline,
		Resources: &ResourceReqs{
			Requests: map[string]string{"cpu": "100m", "memory": "128Mi"},
			Limits:   map[string]string{"cpu": "500m"},
		},
		NodeSelector: map[string]string{"disktype": "ssd"},
		Tolerations: []map[string]any{
			{"key": "dedicated", "operator": "Equal", "value": "gpu", "effect": "NoSchedule"},
		},
		PromptBeforeSpawn:      &promptBeforeSpawn,
		OrphanCleanupOnStartup: "auto",
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "busybox:latest", loaded.VolumeBrowser.Image)
	testza.AssertEqual(t, "/data", loaded.VolumeBrowser.MountPath)
	testza.AssertNotNil(t, loaded.VolumeBrowser.ReadOnly)
	testza.AssertTrue(t, *loaded.VolumeBrowser.ReadOnly)
	testza.AssertNotNil(t, loaded.VolumeBrowser.ActiveDeadlineSeconds)
	testza.AssertEqual(t, int64(7200), *loaded.VolumeBrowser.ActiveDeadlineSeconds)
	testza.AssertNotNil(t, loaded.VolumeBrowser.Resources)
	testza.AssertEqual(t, "100m", loaded.VolumeBrowser.Resources.Requests["cpu"])
	testza.AssertEqual(t, "128Mi", loaded.VolumeBrowser.Resources.Requests["memory"])
	testza.AssertEqual(t, "500m", loaded.VolumeBrowser.Resources.Limits["cpu"])
	testza.AssertEqual(t, "ssd", loaded.VolumeBrowser.NodeSelector["disktype"])
	testza.AssertLen(t, loaded.VolumeBrowser.Tolerations, 1)
	testza.AssertEqual(t, "dedicated", loaded.VolumeBrowser.Tolerations[0]["key"])
	testza.AssertNotNil(t, loaded.VolumeBrowser.PromptBeforeSpawn)
	testza.AssertTrue(t, *loaded.VolumeBrowser.PromptBeforeSpawn)
	testza.AssertEqual(t, "auto", loaded.VolumeBrowser.OrphanCleanupOnStartup)
}

func TestVolumeBrowser_NilDeadlinePreserved(t *testing.T) {
	cfg := tempConfig(t)
	cfg.VolumeBrowser = VolumeBrowserConfig{
		Image:                 "alpine:3.25",
		ActiveDeadlineSeconds: nil,
	}
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(data), "activeDeadlineSeconds"))

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertNil(t, loaded.VolumeBrowser.ActiveDeadlineSeconds)
}

func TestStartupBehaviorRoundTrip(t *testing.T) {
	cfg := tempConfig(t)
	cfg.StartupBehavior = "specific"
	cfg.StartupCluster = "my-cluster"
	testza.AssertNoError(t, cfg.Save())

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)

	loaded := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, loaded))
	testza.AssertEqual(t, "specific", loaded.StartupBehavior)
	testza.AssertEqual(t, "my-cluster", loaded.StartupCluster)
}

func TestRealtimeDefaultsAndOmission(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, cfg.Save())
	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(data), "realtime"))
	testza.AssertFalse(t, strings.Contains(string(data), "experimental"))

	rt := cfg.RealtimeSettings()
	testza.AssertEqual(t, int64(1<<30), rt.CacheBudgetBytes)
	testza.AssertEqual(t, 120, rt.GraceSeconds)
}

// Retired settings (the list engine, contextual autocomplete), on or off:
// a file that still has one loads, and the next save drops it with the rest
// of the file intact.
func TestRetiredSettingsAreDroppedOnSave(t *testing.T) {
	cases := map[string]struct{ field, gone string }{
		"newListEngine":          {`"experimental": {"newListEngine": %t}`, "experimental"},
		"contextualAutocomplete": {`"contextualAutocomplete": %t`, "contextualAutocomplete"},
	}
	for name, c := range cases {
		for _, on := range []bool{true, false} {
			t.Run(fmt.Sprint(name, "/", on), func(t *testing.T) {
				withTempXDG(t)
				p, err := configPath()
				testza.AssertNoError(t, err)
				testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
				file := `{"theme": "dark", ` + fmt.Sprintf(c.field, on) + `}`
				testza.AssertNoError(t, os.WriteFile(p, []byte(file), 0o644))

				cfg, err := Load()
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "dark", cfg.Theme)
				_, err = os.Stat(p)
				testza.AssertNoError(t, err, "the file was moved aside as corrupt")

				testza.AssertNoError(t, cfg.Update(func(c *Config) { c.CompactRows = true }))
				data, err := os.ReadFile(p)
				testza.AssertNoError(t, err)
				testza.AssertFalse(t, strings.Contains(string(data), c.gone))
				testza.AssertFalse(t, strings.Contains(string(data), name))
				testza.AssertTrue(t, strings.Contains(string(data), `"theme": "dark"`))
				testza.AssertTrue(t, strings.Contains(string(data), `"compactRows": true`))
			})
		}
	}
}

func TestRealtimeRoundTripsUnderItsJSONNames(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, os.WriteFile(cfg.path, []byte(`{
		"realtime": {"cacheBudgetBytes": 1000, "graceSeconds": 5,
			"userColumns": {"core.v1.pods": [{"name": "UID", "expr": "metadata.uid", "inputs": {"a": "spec.n"}}]}}
	}`), 0o644))
	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, cfg))

	rt := cfg.RealtimeSettings()
	testza.AssertEqual(t, int64(1000), rt.CacheBudgetBytes)
	testza.AssertEqual(t, 5, rt.GraceSeconds)
	testza.AssertEqual(t, "metadata.uid", rt.UserColumns["core.v1.pods"][0].Expr)

	rt.UserColumns["core.v1.pods"][0].Inputs["a"] = "changed"
	testza.AssertEqual(t, "spec.n", cfg.RealtimeSettings().UserColumns["core.v1.pods"][0].Inputs["a"], "settings are a copy")

	testza.AssertNoError(t, cfg.Save())
	data, err = os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.Contains(string(data), `"cacheBudgetBytes": 1000`))
}

// A rewrite keeps the mode the user gave the file; a new file is 0600.
func TestSave_FileMode(t *testing.T) {
	cfg, p := loadFile(t, nil)
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Theme = "light" }))
	fi, err := os.Stat(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, os.FileMode(0o600), fi.Mode().Perm())

	cfg, p = loadFile(t, []byte(`{"schemaVersion": 1}`))
	testza.AssertNoError(t, os.Chmod(p, 0o600))
	testza.AssertNoError(t, cfg.Update(func(c *Config) { c.Theme = "light" }))
	fi, err = os.Stat(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, os.FileMode(0o600), fi.Mode().Perm(), "a user's 0600 is never widened")
}

func TestLoad_DropsTheCopiesOfSavedFilters(t *testing.T) {
	cfg, p := loadFile(t, []byte(`{"schemaVersion": 1,
		"savedFilters": {"core.v1.pods": [{"name": "a", "search": "x"}, {"name": "b", "labels": {"env": "prod"}, "future": 1}, {"name": "a", "search": "x"}]},
		"clusters": {
			"k1": {"readOnly": true, "savedFilters": {
				"core.v1.pods": [{"name": "a", "search": "x"}, {"name": "b", "labels": {"env": "prod"}}, {"name": "b", "labels": {"env": "dev"}}, {"name": "own"}, {"name": "own"}],
				"apps.v1.deployments": [{"name": "a", "search": "x"}]}},
			"k2": {"savedFilters": {"core.v1.pods": [{"name": "a", "search": "x", "labels": {}}]}}}}`))
	names := func(id, gvr string) (out []string) {
		for _, f := range cfg.ResolveForCluster(id).SavedFilters[gvr] {
			out = append(out, f.Name+f.Search+f.Labels["env"])
		}
		return out
	}
	testza.AssertEqual(t, []string{"ax", "bprod", "bdev", "own"}, names("k1", "core.v1.pods"))
	testza.AssertEqual(t, []string{"ax"}, names("k1", "apps.v1.deployments"))
	testza.AssertEqual(t, []string{"ax", "bprod"}, names("k2", "core.v1.pods"))

	testza.AssertNoError(t, cfg.Save())
	got := members(t, fileBytes(t, p))
	sameJSON(t, json.RawMessage(`{"core.v1.pods": [{"name": "a", "search": "x"}, {"name": "b", "labels": {"env": "prod"}, "future": 1}]}`), got["savedFilters"])
	sameJSON(t, json.RawMessage(`{"readOnly": true, "savedFilters": {"core.v1.pods": [{"name": "b", "labels": {"env": "dev"}}, {"name": "own"}],
		"apps.v1.deployments": [{"name": "a", "search": "x"}]}}`), members(t, got["clusters"])["k1"])
}

// A filter that is saved alike for a cluster and for all clusters is two.
func TestLoad_KeepsAFilterSavedForBoth(t *testing.T) {
	const gvr = "core.v1.pods"
	both := map[string][]SavedFilter{gvr: {{Name: "a", Search: "x"}}}
	for name, from := range map[string]string{"a new file": `{"schemaVersion": 1, "filterCopiesDropped": true}`, "an old one": `{"schemaVersion": 1}`} {
		cfg, p := loadFile(t, []byte(from))
		testza.AssertNoError(t, cfg.Update(func(c *Config) {
			c.SavedFilters, c.Clusters = both, map[string]*ClusterPrefs{"k1": {SavedFilters: both}}
		}))
		again, _ := loadFile(t, fileBytes(t, p))
		testza.AssertLen(t, again.ResolveForCluster("k1").SavedFilters[gvr], 2, name)
		testza.AssertNoError(t, again.Update(func(c *Config) { c.SavedFilters = nil }))
		testza.AssertEqual(t, both[gvr], again.ResolveForCluster("k1").SavedFilters[gvr], name)
	}
	testza.AssertTrue(t, DefaultConfig().FilterCopiesDropped)
}
