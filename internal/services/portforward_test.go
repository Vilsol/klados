package services

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

func TestStartupWithoutPortForwardingStartsNoManager(t *testing.T) {
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("KUBECONFIG", filepath.Join(dir, "missing"))
	xdg.Reload()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := NewAppService(config.DefaultConfig(), sessiontest.New(t), ctx, nil, nil)
	a.DisablePortForwarding()
	testza.AssertNoError(t, a.Startup(ctx))

	testza.AssertNil(t, a.PortForwardManager())
}
