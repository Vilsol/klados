package engine_test

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// What the consumers moved onto the Session ask of the wired engine
// (docs/REALTIME_REDESIGN.md, section 9.1): the events of one object by
// involvedObject.uid, the Related tab by owner UID, the namespace list, and
// overview and action cells on object watches.
func TestConsumersAreServed(t *testing.T) {
	cfg := small()
	cfg.Count[synthetic.GVREvents] = 240
	s := newStack(t, cfg)
	c := s.dial(true, 0)

	podUID := s.cluster.UID(synthetic.GVRPods, 0)
	c.open(1, &kladosv1.ViewQuery{
		Context: ctxName, Gvr: synthetic.GVREvents, Namespaces: []string{s.cluster.Namespace(synthetic.GVRPods, 0)},
		FieldSelector: "involvedObject.uid=" + podUID, ColumnIds: []string{"Name"},
	}, 50)
	c.wait(1, "the pod's events", func(v *view) bool { return live(v) && v.total == 2 })

	c.open(2, &kladosv1.ViewQuery{Context: ctxName, Gvr: synthetic.GVRNamespaces, ColumnIds: []string{"Name"}}, 50)
	c.wait(2, "the namespaces", func(v *view) bool { return live(v) && v.total == 4 && v.row("ns-003") != nil })

	c.open(3, podsQuery(), 1)
	c.wait(3, "pods", func(v *view) bool { return live(v) && v.total == 120 })
	owner := s.podStore().Get(podUID).OwnerUIDs
	testza.AssertEqual(t, 1, len(owner))
	q := podsQuery(s.cluster.Namespace(synthetic.GVRPods, 0))
	q.Filter = &kladosv1.Filter{Terms: []*kladosv1.FilterTerm{{Field: kladosv1.FilterTerm_FIELD_OWNER_UID, Value: owner[0]}}}
	c.open(4, q, 50)
	// 120 pods over 6 deployments (20 each) and 4 namespaces: 5 of pod 0's
	// siblings share its namespace.
	c.wait(4, "the owner's children", func(v *view) bool {
		return live(v) && v.total == 5 && slices.Contains(v.names(), "pod-0000000")
	})

	ns := s.cluster.Namespace(synthetic.GVRPods, 0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 9, Context: ctxName, Gvr: synthetic.GVRPods, Namespace: ns, Name: "pod-0000000",
		CellIds: []string{"overview:Node", "overview:Status", "action:delete", "overview:Nope"},
	}}})
	c.waitObject(9, "overview and action cells", func(o *kladosv1.ObjectState) bool {
		cells := o.GetCells()
		return o.GetExists() && len(cells) == 4 &&
			cells[0].GetS() == "node-0000000" && cells[1].GetS() != "" &&
			cells[3].GetState() == kladosv1.CellState_CELL_STATE_UNAVAILABLE
	})
}
