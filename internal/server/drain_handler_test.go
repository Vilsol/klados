package server

import (
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/services"
)

// drain:ended tells the windows what the report of the drain says.
func TestDrain_EndedIsWhatTheReportSays(t *testing.T) {
	writeKubeconfigs(t, []string{"c"}, "https://c.invalid:6443")
	srv := bootstrapServer(t)
	id := firstID(t, srv.deps.App.ClusterManager(), "c")
	report, known := srv.deps.Drain.Report(id, "n1")
	testza.AssertFalse(t, known)

	ended := make(chan services.DrainEnded, 1)
	defer srv.hub.On("drain:ended", func(payload []byte) {
		var e services.DrainEnded
		testza.AssertNoError(t, json.Unmarshal(payload, &e))
		ended <- e
	})()
	testza.AssertNoError(t, srv.deps.Drain.StartDrain(id, "n1"))
	realtimetest.Eventually(t, "the drain to end", func() bool {
		report, known = srv.deps.Drain.Report(id, "n1")
		return known && !report.Active
	})
	testza.AssertEqual(t, services.DrainFailed, report.Outcome)
	testza.AssertEqual(t, `Not connected to "c". Nothing was evicted.`, report.Message)
	testza.AssertEqual(t, services.DrainEnded{Context: id, Node: "n1", Outcome: "failed", Message: report.Message}, <-ended)
}
