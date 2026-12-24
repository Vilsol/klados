//go:build !headless

package cmd

import (
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
)

// Most kubeconfigs are called config, without an extension.
func TestWailsDesktop_AKubeconfigMayHaveAnyName(t *testing.T) {
	bus := portaltest.Bus(t)
	p := &portaltest.Portal{URIs: []string{"file:///home/me/.kube/config"}}
	portaltest.Serve(t, bus, true, p)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus)

	path, err := (&wailsDesktop{ctx: t.Context()}).BrowseKubeconfigFile()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/home/me/.kube/config", path)
	testza.AssertEqual(t, "[[All files [[0 *]]]]", fmt.Sprint(p.Seen().LastOpts["filters"].Value()))
}
