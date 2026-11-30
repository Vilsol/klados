package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestLoadingSettingsResolvePerClusterOverGlobal(t *testing.T) {
	s := LoadingSettings{
		Global: LoadingConfig{MetadataFirst: ptr(true), FullSweep: FullSweepOnDemand},
		Clusters: map[string]LoadingConfig{
			"off":     {MetadataFirst: ptr(false)},
			"auto":    {FullSweep: FullSweepAuto},
			"unknown": {FullSweep: "sometimes"},
			"empty":   {},
		},
	}
	cases := map[string]ResolvedLoading{
		"absent":  {MetadataFirst: true, FullSweep: FullSweepOnDemand},
		"off":     {MetadataFirst: false, FullSweep: FullSweepOnDemand},
		"auto":    {MetadataFirst: true, FullSweep: FullSweepAuto},
		"unknown": {MetadataFirst: true, FullSweep: FullSweepOnDemand},
		"empty":   {MetadataFirst: true, FullSweep: FullSweepOnDemand},
	}
	for name, want := range cases {
		testza.AssertEqual(t, want, s.For(name), name)
	}
}

func TestLoadingSettingsDefaults(t *testing.T) {
	want := ResolvedLoading{MetadataFirst: false, FullSweep: FullSweepAlways}
	testza.AssertEqual(t, want, LoadingSettings{}.For("c"))
	testza.AssertEqual(t, want, LoadingSettings{Global: LoadingConfig{FullSweep: "never"}}.For("c"), "an unknown global value is unset")
	testza.AssertEqual(t, want, DefaultConfig().LoadingSettings().For("c"))
}

func TestLoadingSettingsReadFromConfigAreCopies(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Realtime.Loading = LoadingConfig{MetadataFirst: ptr(true)}
	cfg.Clusters = map[string]*ClusterPrefs{
		"a":       {Realtime: &ClusterRealtimeConfig{Loading: &LoadingConfig{MetadataFirst: ptr(false), FullSweep: FullSweepAuto}}},
		"inherit": {Realtime: &ClusterRealtimeConfig{}},
		"none":    {},
	}
	s := cfg.LoadingSettings()
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: false, FullSweep: FullSweepAuto}, s.For("a"))
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepAlways}, s.For("inherit"))
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepAlways}, s.For("none"))

	*s.Global.MetadataFirst = false
	*s.Clusters["a"].MetadataFirst = true
	testza.AssertTrue(t, *cfg.Realtime.Loading.MetadataFirst)
	testza.AssertFalse(t, *cfg.Clusters["a"].Realtime.Loading.MetadataFirst)
}

func TestSetRealtimeLoadingReplacesTheGlobalPair(t *testing.T) {
	cfg := tempConfig(t)
	var events []string
	cfg.SetEmit(func(name string, _ any) { events = append(events, name) })
	old := cfg.Realtime.Loading

	in := LoadingConfig{MetadataFirst: ptr(true), FullSweep: FullSweepOnDemand}
	testza.AssertNoError(t, cfg.SetRealtimeLoading(in))
	testza.AssertEqual(t, []string{"config:updated"}, events)
	*in.MetadataFirst = false
	testza.AssertTrue(t, *cfg.RealtimeSettings().Loading.MetadataFirst, "the caller's value is copied")
	testza.AssertNil(t, old.MetadataFirst, "the previous value is replaced, not mutated")

	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(data), `"loading": {`)
	testza.AssertContains(t, string(data), `"metadataFirst": true`)
	testza.AssertContains(t, string(data), `"fullSweep": "onDemand"`)

	testza.AssertNoError(t, cfg.SetRealtimeLoading(LoadingConfig{}))
	data, err = os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, strings.Contains(string(data), "loading"), "unset fields are omitted")

	testza.AssertNotNil(t, cfg.SetRealtimeLoading(LoadingConfig{FullSweep: "sometimes"}))
	testza.AssertEqual(t, 2, len(events), "a refused value saves nothing")
}

func TestLoadingRoundTripsUnderItsJSONNames(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, json.Unmarshal([]byte(`{
		"realtime": {"loading": {"metadataFirst": true, "fullSweep": "auto"}},
		"clusters": {"prod": {"realtime": {"loading": {"metadataFirst": false, "fullSweep": "onDemand"}}}}
	}`), cfg))
	s := cfg.LoadingSettings()
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepAuto}, s.For("dev"))
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: false, FullSweep: FullSweepOnDemand}, s.For("prod"))

	testza.AssertNoError(t, cfg.Save())
	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	again := &Config{}
	testza.AssertNoError(t, json.Unmarshal(data, again))
	testza.AssertEqual(t, s, again.LoadingSettings())
}

// A stored value the setters now refuse still loads, and inherits.
func TestStoredUnknownFullSweepLoadsAndInherits(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, os.WriteFile(cfg.path, []byte(`{
		"realtime": {"loading": {"fullSweep": "onDemand"}},
		"clusters": {"prod": {"realtime": {"loading": {"metadataFirst": true, "fullSweep": "sometimes"}}}}
	}`), 0o644))
	data, err := os.ReadFile(cfg.path)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, cfg))
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepOnDemand}, cfg.LoadingSettings().For("prod"))
}

// A config file written before load plans loads with the defaults.
func TestConfigWithoutLoadingFieldsLoads(t *testing.T) {
	cfg := tempConfig(t)
	testza.AssertNoError(t, json.Unmarshal([]byte(`{
		"theme": "dark",
		"realtime": {"cacheBudgetBytes": 1000},
		"clusters": {"prod": {"readOnly": true}}
	}`), cfg))
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: false, FullSweep: FullSweepAlways}, cfg.LoadingSettings().For("prod"))
	testza.AssertNil(t, cfg.Clusters["prod"].Realtime)
}
