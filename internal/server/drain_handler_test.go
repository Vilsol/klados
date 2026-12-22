package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/services"
)

// GetReport tells a node that was not drained from one whose drain failed,
// after the drain ended, and drain:ended tells the same outcome.
func TestDrainHandler_GetReport(t *testing.T) {
	writeKubeconfigs(t, []string{"c"}, "https://c.invalid:6443")
	srv := bootstrapServer(t)
	id := firstID(t, srv.deps.App.ClusterManager(), "c")
	h := NewDrainHandler(srv.deps.Drain)
	req := &kladosv1.DrainNodeRequest{Context: id, NodeName: "n1"}
	res, err := h.GetReport(context.Background(), req)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, res.GetKnown())

	ended := make(chan services.DrainEnded, 1)
	defer srv.hub.On("drain:ended", func(payload []byte) {
		var e services.DrainEnded
		testza.AssertNoError(t, json.Unmarshal(payload, &e))
		ended <- e
	})()
	testza.AssertNoError(t, srv.deps.Drain.StartDrain(id, "n1"))
	realtimetest.Eventually(t, "the drain to end", func() bool {
		res, err = h.GetReport(context.Background(), req)
		return err == nil && res.GetKnown() && !res.GetActive()
	})
	testza.AssertEqual(t, kladosv1.DrainOutcome_DRAIN_OUTCOME_FAILED, res.GetOutcome())
	testza.AssertEqual(t, `Not connected to "c". Nothing was evicted.`, res.GetMessage())
	testza.AssertEqual(t, services.DrainEnded{Context: id, Node: "n1", Outcome: "failed", Message: res.GetMessage()}, <-ended)
	for _, o := range []services.DrainOutcome{services.DrainSucceeded, services.DrainFailed, services.DrainCancelled, services.DrainReadOnly, services.DrainDisconnected} {
		testza.AssertNotEqual(t, kladosv1.DrainOutcome_DRAIN_OUTCOME_UNSPECIFIED, drainOutcomes[o], o)
	}
}
