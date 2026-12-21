package server

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

func assertUnavailable(t *testing.T, err error, message string) {
	t.Helper()
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok, "a connect error: %v", err)
	if ok {
		testza.AssertEqual(t, connect.CodeUnavailable, cerr.Code())
		testza.AssertEqual(t, message, cerr.Message())
	}
}

// A cluster that goes silent holds up no RPC: the ones that wait for it are
// answered, new ones are refused, each naming the cluster, and another
// cluster is not affected. The write that was already sent is not cut.
func TestAvailability_SilentClusterHoldsUpNoRPC(t *testing.T) {
	freshState(t)
	pods := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1})
	api := pods.Handler()
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	written := make(chan error, 1)
	outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/namespaces":
			arrived <- struct{}{}
			<-r.Context().Done()
		case r.Method == http.MethodDelete:
			arrived <- struct{}{}
			<-release
			written <- r.Context().Err()
		}
		api.ServeHTTP(w, r)
	}))
	live := clustertest.Serve(t, pods.Handler())
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL(), "live": live.URL()}))
	srv := startServer(t)
	mgr := srv.deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	ids := map[string]string{}
	for _, kc := range mgr.ListContexts() {
		ids[kc.Name] = string(kc.ID)
	}
	c := inProcess(srv)
	ctx := context.Background()
	for _, id := range ids {
		_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}

	read, write := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: ids["prod"]})
		read <- err
	}()
	go func() {
		_, err := c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: ids["prod"], Gvr: synthetic.GVRPods,
			Namespace: pods.Namespace(synthetic.GVRPods, 0), Name: pods.Name(synthetic.GVRPods, 0)})
		write <- err
	}()
	<-arrived
	<-arrived
	outage.Silence()

	refusal := `cluster "prod" is unreachable: ` + outage.URL()[len("https://"):] + `: no answer`
	assertUnavailable(t, <-read, refusal)
	assertUnavailable(t, <-write, refusal+"; deleting a resource was already sent and may still take effect")
	_, err := c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: ids["prod"]})
	assertUnavailable(t, err, refusal)
	_, err = c.app.GetClusterHealth(ctx, &kladosv1.ContextRequest{Context: ids["prod"]})
	assertUnavailable(t, err, refusal)
	_, err = c.resource.ListResourcesWithVersion(ctx, &kladosv1.ListResourcesWithVersionRequest{Context: ids["live"], Gvr: synthetic.GVRPods})
	testza.AssertNoError(t, err)

	close(release)
	testza.AssertNil(t, <-written, "the write was cut")
	_, err = c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: ids["prod"]})
	testza.AssertNoError(t, err)
}
