package services

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

func TestConfigService_ReadersRaceWriters(t *testing.T) {
	svc := setupConfigService(t)
	testza.AssertNoError(t, svc.SetColumnPrefs("core.v1.pods", &config.GVRColumnPrefs{
		Columns: map[string]config.ColumnSettings{"name": {Width: 100}},
		Order:   []string{"name"},
	}))
	testza.AssertNoError(t, svc.SetClusterSavedFilters("ctx", "core.v1.pods", []config.SavedFilter{{Name: "a"}}))

	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 20 {
				key := fmt.Sprintf("action-%d-%d", i, j)
				_ = svc.SetKeybinding(key, "ctrl+k")
				_ = svc.SetClusterSavedFilters("ctx", key, []config.SavedFilter{{Name: key}})
				_ = svc.SetTheme("dark")
				_ = svc.SetCompactRows(j%2 == 0)
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 20 {
				cfg, err := svc.GetConfig()
				testza.AssertNoError(t, err)
				_, err = json.Marshal(cfg)
				testza.AssertNoError(t, err)
				_, err = json.Marshal(svc.GetClusterPrefs("ctx"))
				testza.AssertNoError(t, err)
				_, err = json.Marshal(svc.GetColumnPrefs("core.v1.pods"))
				testza.AssertNoError(t, err)
				_, err = json.Marshal(svc.GetResolvedPrefs("ctx"))
				testza.AssertNoError(t, err)
				_ = svc.GetTheme()
				_ = svc.GetCompactRows()
			}
		})
	}
	wg.Wait()
}

func TestConfigService_GettersReturnCopies(t *testing.T) {
	svc := setupConfigService(t)
	testza.AssertNoError(t, svc.SetColumnPrefs("core.v1.pods", &config.GVRColumnPrefs{
		Columns: map[string]config.ColumnSettings{"name": {Width: 100}},
		Order:   []string{"name"},
	}))
	testza.AssertNoError(t, svc.SetClusterSavedFilters("ctx", "core.v1.pods", []config.SavedFilter{{Name: "a", Labels: map[string]string{"app": "x"}}}))
	testza.AssertNoError(t, svc.SetSavedFilters("core.v1.pods", []config.SavedFilter{{Name: "g"}}))

	svc.GetColumnPrefs("core.v1.pods").Columns["name"] = config.ColumnSettings{Width: 1}
	svc.GetClusterPrefs("ctx").SavedFilters["core.v1.pods"][0].Labels["app"] = "changed"
	svc.GetSavedFilters("core.v1.pods")[0].Name = "changed"
	cfg, err := svc.GetConfig()
	testza.AssertNoError(t, err)
	cfg.Keybindings = map[string]string{"x": "y"}

	testza.AssertEqual(t, 100, svc.GetColumnPrefs("core.v1.pods").Columns["name"].Width)
	testza.AssertEqual(t, "x", svc.GetClusterPrefs("ctx").SavedFilters["core.v1.pods"][0].Labels["app"])
	testza.AssertEqual(t, "g", svc.GetSavedFilters("core.v1.pods")[0].Name)
	cfg, err = svc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertNil(t, cfg.Keybindings)
}
