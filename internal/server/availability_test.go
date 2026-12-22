package server

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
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

// oneCluster is a server over one context "prod" behind an outage.
func oneCluster(t *testing.T, h http.Handler, before func(*clustertest.Outage)) (c rpcClients, srv *Server, outage *clustertest.Outage, id string) {
	t.Helper()
	freshState(t)
	outage = clustertest.Serve(t, h)
	if before != nil {
		before(outage)
	}
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	srv = startServer(t)
	mgr := srv.deps.App.ClusterManager()
	mgr.QuickMonitorForTest()
	return inProcess(srv), srv, outage, string(mgr.ListContexts()[0].ID)
}

func onePodAPI() http.Handler {
	return synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1}).Handler()
}

// callAbout sends an RPC that says little more than which context it is for.
func callAbout(ctx context.Context, t *testing.T, client *connect.Client, spec connect.Spec, id string) error {
	t.Helper()
	md := spec.Schema.(protoreflect.MethodDescriptor)
	in, err := protoregistry.GlobalTypes.FindMessageByName(md.Input().FullName())
	testza.AssertNoError(t, err)
	out, err := protoregistry.GlobalTypes.FindMessageByName(md.Output().FullName())
	testza.AssertNoError(t, err)
	req := in.New()
	fields := req.Descriptor().Fields()
	req.Set(fields.ByName("context"), protoreflect.ValueOfString(id))
	if object := fields.ByName("object_json"); object != nil {
		req.Set(object, protoreflect.ValueOfBytes([]byte("{}")))
	}
	return client.CallUnary(ctx, spec, req.Interface(), out.New().Interface())
}

// Every RPC that names a context is answered while its cluster is down: with
// the refusal, or by klados itself.
func TestAvailability_EveryRPCIsAnsweredWhileTheClusterIsDown(t *testing.T) {
	_, srv, _, id := oneCluster(t, onePodAPI(), (*clustertest.Outage).Refuse)
	mgr := srv.deps.App.ClusterManager()
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	refusal := mgr.Serve(context.Background(), cluster.Request{Context: id}, func(context.Context) error { return nil })
	testza.AssertNotNil(t, refusal)

	cs := srv.connectServer()
	client := connect.NewClient(connectinprocess.New(cs))
	for spec := range cs.Specs() {
		if contextField(spec) == nil || stateProcedures[spec.Procedure] || connectionProcedures[spec.Procedure] {
			continue
		}
		t.Run(spec.Procedure, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := callAbout(ctx, t, client, spec, id)
			testza.AssertNoError(t, ctx.Err(), "it was not answered")
			if !localProcedures[spec.Procedure] {
				assertUnavailable(t, err, refusal.Error())
			}
		})
	}
}

// A write that stops at the gate while the first verdict is out was never
// sent, and its answer does not say otherwise.
func TestAvailability_WriteNeverSentIsNotCalledSent(t *testing.T) {
	var writes atomic.Int32
	api := onePodAPI()
	c, _, _, id := oneCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			writes.Add(1)
		}
		api.ServeHTTP(w, r)
	}), (*clustertest.Outage).Silence)
	ctx := context.Background()
	for range 10 {
		_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		_, err = c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
		testza.AssertEqual(t, connect.CodeUnavailable, connect.CodeOf(err))
		testza.AssertNotContains(t, err.Error(), "take effect")
		_, err = c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, int32(0), writes.Load())
}

// Writes whose cluster goes silent after it got them: each answer says so.
func TestAvailability_WriteUnderWayIsCalledSent(t *testing.T) {
	ref := func(id string) *kladosv1.ResourceRefRequest {
		return &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"}
	}
	for action, write := range map[string]func(c rpcClients, id string) error{
		"deleting a resource": func(c rpcClients, id string) error {
			_, err := c.resource.DeleteResource(context.Background(), ref(id))
			return err
		},
		"force-deleting a resource": func(c rpcClients, id string) error {
			_, err := c.resource.ForceDeleteResource(context.Background(), ref(id))
			return err
		},
		"cordoning a node": func(c rpcClients, id string) error {
			_, err := c.drain.CordonNode(context.Background(), &kladosv1.DrainNodeRequest{Context: id, NodeName: "x"})
			return err
		},
	} {
		t.Run(action, func(t *testing.T) {
			api := &agreeableAPI{}
			arrived, release := make(chan struct{}, 1), make(chan struct{})
			c, _, outage, id := oneCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete || r.Method == http.MethodPatch {
					arrived <- struct{}{}
					<-release
				}
				api.ServeHTTP(w, r)
			}), nil)
			defer close(release)
			_, err := c.cluster.Connect(context.Background(), &kladosv1.ContextRequest{Context: id})
			testza.AssertNoError(t, err)
			answered := make(chan error, 1)
			go func() { answered <- write(c, id) }()
			<-arrived
			outage.Silence()
			assertUnavailable(t, <-answered, `cluster "prod" is unreachable: `+outage.URL()[len("https://"):]+": no answer; "+action+" was already sent and may still take effect")
		})
	}
}

// Stopping a volume browser names a pod and no context, and is answered like
// the rest: on a read-only cluster too, for the pod is klados's own.
func TestAvailability_StoppingAVolumeBrowserIsNotHeldUp(t *testing.T) {
	api := &agreeableAPI{}
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	c, srv, outage, id := oneCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			arrived <- struct{}{}
			<-release
		}
		api.ServeHTTP(w, r)
	}), nil)
	ctx := context.Background()
	_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
	testza.AssertNoError(t, err)
	_, err = c.volumeBrowser.Spawn(ctx, &kladosv1.VolumeBrowserSpawnRequest{RequestJson: []byte(`{"contextName":"` + id + `","namespace":"default","pvcName":"x"}`)})
	testza.AssertNoError(t, err)
	srv.deps.App.Config().Read(func(c *config.Config) { c.ReadOnly = true })
	pod := srv.deps.App.VolumeBrowserManager().ListManaged(id)[0].ID
	answered := make(chan error, 1)
	stop := func() error {
		_, err := c.volumeBrowser.Stop(ctx, &kladosv1.VolumeBrowserIDRequest{Id: pod})
		return err
	}
	go func() { answered <- stop() }()
	<-arrived
	outage.Silence()
	refusal := `cluster "prod" is unreachable: ` + outage.URL()[len("https://"):] + ": no answer"
	assertUnavailable(t, <-answered, refusal+"; stopping a volume browser was already sent and may still take effect")
	assertUnavailable(t, stop(), refusal)
	close(release)
}

// The connection breaks after the server took a write: the answer says that
// it may have taken effect.
func TestAvailability_LostAnswerOfAWrite(t *testing.T) {
	arrived, release := make(chan struct{}, 8), make(chan struct{})
	var writes atomic.Int32
	c, srv, outage, id := oneCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		writes.Add(1)
		arrived <- struct{}{}
		<-release
	}), nil)
	defer close(release)
	ctx := context.Background()
	testza.AssertNoError(t, srv.deps.App.ClusterManager().Connect(ctx, id))
	done := make(chan error, 1)
	go func() {
		_, err := c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
		done <- err
	}()
	<-arrived
	outage.Refuse()
	testza.AssertContains(t, (<-done).Error(), "deleting a resource was already sent and may still take effect")
	testza.AssertEqual(t, int32(1), writes.Load())
}

// Many RPCs answered early, their calls ending later: no goroutine is left
// once the cluster is gone.
func TestAvailability_EarlyAnswersLeaveNothing(t *testing.T) {
	c, _, outage, id := oneCluster(t, onePodAPI(), nil)
	ctx := context.Background()
	round := func() {
		_, err := c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		_, err = c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
		outage.Silence()
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				var err error
				if i%2 == 0 {
					_, err = c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: id})
				} else {
					_, err = c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: id, Gvr: synthetic.GVRPods, Namespace: "default", Name: "x"})
				}
				testza.AssertNotNil(t, err)
			})
		}
		wg.Wait()
		outage.Restore()
		_, err = c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	round()
	steady := func(limit int) (n int) {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if n = runtime.NumGoroutine(); n <= limit {
				return n
			}
		}
		return n
	}
	// A first round leaves what runs once per process.
	time.Sleep(2 * time.Second)
	before := runtime.NumGoroutine()
	for range 5 {
		round()
	}
	testza.AssertTrue(t, steady(before+5) <= before+5, "goroutines %d, before %d", runtime.NumGoroutine(), before)
}
