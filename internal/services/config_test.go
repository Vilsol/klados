package services

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/config"
	"github.com/adrg/xdg"
)

func setupConfigService(t *testing.T) *ConfigService {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	return NewConfigService(context.Background(), config.DefaultConfig())
}

func TestSetContainerStateColors(t *testing.T) {
	svc := setupConfigService(t)

	testza.AssertNoError(t, svc.SetContainerStateColors(&config.ContainerStateColors{
		Creating: "#111111",
		Starting: "#222222",
		Healthy:  "#333333",
	}))

	got := svc.GetConfig().ContainerStateColors
	testza.AssertNotNil(t, got)
	testza.AssertEqual(t, "#111111", got.Creating)
	testza.AssertEqual(t, "#222222", got.Starting)
	testza.AssertEqual(t, "#333333", got.Healthy)
}

func TestSetContainerStateColors_RejectsInvalidHex(t *testing.T) {
	svc := setupConfigService(t)

	testza.AssertNotNil(t, svc.SetContainerStateColors(&config.ContainerStateColors{Creating: "red"}))
	testza.AssertNotNil(t, svc.SetContainerStateColors(&config.ContainerStateColors{Starting: "#fff"}))
	testza.AssertNotNil(t, svc.SetContainerStateColors(&config.ContainerStateColors{Healthy: "#12345g"}))
	testza.AssertNil(t, svc.GetConfig().ContainerStateColors)
}

// Clearing every hue must drop the struct entirely so the config stays clean
// and the stylesheet defaults apply.
func TestSetContainerStateColors_AllEmptyClears(t *testing.T) {
	svc := setupConfigService(t)

	testza.AssertNoError(t, svc.SetContainerStateColors(&config.ContainerStateColors{Healthy: "#333333"}))
	testza.AssertNotNil(t, svc.GetConfig().ContainerStateColors)

	testza.AssertNoError(t, svc.SetContainerStateColors(&config.ContainerStateColors{}))
	testza.AssertNil(t, svc.GetConfig().ContainerStateColors)

	testza.AssertNoError(t, svc.SetContainerStateColors(&config.ContainerStateColors{Healthy: "#333333"}))
	testza.AssertNoError(t, svc.SetContainerStateColors(nil))
	testza.AssertNil(t, svc.GetConfig().ContainerStateColors)
}

// A partial set keeps the other two on the stylesheet default rather than
// backfilling them.
func TestSetContainerStateColors_PartialLeavesOthersEmpty(t *testing.T) {
	svc := setupConfigService(t)

	testza.AssertNoError(t, svc.SetContainerStateColors(&config.ContainerStateColors{Starting: "#222222"}))
	got := svc.GetConfig().ContainerStateColors
	testza.AssertNotNil(t, got)
	testza.AssertEqual(t, "", got.Creating)
	testza.AssertEqual(t, "#222222", got.Starting)
	testza.AssertEqual(t, "", got.Healthy)
}
