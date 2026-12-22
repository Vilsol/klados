package server

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// While a drain waits out an outage, its log says so. Can the tab read it?
func TestReview2_DrainReportIsReadableDuringAnOutage(t *testing.T) {
	c, srv, _, id := oneCluster(t, onePodAPI(), (*clustertest.Outage).Refuse)
	mgr := srv.deps.App.ClusterManager()
	ctx := context.Background()
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	_ = mgr.Serve(ctx, cluster.Request{Context: id}, func(context.Context) error { return nil })
	_, err := c.drain.IsActive(ctx, &kladosv1.DrainNodeRequest{Context: id, NodeName: "node1"})
	testza.AssertNoError(t, err)
	_, err = c.drain.GetReport(ctx, &kladosv1.DrainNodeRequest{Context: id, NodeName: "node1"})
	t.Log("GetReport:", err)
	testza.AssertNoError(t, err)
}
