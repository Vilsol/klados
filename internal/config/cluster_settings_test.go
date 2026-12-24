package config

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func decodePatch(t *testing.T, raw string) ClusterSettingsPatch {
	t.Helper()
	var p ClusterSettingsPatch
	testza.AssertNoError(t, json.Unmarshal([]byte(raw), &p))
	return p
}

func TestClusterSettingsPatchDecode(t *testing.T) {
	p := decodePatch(t, `{"displayName":"Prod","readOnly":null,"metadataFirst":false}`)
	testza.AssertEqual(t, Optional[string]{Set: true, Value: new("Prod")}, p.DisplayName)
	testza.AssertEqual(t, Optional[bool]{Set: true}, p.ReadOnly, "null clears")
	testza.AssertEqual(t, Optional[bool]{Set: true, Value: new(false)}, p.MetadataFirst)
	testza.AssertFalse(t, p.AccentColor.Set, "absent is untouched")
	testza.AssertFalse(t, p.FullSweep.Set)

	var bad ClusterSettingsPatch
	testza.AssertNotNil(t, json.Unmarshal([]byte(`{"readOnly":"yes"}`), &bad))
}

func TestUpdateClusterSettings(t *testing.T) {
	cfg := DefaultConfig()
	emitted := 0
	cfg.SetEmit(func(string, any) { emitted++ })
	filters := map[string][]SavedFilter{"core.v1.pods": {{Name: "web"}}}
	columns := map[string]*GVRColumnPrefs{"core.v1.pods": {Order: []string{"name"}}}
	vb := &VolumeBrowserConfig{Image: "busybox"}
	testza.AssertNoError(t, cfg.Update(func(c *Config) {
		c.Clusters = map[string]*ClusterPrefs{"prod": {
			DisplayName:   new("Prod"),
			AccentColor:   new("#112233"),
			SavedFilters:  filters,
			ColumnPrefs:   columns,
			VolumeBrowser: vb,
			Realtime:      &ClusterRealtimeConfig{Loading: &LoadingConfig{MetadataFirst: new(true), FullSweep: FullSweepAuto}},
		}}
	}))
	stored := func() *ClusterPrefs {
		var p *ClusterPrefs
		cfg.Read(func(c *Config) { p = c.Clusters["prod"].Clone() })
		return p
	}
	before := stored()
	original := cfg.Clusters["prod"]
	emitted = 0

	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", decodePatch(t, `{"displayName":"Production","readOnly":true,"prometheusUrl":"http://prom","metadataFirst":null}`)))
	testza.AssertEqual(t, 1, emitted)
	got := stored()
	testza.AssertEqual(t, "Production", *got.DisplayName)
	testza.AssertTrue(t, *got.ReadOnly)
	testza.AssertEqual(t, &MetricsConfig{PrometheusURL: "http://prom"}, got.Metrics)
	testza.AssertEqual(t, &ClusterRealtimeConfig{Loading: &LoadingConfig{FullSweep: FullSweepAuto}}, got.Realtime, "metadataFirst inherits, fullSweep untouched")
	testza.AssertEqual(t, "#112233", *got.AccentColor, "untouched")
	testza.AssertEqual(t, filters, got.SavedFilters)
	testza.AssertEqual(t, columns, got.ColumnPrefs)
	testza.AssertEqual(t, vb, got.VolumeBrowser)
	testza.AssertEqual(t, before, original, "the old entry is replaced, not changed")

	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", decodePatch(t, `{"displayName":"Production","readOnly":true}`)))
	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", ClusterSettingsPatch{}))
	testza.AssertEqual(t, 1, emitted, "nothing changed, nothing written")

	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", decodePatch(t,
		`{"displayName":"","accentColor":null,"readOnly":null,"prometheusUrl":"","favoriteNamespaces":[],"volumeBrowser":null,"fullSweep":""}`)))
	testza.AssertEqual(t, 2, emitted)
	testza.AssertEqual(t, &ClusterPrefs{SavedFilters: filters, ColumnPrefs: columns}, stored(), "empty values clear, only the page's fields")

	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", decodePatch(t, `{"favoriteNamespaces":["a"],"volumeBrowser":{"image":"alpine"},"compactRows":false,"metadataFirst":true,"fullSweep":"onDemand"}`)))
	got = stored()
	testza.AssertEqual(t, []string{"a"}, got.FavoriteNS)
	testza.AssertEqual(t, &VolumeBrowserConfig{Image: "alpine"}, got.VolumeBrowser)
	testza.AssertFalse(t, *got.CompactRows)
	testza.AssertEqual(t, ResolvedLoading{MetadataFirst: true, FullSweep: FullSweepOnDemand}, cfg.LoadingSettings().For("prod"))
}

// Whoever tries again after a save that failed is told that it is saved only once it is.
func TestUpdateClusterSettings_AgainAfterAFailedSave(t *testing.T) {
	cfg, path := loadFile(t, []byte(`{"schemaVersion":1,"clusters":{"prod":{"insecureSkipTLSVerify":true}}}`))
	patch := decodePatch(t, `{"insecureSkipTLSVerify":false,"readOnly":true}`)
	full := errors.New("no space left on device")
	cfg.writeBlocked = full
	for range 2 {
		testza.AssertErrorIs(t, cfg.UpdateClusterSettings("prod", patch), full)
	}
	cfg.writeBlocked = nil
	testza.AssertNoError(t, cfg.UpdateClusterSettings("prod", patch))
	sameJSON(t, json.RawMessage(`{"prod":{"insecureSkipTLSVerify":false,"readOnly":true}}`), members(t, fileBytes(t, path))["clusters"])
}

func TestUpdateClusterSettingsNewCluster(t *testing.T) {
	cfg := DefaultConfig()
	emitted := 0
	cfg.SetEmit(func(string, any) { emitted++ })

	testza.AssertNoError(t, cfg.UpdateClusterSettings("dev", decodePatch(t, `{"displayName":null,"metadataFirst":null}`)))
	testza.AssertEqual(t, 0, emitted, "clearing what is not there changes nothing")
	testza.AssertNil(t, cfg.Clusters)

	testza.AssertNoError(t, cfg.UpdateClusterSettings("dev", decodePatch(t, `{"displayName":"Dev"}`)))
	testza.AssertEqual(t, 1, emitted)
	testza.AssertEqual(t, &ClusterPrefs{DisplayName: new("Dev")}, cfg.Clusters["dev"])
}

func TestUpdateClusterSettingsRefusesUnknownFullSweep(t *testing.T) {
	cfg := DefaultConfig()
	emitted := 0
	cfg.SetEmit(func(string, any) { emitted++ })

	err := cfg.UpdateClusterSettings("prod", decodePatch(t, `{"displayName":"Prod","fullSweep":"sometimes"}`))
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "sometimes")
	testza.AssertEqual(t, 0, emitted)
	testza.AssertNil(t, cfg.Clusters, "a refused patch changes nothing")
}
