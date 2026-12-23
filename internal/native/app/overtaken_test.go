package app

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The connection of a cluster is replaced under an open tab, as after a change
// of its kubeconfig. The server ends the tab's panel with the old one.
func TestATabGoesOnWithTheNextConnection(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRNodes: 3}, Namespaces: 1}})
	u := start(t, m)
	u.click("item", "prod")
	u.client.sh.OpenKind(synthetic.GVRNodes)
	u.click("item", "node-0000001")
	u.click("tab", "Conditions")
	u.sees("text", "KubeletReady")
	id := string(u.client.sh.Snapshot().Active)
	mgr := u.client.svc.App.ClusterManager()
	testza.AssertNoError(t, mgr.Disconnect(id))
	u.until("the panel to end", func() bool {
		tab, ok := u.client.tab().(*panelTab)
		return ok && tab.state.Ended != nil
	})
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	u.until("the panel to be there again", func() bool {
		tab, ok := u.client.tab().(*panelTab)
		return ok && tab.state.Ended == nil && tab.ready()
	})
}
