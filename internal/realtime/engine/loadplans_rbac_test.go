package engine_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// A cluster-wide 403 under metadata first reaches the namespace fallback
// (the refused first sweep starts no step, section 22.12 decision 2); every
// namespace Store loads metadata first, and one Load details upgrades them
// all.
func TestMetadataFirstFallsBackToNamespacesOnAClusterWide403(t *testing.T) {
	s := newPlanStack(t, pods(60), metadataFirst(config.FullSweepOnDemand), 0)
	s.g.mu.Lock()
	s.g.denyClusterWide = true
	s.g.mu.Unlock()
	s.info.SetAccess(ctxName, synthetic.GVRPods, realtime.ListAccess{Namespaces: s.cluster.Namespaces()})
	c := s.dial(true, 0)
	c.open(1, podsQuery(), 500)
	complete := func(v *view) bool {
		return v.state == kladosv1.SourceState_SOURCE_STATE_PARTIAL && v.total == 60
	}
	c.wait(1, "rows by namespace, details on demand", func(v *view) bool {
		st := v.last()
		return complete(v) && st.GetDetailsOnDemand() && st.GetDetailsPending() == 60 && every(v, 60, func(r *kladosv1.Row) bool { return pending(r, podStatus) })
	})
	testza.AssertEqual(t, int64(0), s.g.served("pods list full").Requests)
	testza.AssertEqual(t, int64(len(s.cluster.Namespaces())), s.g.served("pods list metadata").Requests, "one metadata list per namespace (the refused one is not served)")

	loadDetails(c, 1)
	c.wait(1, "details in every namespace", func(v *view) bool {
		st := v.last()
		return complete(v) && st.GetDetailsPending() == 0 && !st.GetDetailsOnDemand() && every(v, 60, func(r *kladosv1.Row) bool { return !pending(r, podStatus) })
	})
	testza.AssertEqual(t, int64(len(s.cluster.Namespaces())), s.g.served("pods list full").Requests)
}
