package server

import (
	"context"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// A write made while the first verdict on a silent cluster is out never
// leaves the machine: what does its answer say?
func TestReview_WriteNeverSentIsNotCalledSent(t *testing.T) {
	freshState(t)
	var writes atomic.Int32
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1}).Handler()
	outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			writes.Add(1)
		}
		api.ServeHTTP(w, r)
	}))
	outage.Silence()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	srv := startServer(t)
	mgr := srv.deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	c := inProcess(srv)
	ctx := context.Background()
	wrong, right := 0, 0
	var example string
	for range 40 {
		_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		_, err = c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
		if strings.Contains(fmt.Sprint(err), "was already sent") {
			wrong++
			example = err.Error()
		} else {
			right++
		}
		_, err = c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	t.Logf("%d of %d writes that were never sent (server saw %d) were called sent: %s", wrong, wrong+right, writes.Load(), example)
	testza.AssertEqual(t, 0, wrong)
}

// The server takes a write and the connection breaks before the answer.
func TestReview_LostAnswerOfAWrite(t *testing.T) {
	freshState(t)
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1}).Handler()
	arrived := make(chan struct{}, 9)
	var writes atomic.Int32
	outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			writes.Add(1)
			arrived <- struct{}{}
			time.Sleep(300 * time.Millisecond)
		}
		api.ServeHTTP(w, r)
	}))
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	srv := startServer(t)
	mgr := srv.deps.App.ClusterManager()
	id := string(mgr.ListContexts()[0].ID)
	c := inProcess(srv)
	ctx := context.Background()
	_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
	testza.AssertNoError(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
		done <- err
	}()
	<-arrived
	outage.Refuse()
	err = <-done
	time.Sleep(500 * time.Millisecond)
	t.Logf("server got the write %d time(s); the answer: %v", writes.Load(), err)
	testza.AssertEqual(t, int32(1), writes.Load())
	testza.AssertContains(t, fmt.Sprint(err), "may still take effect")
}

// Many RPCs answered early, their calls ending later: no race, no goroutine
// left once the cluster is gone.
func TestReview_EarlyAnswersLeaveNothing(t *testing.T) {
	freshState(t)
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1}).Handler()
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	srv := startServer(t)
	mgr := srv.deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	id := string(mgr.ListContexts()[0].ID)
	c := inProcess(srv)
	ctx := context.Background()
	round := func() {
		_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		_, err = c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		outage.Silence()
		done := make(chan error, 40)
		for i := range 40 {
			go func() {
				var err error
				if i%2 == 0 {
					_, err = c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: id})
				} else {
					_, err = c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
				}
				done <- err
			}()
		}
		for range 40 {
			select {
			case err := <-done:
				testza.AssertNotNil(t, err)
			case <-time.After(20 * time.Second):
				t.Fatal("an RPC hung")
			}
		}
		outage.Restore()
		time.Sleep(200 * time.Millisecond)
		_, err = c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	round()
	time.Sleep(3 * time.Second)
	before := runtime.NumGoroutine()
	for range 10 {
		round()
	}
	after := 0
	for range 100 {
		time.Sleep(100 * time.Millisecond)
		if after = runtime.NumGoroutine(); after <= before+5 {
			break
		}
	}
	t.Logf("goroutines %d -> %d", before, after)
	testza.AssertTrue(t, after <= before+5)
}
