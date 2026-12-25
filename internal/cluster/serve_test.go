package cluster

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// heldAPI answers /version and holds every other request until release.
func heldAPI() (h *countingAPI, arrived chan struct{}, release chan struct{}) {
	arrived, release = make(chan struct{}, 16), make(chan struct{})
	return &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		arrived <- struct{}{}
		<-release
	}}, arrived, release
}

// The cluster goes silent under a read: the caller is told at once, and the
// read is cancelled.
func TestServe_ReadIsAnsweredEarlyAndCancelled(t *testing.T) {
	api, arrived, release := heldAPI()
	f := connectThrough(t, api, "{}", nil)
	defer close(release)
	ended := make(chan error, 1)
	type result struct {
		n   int
		err error
	}
	answered := make(chan result, 1)
	go func() {
		n, err := Ask(context.Background(), f.m, Request{Context: f.id}, func(ctx context.Context) (int, error) {
			err := f.listPodsAs(ctx)
			ended <- ctx.Err()
			return 7, err
		})
		answered <- result{n, err}
	}()
	<-arrived
	f.outage.Silence()
	r := <-answered
	assertRefused(t, r.err, ProblemUnreachable)
	testza.AssertErrorIs(t, <-ended, context.Canceled)

	// While the cluster is down a request does not even start.
	_, err := Ask(context.Background(), f.m, Request{Context: f.id, Write: "deleting a resource"}, func(context.Context) (int, error) {
		t.Error("the request started")
		return 0, nil
	})
	assertRefused(t, err, ProblemUnreachable)
	local, err := Ask(context.Background(), f.m, Request{Context: f.id, Local: true}, func(context.Context) (int, error) { return 3, nil })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 3, local)
}

// A write of two calls: the first was sent when the cluster went silent. The
// caller is told that it may take effect; the write goes on to its end, its
// second call waiting for the cluster, and each is sent once. The second
// call is a library's that brings no context.
func TestServe_WriteUnderWayGoesOn(t *testing.T) {
	api, arrived, release := heldAPI()
	f := connectThrough(t, api, "{}", nil)
	ctx, leave := context.WithCancel(context.Background())
	done := make(chan error, 1)
	answered := make(chan error, 1)
	go func() {
		answered <- f.m.Serve(ctx, Request{Context: f.id, Write: "deleting a resource"}, func(ctx context.Context) error {
			cfg, _, err := f.m.ResolvedClient(ctx, f.id, "")
			if err != nil {
				return err
			}
			library, err := kubernetes.NewForConfig(cfg)
			if err != nil {
				return err
			}
			for range 2 {
				_ = library.CoreV1().Pods("ns").Delete(context.Background(), "x", metav1.DeleteOptions{})
			}
			done <- ctx.Err()
			return nil
		})
	}()
	<-arrived
	f.outage.Silence()
	err := <-answered
	leave()
	assertRefused(t, err, ProblemUnreachable)
	uncertain, ok := errors.AsType[*UncertainWriteError](err)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "deleting a resource was already sent and may still take effect", uncertain.Note())
	close(release)
	f.outage.Restore()
	testza.AssertNoError(t, <-done)
	testza.AssertEqual(t, 2, api.count(http.MethodDelete))
}

// A write whose cluster goes down before it sent anything is over: the
// refusal says nothing of effects, and it is not sent when the cluster is
// back.
func TestServe_WriteThatSentNothingNeverWill(t *testing.T) {
	api, arrived, release := heldAPI()
	f := connectThrough(t, api, "{}", nil)
	started, goOn := make(chan struct{}), make(chan struct{})
	late := make(chan error, 1)
	answered := make(chan error, 1)
	go func() {
		answered <- f.m.Serve(context.Background(), Request{Context: f.id, Write: "deleting a resource"}, func(ctx context.Context) error {
			_ = f.listPodsAs(ctx)
			close(started)
			<-goOn
			conn, err := f.m.GetConnection(f.id)
			if err == nil {
				err = conn.Clientset.CoreV1().Pods("ns").Delete(ctx, "x", metav1.DeleteOptions{})
			}
			late <- err
			return err
		})
	}()
	<-arrived
	close(release)
	<-started
	f.outage.Refuse()
	err := <-answered
	assertRefused(t, err, ProblemUnreachable)
	_, uncertain := errors.AsType[*UncertainWriteError](err)
	testza.AssertFalse(t, uncertain, "%v", err)
	f.outage.Restore()
	f.await(t, StatusConnected)
	close(goOn)
	testza.AssertNotNil(t, <-late)
	testza.AssertEqual(t, 0, api.count(http.MethodDelete))
}

// Its connection breaks under a write: the error says that it may have taken
// effect. A write that never got a connection does not say so.
func TestServe_LostAnswerOfAWrite(t *testing.T) {
	api, arrived, release := heldAPI()
	f := connectThrough(t, api, "{}", nil)
	del := func() error {
		return f.m.Serve(context.Background(), Request{Context: f.id, Write: "deleting a resource"}, func(ctx context.Context) error {
			conn, err := f.m.GetConnection(f.id)
			if err != nil {
				return err
			}
			return conn.Clientset.CoreV1().Pods("ns").Delete(ctx, "x", metav1.DeleteOptions{})
		})
	}
	answered := make(chan error, 1)
	go func() { answered <- del() }()
	<-arrived
	f.outage.Refuse()
	testza.AssertContains(t, (<-answered).Error(), "deleting a resource was already sent and may still take effect")
	close(release)
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))

	f.await(t, StatusError)
	testza.AssertNotContains(t, del().Error(), "may still take effect")
}

// A write that is a step of another, one service method calling a second, is
// part of the other's answer.
func TestServe_AWriteInsideAnotherIsAStepOfIt(t *testing.T) {
	api, arrived, release := heldAPI()
	f := connectThrough(t, api, "{}", nil)
	defer close(release)
	answered := make(chan error, 1)
	go func() {
		answered <- f.m.Serve(context.Background(), Request{Context: f.id, Write: "running an action"}, func(ctx context.Context) error {
			return f.m.Serve(ctx, Request{Context: f.id, Write: "deleting a resource"}, func(ctx context.Context) error {
				conn, err := f.m.GetConnection(f.id)
				if err != nil {
					return err
				}
				return conn.Clientset.CoreV1().Pods("ns").Delete(ctx, "x", metav1.DeleteOptions{})
			})
		})
	}()
	<-arrived
	f.outage.Refuse()
	testza.AssertContains(t, (<-answered).Error(), "running an action was already sent and may still take effect")
}

// The cluster goes down at the moment a request is done: it was done, and its
// result is the answer.
func TestAsk_SuccessStaysASuccess(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	returned := make(chan struct{})
	r := Request{Context: f.id, Write: "scaling", Detach: func() bool {
		<-returned
		// Until Ask has the result, too.
		time.Sleep(100 * time.Millisecond)
		return true
	}}
	got, err := Ask(context.Background(), f.m, r, func(context.Context) (int, error) {
		defer close(returned)
		conn.link.set(linkState{phase: phaseRefusing, status: StatusError})
		return 7, nil
	})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 7, got)
}

type firstConn struct{}

// firstConnContext marks the requests of the first connection.
func firstConnContext() func(context.Context, net.Conn) context.Context {
	var n atomic.Int32
	return func(ctx context.Context, _ net.Conn) context.Context {
		if n.Add(1) == 1 {
			ctx = context.WithValue(ctx, firstConn{}, true)
		}
		return ctx
	}
}

// A call that takes long on a healthy connection is not taken for one on a
// dead connection because the API server is slow to answer the monitor too.
func TestLink_SlowServerLosesNoConnection(t *testing.T) {
	api, arrived, release := heldAPI()
	slow := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-slow:
			// Only a request on a connection of its own is answered.
			if r.URL.Path == "/version" && r.Context().Value(firstConn{}) != nil {
				<-r.Context().Done()
				return
			}
		default:
		}
		api.ServeHTTP(w, r)
	})
	outage := clustertest.ServeConns(t, h, firstConnContext())
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	m.timing.silence, m.timing.attempt, m.timing.patient = 4*time.Second, 6*time.Second, 6*time.Second
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	f := linkFixture{m: m, log: log, outage: outage, id: id}
	f.await(t, StatusConnected)
	conn, _ := m.GetConnection(id)
	first := conn.link.currentPool()
	write := make(chan error, 1)
	go func() {
		write <- conn.Clientset.CoreV1().Pods("ns").Delete(Writing(context.Background(), nil), "x", metav1.DeleteOptions{})
	}()
	<-arrived
	close(slow)
	eventually(t, "calls to move to another connection", func() bool { return conn.link.currentPool() != first })
	select {
	case err := <-write:
		t.Fatalf("the write was cut: %v", err)
	case <-time.After(5 * time.Second):
	}
	close(release)
	err := <-write
	testza.AssertContains(t, err.Error(), "not found")
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))
	testza.AssertEqual(t, []string{"connecting", "connected"}, log.statuses(id))
}

// After RefuseWrites nothing but reads and access reviews leaves klados,
// whoever sends it and however it builds its client.
func TestRefuseWrites_OnlyReadsReachTheCluster(t *testing.T) {
	var writes, reviews atomic.Int32
	outage := clustertest.Serve(t, &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/apis/authorization.k8s.io/"):
			reviews.Add(1)
		case r.Method != http.MethodGet, strings.HasSuffix(r.URL.Path, "/pod-0000000/exec"), strings.HasSuffix(r.URL.Path, "/portforward"):
			writes.Add(1)
		}
	}})
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	m.RefuseWrites()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	ctx := Writing(context.Background(), nil)

	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	library, _, err := m.ResolvedClient(ctx, id, "")
	testza.AssertNoError(t, err)
	helm, err := kubernetes.NewForConfig(library)
	testza.AssertNoError(t, err)

	for name, c := range map[string]kubernetes.Interface{"services": conn.Clientset, "a library": helm} {
		pods := c.CoreV1().Pods("ns-000")
		_, create := pods.Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "x"}}, metav1.CreateOptions{})
		_, patch := pods.Patch(ctx, "pod-0000000", types.MergePatchType, []byte("{}"), metav1.PatchOptions{})
		tunnel := func(verb, sub string) error {
			return c.CoreV1().RESTClient().Verb(verb).Namespace("ns-000").Resource("pods").Name("pod-0000000").SubResource(sub).Do(ctx).Error()
		}
		for what, err := range map[string]error{
			"create":            create,
			"patch":             patch,
			"delete":            pods.Delete(ctx, "pod-0000000", metav1.DeleteOptions{}),
			"exec":              tunnel(http.MethodPost, "exec"),
			"exec by WebSocket": tunnel(http.MethodGet, "exec"),
			"port-forward":      tunnel(http.MethodGet, "portforward"),
		} {
			_, refused := errors.AsType[*WriteRefusedError](err)
			testza.AssertTrue(t, refused, "%s, %s: want a WriteRefusedError, got %v", name, what, err)
		}
		_, err := pods.Get(ctx, "pod-0000000", metav1.GetOptions{})
		testza.AssertNoError(t, err)
		// A pod may have the name of a subresource.
		_, err = pods.Get(ctx, "exec", metav1.GetOptions{})
		testza.AssertTrue(t, apierrors.IsNotFound(err), "got %v", err)
	}
	_, err = m.CheckAccess(ctx, id, "ns-000", "get", "", "pods")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int32(0), writes.Load())
	testza.AssertTrue(t, reviews.Load() > 0)
}

// Under ReadsOnly a write is refused on a cluster that takes them, also when
// Serve runs it; the same call without the mark goes through.
func TestReadsOnly_RefusesTheWritesOfItsCallsAlone(t *testing.T) {
	outage := clustertest.Serve(t, syntheticAPI())
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	remove := func(ctx context.Context) error {
		return conn.Clientset.CoreV1().Pods("ns-000").Delete(ctx, "pod-0000000", metav1.DeleteOptions{})
	}
	read := func(ctx context.Context) error {
		_, err := conn.Clientset.CoreV1().Pods("ns-000").Get(ctx, "pod-0000000", metav1.GetOptions{})
		return err
	}

	marked := ReadsOnly(context.Background())
	for name, ctx := range map[string]context.Context{"plain": marked, "FailFast": FailFast(marked), "ThroughOutages": ThroughOutages(marked), "Writing": Writing(marked, nil)} {
		_, refused := errors.AsType[*WriteRefusedError](remove(ctx))
		testza.AssertTrue(t, refused, name)
		testza.AssertNoError(t, read(ctx), name)
	}
	for _, write := range []string{"", "deleting a resource"} {
		_, refused := errors.AsType[*WriteRefusedError](m.Serve(marked, Request{Context: id, Write: write}, remove))
		testza.AssertTrue(t, refused, "write %q", write)
	}
	testza.AssertNoError(t, m.Serve(context.Background(), Request{Context: id, Write: "deleting a resource"}, remove))
}

// What only tries a write out passes where nothing may be written, if it says so
// and is one: the API server is told to store nothing, and sees it itself.
func TestDryRuns_PassWhereWritesDoNot(t *testing.T) {
	var got []string
	outage := clustertest.Serve(t, &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		if r.Method != http.MethodGet {
			got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		}
	}})
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	m.RefuseWrites()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	bg := context.Background()
	testza.AssertNoError(t, m.Connect(bg, id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	create := func(dryRun ...string) func(context.Context) error {
		return func(ctx context.Context) error {
			req := conn.Clientset.CoreV1().RESTClient().Post().Namespace("ns-000").Resource("pods").SetHeader("Content-Type", "application/json").Body([]byte(`{"kind":"Pod","apiVersion":"v1","metadata":{"name":"x"}}`))
			for _, v := range dryRun {
				req.Param("dryRun", v)
			}
			return req.Do(ctx).Error()
		}
	}
	through := func(sub string) func(context.Context) error {
		return func(ctx context.Context) error {
			return conn.Clientset.CoreV1().RESTClient().Post().Namespace("ns-000").Resource("pods").Name("pod-0000000").SubResource(sub).Param("dryRun", "All").Do(ctx).Error()
		}
	}
	// The server goes by the body of a DELETE, which says nothing of a dry run here.
	remove := func(ctx context.Context) error {
		return conn.Clientset.CoreV1().RESTClient().Delete().Namespace("ns-000").Resource("pods").Name("pod-0000000").Param("dryRun", "All").Body(&metav1.DeleteOptions{}).Do(ctx).Error()
	}
	refused := func(err error) bool {
		_, ok := errors.AsType[*WriteRefusedError](err)
		return ok
	}
	for name, ctx := range map[string]context.Context{"plain": DryRuns(bg), "under ReadsOnly": DryRuns(ReadsOnly(bg)), "before it": ReadsOnly(DryRuns(bg))} {
		testza.AssertNoError(t, create("All")(ctx), name)
		testza.AssertTrue(t, refused(create()(ctx)), name)
		testza.AssertTrue(t, refused(create("Some")(ctx)), name)
		testza.AssertTrue(t, refused(create("All", "Some")(ctx)), name)
		testza.AssertTrue(t, refused(remove(ctx)), name)
		testza.AssertTrue(t, refused(through("exec")(ctx)), name)
		testza.AssertTrue(t, refused(through("proxy")(ctx)), name)
	}
	testza.AssertNoError(t, m.Serve(ReadsOnly(bg), Request{Context: id}, func(ctx context.Context) error { return create("All")(DryRuns(ctx)) }))
	testza.AssertTrue(t, refused(create("All")(bg)), "it does not say so")
	testza.AssertTrue(t, refused(create("All")(Writing(bg, nil))), "it says that it writes")
	const sent = "POST /api/v1/namespaces/ns-000/pods?dryRun=All"
	testza.AssertEqual(t, []string{sent, sent, sent, sent}, got)
}

// A write that nobody named goes to no cluster, whoever sends it: a service
// that calls a client itself, one that a read passes through, or a library.
func TestGate_AWriteMustBeNamed(t *testing.T) {
	var writes atomic.Int32
	outage := clustertest.Serve(t, &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		if r.Method != http.MethodGet || strings.HasSuffix(r.URL.Path, "/exec") {
			writes.Add(1)
		}
	}})
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	bg := context.Background()
	testza.AssertNoError(t, m.Connect(bg, id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	remove := func(ctx context.Context) error {
		return conn.Clientset.CoreV1().Pods("ns-000").Delete(ctx, "pod-0000000", metav1.DeleteOptions{})
	}
	shell := func(ctx context.Context) error {
		return conn.Clientset.CoreV1().RESTClient().Get().Namespace("ns-000").Resource("pods").Name("pod-0000000").SubResource("exec").Do(ctx).Error()
	}
	library := func(ctx context.Context) error {
		cfg, _, err := m.ResolvedClient(ctx, id, "")
		testza.AssertNoError(t, err)
		helm, err := kubernetes.NewForConfig(cfg)
		testza.AssertNoError(t, err)
		return helm.CoreV1().Pods("ns-000").Delete(bg, "pod-0000001", metav1.DeleteOptions{})
	}
	refused := func(err error) bool {
		_, ok := errors.AsType[*WriteRefusedError](err)
		return ok
	}

	for name, call := range map[string]func(context.Context) error{"write": remove, "shell": shell, "library": library} {
		for how, ctx := range map[string]context.Context{"plain": bg, "FailFast": FailFast(bg), "ThroughOutages": ThroughOutages(bg)} {
			testza.AssertTrue(t, refused(call(ctx)), "%s, %s", name, how)
		}
		testza.AssertTrue(t, refused(m.Serve(bg, Request{Context: id}, call)), "%s, served as a read", name)
	}
	testza.AssertEqual(t, int32(0), writes.Load())

	testza.AssertNoError(t, m.Serve(bg, Request{Context: id, Write: "deleting a resource"}, remove))
	testza.AssertNoError(t, library(Writing(bg, nil)))
	testza.AssertFalse(t, refused(shell(FailFast(ThroughOutages(Writing(bg, nil))))), "the mark survives the others")
	testza.AssertEqual(t, int32(3), writes.Load())
}

// What allows a write is asked right before each goes out, also after it
// waited for the cluster.
func TestGate_AsksAgainBeforeEachWrite(t *testing.T) {
	outage := clustertest.Serve(t, syntheticAPI())
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	bg := context.Background()
	testza.AssertNoError(t, m.Connect(bg, id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)

	var denied atomic.Bool
	no := errors.New("no more")
	ctx := Writing(bg, func() error {
		if denied.Load() {
			return no
		}
		return nil
	})
	pods := conn.Clientset.CoreV1().Pods("ns-000")
	testza.AssertNoError(t, pods.Delete(ctx, "pod-0000000", metav1.DeleteOptions{}))

	outage.Refuse()
	eventually(t, "the outage to be known", func() bool { return conn.Usable() != nil })
	waited := make(chan error, 1)
	go func() { waited <- pods.Delete(ctx, "pod-0000001", metav1.DeleteOptions{}) }()
	denied.Store(true)
	outage.Restore()
	testza.AssertErrorIs(t, <-waited, no)
	_, err = pods.Get(ctx, "pod-0000001", metav1.GetOptions{})
	testza.AssertNoError(t, err, "a read asks nobody, and the pod is there")
}

// A shell over a WebSocket is a GET, and a write in all that the gate does with one:
// what is asked before it goes out, and that it goes out once.
func TestGate_AShellOverAWebSocketIsAWrite(t *testing.T) {
	var shells atomic.Int32
	api := syntheticAPI()
	outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/exec") {
			api.ServeHTTP(w, r)
			return
		}
		shells.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	bg := context.Background()
	testza.AssertNoError(t, m.Connect(bg, id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	shell := func(ctx context.Context) error {
		return conn.Clientset.CoreV1().RESTClient().Get().Namespace("ns-000").Resource("pods").Name("pod-0000000").SubResource("exec").Do(ctx).Error()
	}
	testza.AssertNotNil(t, shell(Writing(bg, nil)))
	testza.AssertEqual(t, int32(1), shells.Load(), "it is not sent again after a 503 with Retry-After")

	op := &operation{abandoned: errors.New("given up")}
	testza.AssertErrorIs(t, shell(manner{writes: true, op: op}.mark(bg)), op.abandoned)
	testza.AssertEqual(t, int32(1), shells.Load())
}
