package state

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/backend"
)

// The sidebar is the web app's until that is gone: its groups and labels, read
// from its source.
func TestSidebar_IsTheWebApps(t *testing.T) {
	data, err := os.ReadFile("../../../frontend/src/lib/components/Sidebar.svelte")
	testza.AssertNoError(t, err)
	between := func(from, to string) string {
		_, rest, ok := strings.Cut(string(data), from)
		testza.AssertTrue(t, ok, from)
		body, _, _ := strings.Cut(rest, to)
		return body
	}
	labels := map[string]string{}
	for _, m := range regexp.MustCompile(`"([^"]+)": "([^"]+)"`).FindAllStringSubmatch(between("const kindByGvr: Record<string, string> = {", "};"), -1) {
		labels[m[1]] = m[2]
	}
	var want []Group
	for _, m := range regexp.MustCompile(`(?s)(\w+): \[(.*?)\]`).FindAllStringSubmatch(between("const gvrGroups: Record<string, string[]> = {", "};"), -1) {
		g := Group{Name: m[1]}
		for _, k := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(m[2], -1) {
			g.Kinds = append(g.Kinds, SidebarKind{GVR: k[1], Label: labels[k[1]], Available: true})
		}
		want = append(want, g)
	}
	testza.AssertLen(t, want, 6)
	testza.AssertEqual(t, want, groups(nil))

	var prefixes []string
	for _, m := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(between("const internalPrefixes = [", "];"), -1) {
		prefixes = append(prefixes, m[1])
	}
	testza.AssertEqual(t, prefixes, internal)
}

func kinds(gvrs ...string) []backend.Kind {
	var out []backend.Kind
	for _, gvr := range gvrs {
		gvr, kind, _ := strings.Cut(gvr, "=")
		out = append(out, backend.Kind{GVR: gvr, Kind: kind})
	}
	return out
}

func TestGroups_Availability(t *testing.T) {
	g := groups(kinds("core.v1.pods=Pod"))
	testza.AssertTrue(t, g[0].Kinds[0].Available)
	testza.AssertFalse(t, g[0].Kinds[1].Available)
}

func TestCustomResources(t *testing.T) {
	var lines []string
	var draw func(nodes []Node, indent string)
	draw = func(nodes []Node, indent string) {
		for _, n := range nodes {
			lines = append(lines, fmt.Sprintf("%s%s (%s)", indent, n.Label, n.Suffix))
			draw(n.Children, indent+"  ")
			for _, k := range n.Kinds {
				lines = append(lines, indent+"  - "+k.Label)
			}
		}
	}
	draw(customResources(kinds(
		"core.v1.pods=Pod", "core.v1.bindings=Binding", "events.k8s.io.v1.events=Event",
		"monitoring.coreos.com.v1.servicemonitors=ServiceMonitor",
		"monitoring.coreos.com.v1.alertmanagers=Alertmanager",
		"operator.coreos.com.v1.iamroles=IAMRole",
		"operator.coreos.com.v1.iamagents=IamAgent",
		"example.com.v1.widgets=Widget",
		"cert-manager.io.v1.issuers=Issuer",
		"acme.cert-manager.io.v1.orders=Order",
		"local.v1.things=Thing",
	)), "")
	testza.AssertEqual(t, []string{
		"cert-manager.io (cert-manager.io)",
		"  acme (acme.cert-manager.io)",
		"    - Order",
		"  - Issuer",
		"coreos.com (coreos.com)",
		"  monitoring (monitoring.coreos.com)",
		"    - Alertmanager",
		"    - ServiceMonitor",
		"  operator (operator.coreos.com)",
		"    - IamAgent",
		"    - IAMRole",
		"example.com (example.com)",
		"  - Widget",
		"local (local)",
		"  - Thing",
	}, lines)
	testza.AssertLen(t, customResources(nil), 0)
	testza.AssertLen(t, customResources([]backend.Kind{{GVR: "example.com.v1.reviews", Kind: "Review", Unlisted: true}}), 0)
}
