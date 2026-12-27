package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/fakecluster/objects"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func related(t *testing.T) (*uitest.Machine, *uitest.Cluster) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 3, synthetic.GVRDeployments: 1}, Namespaces: 1}})
	prod := m.Clusters["prod"]
	prod.Wrap(func(api http.Handler) http.Handler {
		more, err := objects.Read("testdata/related.yaml")
		must(t, err)
		h, err := objects.Handler(api, more)
		must(t, err)
		return h
	})
	return m, prod
}

// What selects, scales and leads to a workload, and the other way round. The lists of
// the namespace are read while the tab is on the screen, one of each kind.
func TestRelated(t *testing.T) {
	m, prod := related(t)
	lists := func(resource string) (n int) {
		for _, asked := range prod.Asked() {
			if strings.HasSuffix(asked, "/namespaces/ns-000/"+resource) {
				n++
			}
		}
		return n
	}
	u := start(t, m)
	u.client.resize(1280, 1000)
	u.click("item", "prod")
	u.click("treeitem", "Deployments")
	u.reads("grid", "Deployments", "1 items, Live")
	u.click("item", web)
	u.sees("tab", "Related")
	testza.AssertEqual(t, 0, lists("services"))

	u.click("tab", "Related")
	u.sees("link", "shop-backend")
	u.sees("link", "shop-www")
	u.sees("link", "default-deny")
	for _, fact := range []string{"80:30080/TCP", "by a label that its template lacks", "2 to 10", "1 disruption allowed", "restricts egress"} {
		u.sees("text", fact)
	}
	u.misses("link", "unrelated")
	// It owns ReplicaSets, which this cluster does not serve.
	u.sees("text", "No owned objects found.")
	u.misses("text", "apps.v1.replicasets: …")
	u.misses("text", "Klados looks for …")
	// A list and a watch.
	for _, kind := range []string{"services", "horizontalpodautoscalers", "poddisruptionbudgets", "networkpolicies", "ingresses", "httproutes"} {
		testza.AssertEqual(t, 2, lists(kind), kind)
	}
	related := u.client.tab().(*panelTab)
	testza.AssertNotNil(t, related.live)
	u.click("tab", "Events")
	u.until("the tab to rest", func() bool { return related.live == nil })

	u.click("tab", "Related")
	u.click("link", "shop-backend")
	u.sees("tab", "Endpoints")
	u.click("tab", "Related")
	u.sees("text", "No Ingress or HTTPRoute of this namespace leads to it")
	u.sees("text", web+"-7d9c8b6f5") // no link: the cluster serves no ReplicaSets
	u.sees("text", "3 pods")
	u.client.sh.OpenObject(shell.ObjectID{GVR: "core.v1.services", Namespace: "ns-000", Name: "shop"})
	u.sees("link", "shop-www")
	u.click("link", web)
	u.sees("tab", "Details")
}
