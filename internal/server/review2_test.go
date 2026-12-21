package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// Every way to delete an object tells the same truth when the cluster goes
// silent after the server got the request.
func TestReview2_DeletesUnderWaySayTheyWereSent(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "delete", true: "force delete"}[force], func(t *testing.T) {
			freshState(t)
			pods := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1})
			api := pods.Handler()
			arrived, release := make(chan struct{}, 1), make(chan struct{})
			outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					arrived <- struct{}{}
					<-release
				}
				api.ServeHTTP(w, r)
			}))
			t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
			srv := startServer(t)
			mgr := srv.deps.App.ClusterManager()
			mgr.QuickMonitorForTest()
			id := string(mgr.ListContexts()[0].ID)
			c := inProcess(srv)
			ctx := context.Background()
			_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
			testza.AssertNoError(t, err)
			req := &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: pods.Namespace(synthetic.GVRPods, 0), Name: pods.Name(synthetic.GVRPods, 0)}
			done := make(chan error, 1)
			go func() {
				var err error
				if force {
					_, err = c.resource.ForceDeleteResource(ctx, req)
				} else {
					_, err = c.resource.DeleteResource(ctx, req)
				}
				done <- err
			}()
			<-arrived
			outage.Silence()
			err = <-done
			close(release)
			t.Log(err)
			testza.AssertTrue(t, err != nil && strings.Contains(err.Error(), "may still take effect"), "%v", err)
		})
	}
}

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
