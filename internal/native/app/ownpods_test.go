package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// From a workload to its pods, and into one of them.
func TestThePodsOfAWorkload(t *testing.T) {
	u, prod, _ := workload(t, 3)
	u.click("tab", "Pods")
	u.reads("grid", "Pods", "3 items, Live")
	u.sees("item", pod(2))
	must(t, prod.API.Delete(synthetic.GVRPods, 2))
	u.reads("grid", "Pods", "2 items, Live")
	u.click("item", pod(1))
	u.sees("tab", "Terminal")
	testza.AssertEqual(t, pod(1), u.name())
}

// The pods on a node come out of the list that klados has already.
func TestThePodsOnANode(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 40, synthetic.GVRNodes: 4}, Namespaces: 2}})
	u := start(t, m)
	u.click("item", "prod")
	u.click("treeitem", "Pods")
	u.reads("grid", "Pods", "40 items, Live")
	lists := func() int64 { return m.Clusters["prod"].API.Stats()["pods list full"].Requests }
	before := lists()
	testza.AssertGreater(t, before, int64(0))
	u.client.sh.OpenKind(synthetic.GVRNodes)
	u.reads("grid", "Nodes", "4 items, Live")
	u.click("item", "node-0000001")
	u.click("tab", "Pods")
	u.reads("grid", "Pods on this node", "10 items, Live")
	testza.AssertEqual(t, before, lists())
}
