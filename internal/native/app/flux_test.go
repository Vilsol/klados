package app

import (
	"net/http"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/fakecluster/objects"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	kustomizations = "kustomize.toolkit.fluxcd.io.v1.kustomizations"
	helmReleases   = "helm.toolkit.fluxcd.io.v2.helmreleases"
)

// The example for Flux has one template for all of its kinds, and a page with
// objects of all of them.
func TestAUserWithTheFluxPlugin(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1}})
	m.AllowWrites, m.Plugins = true, true
	installExample(t, "plugin-flux", "flux")
	all, err := objects.Read("../../../examples/plugin-flux/testdata/objects")
	testza.AssertNoError(t, err)
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler {
		h, err := objects.Handler(api, all)
		testza.AssertNoError(t, err)
		return h
	})
	u := start(t, m)
	u.click("item", "prod")
	u.check("the lists of two kinds have the columns of one template", func(u *user) {
		u.client.sh.OpenKind(kustomizations)
		u.compiled("item", "Ready Failed")
		u.reads("item", "infrastructure", "Revision main@sha1:0b0e1a2c")
		u.reads("item", "tenants", "Suspended Suspended")
		u.client.shot("flux-list", 1)
		u.client.sh.OpenKind(helmReleases)
		u.reads("item", "podinfo", "Ready Failed")
		u.reads("item", "ingress-nginx", "Revision 4.12.1")
	})
	u.check("the page of an object finds its source and what waits for it", func(u *user) {
		u.client.sh.OpenKind(kustomizations)
		u.click("item", "infrastructure")
		u.click("tab", "Flux")
		u.sees("text", "main@sha1:4f3c9d2a")
		u.client.shot("flux-tab", 1)
		u.click("tab", "Dependencies 1")
		u.sees("text", "It waits for nothing")
		u.client.shot("flux-dependencies", 1)
	})
	u.check("a page has what failed of every kind, with the actions of all", func(u *user) {
		u.client.sh.OpenPlugin(pageOf("flux", "overview"))
		u.sees("grid", "Failing or suspended (4)")
		u.client.shot("flux-overview", 1)
		u.click("button", "Resume")
		u.agrees("Change")
		u.sees("grid", "Failing or suspended (3)")
	})
}
