package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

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
	applied := filepath.Join(t.TempDir(), "applied.yaml")
	testza.AssertNoError(t, os.WriteFile(applied, []byte(`{apiVersion: autoscaling/v2, kind: HorizontalPodAutoscaler, metadata: {name: web, namespace: shop}, status: {conditions: [{type: Ready, status: "False"}]}}`), 0o600))
	more, err := objects.Read(applied)
	testza.AssertNoError(t, err)
	all = append(all, more...)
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
	u.check("an inventory says how each object is, and that one is gone", func(u *user) {
		u.client.sh.OpenKind(kustomizations)
		u.click("item", "apps")
		u.click("tab", "Flux")
		u.click("tab", "Inventory 6")
		u.sees("image", "unhealthy: negative condition active")
		u.sees("image", "missing: Does not exist")
		u.client.shot("flux-inventory", 1)
	})
	u.check("one click asks the source and then the object, after one question", func(u *user) {
		u.client.resize(1500, 800) // there is room for all actions
		u.click("button", "Reconcile with source")
		u.sees("heading", "Change GitRepository flux-system/flux-system, then change Kustomization flux-system/apps?")
		u.click("button", "Show what would change")
		told(u, "requestedAt")
		u.client.shot("flux-question-both", 1)
		u.agrees("Change")
		told(u, "Changed flux-system (gitrepositories)")
		told(u, "Changed apps (kustomizations). The plugin says: Asked Flux to reconcile apps")
	})
	u.check("a page has what failed of every kind, with the actions of all", func(u *user) {
		u.client.sh.OpenPlugin(pageOf("flux", "overview"))
		u.sees("grid", "Failing or suspended (4)")
		u.client.shot("flux-overview", 1)
		u.click("button", "Resume")
		u.agrees("Change")
		u.sees("grid", "Failing or suspended (3)")
	})
	u.check("one action for all that failed", func(u *user) {
		u.click("checkbox", "Select all rows")
		told(u, "3 selected")
		u.client.shot("flux-bulk", 1)
		all := u.look()
		h := all[slices.IndexFunc(all, func(h thing) bool { return h.called("button", "Suspend") })] // before those of the rows
		for _, kind := range []gui.EventType{gui.EventMouseMove, gui.EventMouseDown, gui.EventMouseUp} {
			u.mouse(kind, gui.MouseLeft, h.x, h.y)
		}
		u.settle()
		u.sees("heading", "Change 3 objects?")
		u.client.shot("flux-question-bulk", 1)
		u.agrees("Change")
		told(u, "Changed 1 kustomizations, 1 helmreleases, 1 ocirepositories")
	})
}

// told: the user reads that somewhere in the window.
func told(u *user, text string) {
	u.Helper()
	u.until(fmt.Sprintf("%q", text), func() bool { return strings.Contains(u.outline(), text) })
}
