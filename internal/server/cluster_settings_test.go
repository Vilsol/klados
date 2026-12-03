package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

// savePageDisplayName is what the cluster settings page sends when the
// display name changes.
func savePageDisplayName(t *testing.T, h *ConfigHandler, name string) {
	t.Helper()
	_, err := h.UpdateClusterSettings(context.Background(), &kladosv1.ConfigUpdateClusterSettingsRequest{
		Context: "prod", PatchJson: fmt.Appendf(nil, `{"displayName":%q}`, name),
	})
	testza.AssertNoError(t, err)
}

// A patch is checked like SetClusterPrefs checks a whole entry, and a refused
// one changes nothing.
func TestConfigHandler_UpdateClusterSettingsChecksPatch(t *testing.T) {
	ctx := context.Background()
	cfg := config.DefaultConfig()
	h := NewConfigHandler(services.NewConfigService(testLogCtx, cfg))
	update := func(raw string) error {
		_, err := h.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: "prod", PatchJson: []byte(raw)})
		return err
	}

	testza.AssertNoError(t, update(`{"metadataFirst":true,"fullSweep":"auto"}`))
	testza.AssertEqual(t, config.ResolvedLoading{MetadataFirst: true, FullSweep: config.FullSweepAuto}, cfg.LoadingSettings().For("prod"))
	testza.AssertNoError(t, update(``), "an empty patch changes nothing")

	for name, raw := range map[string]string{
		"unknown sweep": `{"displayName":"Prod","fullSweep":"sometimes"}`,
		"not json":      `{`,
		"wrong type":    `{"readOnly":"yes"}`,
	} {
		cerr, ok := errors.AsType[*connect.Error](update(raw))
		testza.AssertTrue(t, ok, name)
		testza.AssertEqual(t, connect.CodeInvalidArgument, cerr.Code(), name)
		testza.AssertNotEqual(t, "", cerr.Message(), name)
	}
	cerr, _ := errors.AsType[*connect.Error](update(`{"fullSweep":"sometimes"}`))
	testza.AssertContains(t, cerr.Message(), "sometimes")
	testza.AssertEqual(t, &config.ClusterPrefs{Realtime: &config.ClusterRealtimeConfig{
		Loading: &config.LoadingConfig{MetadataFirst: new(true), FullSweep: config.FullSweepAuto},
	}}, cfg.Clusters["prod"], "refused patches changed nothing")
}

// The settings page saving the display name and another client saving a
// filter and a column preference never undo each other: in either order, or
// at the same time (review N3).
func TestClusterSettingsKeepOtherClientsWrites(t *testing.T) {
	ctx := context.Background()
	cfg := config.DefaultConfig()
	h := NewConfigHandler(services.NewConfigService(testLogCtx, cfg))
	// No RPC writes a cluster's column preferences; one from the file must
	// survive as well.
	fromFile := &config.GVRColumnPrefs{Order: []string{"name"}}
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{"prod": {ColumnPrefs: map[string]*config.GVRColumnPrefs{"core.v1.pods": fromFile}}}
	}))

	other := func(key string) {
		_, err := h.SetClusterSavedFilters(ctx, &kladosv1.ConfigSetClusterSavedFiltersRequest{
			Context: "prod", Gvr: key, FiltersJson: fmt.Appendf(nil, `[{"name":%q}]`, key),
		})
		testza.AssertNoError(t, err)
		_, err = h.SetColumnPrefs(ctx, &kladosv1.ConfigSetColumnPrefsRequest{Gvr: key, PrefsJson: fmt.Appendf(nil, `{"columns":{},"order":[%q]}`, key)})
		testza.AssertNoError(t, err)
	}
	check := func(name string, keys ...string) {
		t.Helper()
		res, err := h.GetClusterPrefs(ctx, &kladosv1.ContextRequest{Context: "prod"})
		testza.AssertNoError(t, err)
		var prefs config.ClusterPrefs
		testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &prefs))
		testza.AssertNotNil(t, prefs.DisplayName)
		if prefs.DisplayName != nil {
			testza.AssertEqual(t, name, *prefs.DisplayName)
		}
		testza.AssertEqual(t, fromFile, prefs.ColumnPrefs["core.v1.pods"])
		for _, key := range keys {
			testza.AssertEqual(t, []config.SavedFilter{{Name: key}}, prefs.SavedFilters[key], "filter "+key)
			testza.AssertEqual(t, []string{key}, cfg.ResolveForCluster("prod").ColumnPrefs[key].Order, "column preference "+key)
		}
	}

	savePageDisplayName(t, h, "first")
	other("a")
	check("first", "a")
	other("b")
	savePageDisplayName(t, h, "second")
	check("second", "a", "b")

	for i := range 100 {
		name, key := fmt.Sprintf("name-%d", i), fmt.Sprintf("gvr-%d", i)
		var wg sync.WaitGroup
		wg.Go(func() { savePageDisplayName(t, h, name) })
		wg.Go(func() { other(key) })
		wg.Wait()
		check(name, key)
		if t.Failed() {
			t.Fatalf("lost a write in round %d", i)
		}
	}
}
