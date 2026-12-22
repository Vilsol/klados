package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// freshState points the config and session at empty directories. xdg reloads
// after the environment is restored (cleanups run last first), so a later
// test never reads this test's state.
func freshState(t *testing.T) {
	t.Helper()
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
}

// startServer bootstraps the app over the kubeconfigs in $KUBECONFIG and
// the state in the XDG directories, with port forwarding available.
func startServer(t *testing.T) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	caps := Capabilities{Mode: "desktop", PortForwarding: true}
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), caps)
	testza.AssertNoError(t, err)
	t.Cleanup(func() {
		cancel()
		deps.Shutdown()
	})
	return New(ctx, hub, deps, Options{Addr: "127.0.0.1:0", Capabilities: caps, LoopbackOnly: true, AuthToken: testToken})
}

func inProcess(srv *Server) rpcClients {
	return newRPCClients(connect.NewClient(connectinprocess.New(srv.connectServer())))
}

// twoProds is the app over two kubeconfig files that both define "prod", in
// that load order, each on its own synthetic API server: the first with two
// pods, the second with five. first and second are their ids.
type twoProds struct {
	srv           *Server
	c             rpcClients
	first, second string
	apiB          *synthetic.Cluster
}

func newTwoProds(t *testing.T) twoProds {
	t.Helper()
	freshState(t)
	apiA := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1})
	apiB := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 5}, Namespaces: 1})
	dir := t.TempDir()
	var files []string
	for _, api := range []*synthetic.Cluster{apiA, apiB} {
		hs := httptest.NewServer(api.Handler())
		t.Cleanup(hs.Close)
		p := filepath.Join(dir, string(rune('a'+len(files)))+".yaml")
		testza.AssertNoError(t, synthetic.WriteKubeconfig(p, "prod", hs.URL))
		files = append(files, p)
	}
	t.Setenv("KUBECONFIG", files[0]+string(os.PathListSeparator)+files[1])
	srv := startServer(t)
	p := twoProds{srv: srv, c: inProcess(srv), apiB: apiB}
	for _, kc := range srv.deps.App.ClusterManager().ListContexts() {
		switch kc.SourcePath {
		case files[0]:
			p.first = string(kc.ID)
		case files[1]:
			p.second = string(kc.ID)
		}
	}
	testza.AssertNotEqual(t, "", p.first)
	testza.AssertNotEqual(t, "", p.second)
	return p
}

func (p twoProds) connected(id string) bool {
	_, err := p.srv.deps.App.ClusterManager().GetConnection(id)
	return err == nil
}

func assertNotFound(t *testing.T, err error, ref string) {
	t.Helper()
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok, "a connect error: %v", err)
	if ok {
		testza.AssertEqual(t, connect.CodeNotFound, cerr.Code())
		testza.AssertEqual(t, `context "`+ref+`" is not loaded`, cerr.Message())
	}
}

// Every unary RPC whose request names a context resolves it before the
// handler: an unknown reference is CodeNotFound, whatever the service.
func TestContextRefs_EveryContextRPCRefusesAnUnknownReference(t *testing.T) {
	freshState(t)
	writeKubeconfigs(t, []string{"c1"}, "https://c1.invalid:6443")
	srv := startServer(t)
	cs := srv.connectServer()
	client := connect.NewClient(connectinprocess.New(cs))
	n := 0
	for spec := range cs.Specs() {
		if contextField(spec) == nil {
			continue
		}
		n++
		md := spec.Schema.(protoreflect.MethodDescriptor)
		in, err := protoregistry.GlobalTypes.FindMessageByName(md.Input().FullName())
		testza.AssertNoError(t, err)
		out, err := protoregistry.GlobalTypes.FindMessageByName(md.Output().FullName())
		testza.AssertNoError(t, err)
		req := in.New()
		req.Set(req.Descriptor().Fields().ByName("context"), protoreflect.ValueOfString("nope"))
		err = client.CallUnary(context.Background(), spec, req.Interface(), out.New().Interface())
		t.Run(spec.Procedure, func(t *testing.T) { assertNotFound(t, err, "nope") })
	}
	testza.AssertTrue(t, n > 50, "every RPC with a context: %d", n)
}

// A connection by id reaches that context; a context name is no reference,
// even of a context it alone has.
func TestContextRefs_ConnectByIDNotName(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()

	_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, p.connected(p.second))
	testza.AssertFalse(t, p.connected(p.first))
	// A call waits for the cluster to be found there, so it is connected.
	_, err = p.c.cluster.ListNamespaces(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	status, err := p.c.cluster.GetStatus(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int32(2), status.GetStatus())

	for _, call := range []func() error{
		func() error {
			_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: "prod"})
			return err
		},
		func() error {
			_, err := p.c.cluster.GetStatus(ctx, &kladosv1.ContextRequest{Context: "prod"})
			return err
		},
		func() error {
			_, err := p.c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: "prod"})
			return err
		},
	} {
		err := call()
		cerr, ok := errors.AsType[*connect.Error](err)
		testza.AssertTrue(t, ok, "a connect error: %v", err)
		if ok {
			testza.AssertEqual(t, connect.CodeNotFound, cerr.Code())
		}
	}
	testza.AssertFalse(t, p.connected(p.first), "a name connects nothing")
	testza.AssertTrue(t, p.connected(p.second), "a name disconnects nothing")

	_, err = p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.first})
	testza.AssertNoError(t, err)
	_, err = p.c.cluster.Disconnect(ctx, &kladosv1.ContextRequest{Context: p.first})
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, p.connected(p.first))
	testza.AssertTrue(t, p.connected(p.second))
}

// List, get and a mutation by id reach that context's cluster; by name,
// nothing.
func TestContextRefs_ResourcesByIDNotName(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	for _, id := range []string{p.first, p.second} {
		_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}

	count := func(ref string) int {
		res, err := p.c.resource.ListResourcesWithVersion(ctx, &kladosv1.ListResourcesWithVersionRequest{Context: ref, Gvr: synthetic.GVRPods})
		testza.AssertNoError(t, err)
		var items []any
		testza.AssertNoError(t, json.Unmarshal(res.GetItemsJson(), &items))
		return len(items)
	}
	testza.AssertEqual(t, 2, count(p.first))
	testza.AssertEqual(t, 5, count(p.second))
	_, err := p.c.resource.ListResourcesWithVersion(ctx, &kladosv1.ListResourcesWithVersionRequest{Context: "prod", Gvr: synthetic.GVRPods})
	assertNotFound(t, err, "prod")

	ns, name := p.apiB.Namespace(synthetic.GVRPods, 4), p.apiB.Name(synthetic.GVRPods, 4)
	get := func(ref string) error {
		_, err := p.c.resource.GetResource(ctx, &kladosv1.GetResourceRequest{Context: ref, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
		return err
	}
	testza.AssertNoError(t, get(p.second))
	testza.AssertNotNil(t, get(p.first), "the first cluster has no fifth pod")
	assertNotFound(t, get("prod"), "prod")

	_, err = p.c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: "prod", Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
	assertNotFound(t, err, "prod")
	testza.AssertEqual(t, 5, count(p.second))
	_, err = p.c.resource.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: p.second, Gvr: synthetic.GVRPods, Namespace: ns, Name: name})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 4, count(p.second))
	testza.AssertEqual(t, 2, count(p.first))
}

// Logs, exec, log downloads and Helm reach the context whose id they carry:
// only the second file's prod is connected, so a call by the first's id
// finds it not connected, one by the second's does not, and one by name is
// NotFound. Errors name the context by its display name.
func TestContextRefs_StreamsAndHelmByIDNotName(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	ns, pod := p.apiB.Namespace(synthetic.GVRPods, 0), p.apiB.Name(synthetic.GVRPods, 0)

	logs, err := p.c.log.StartLogStream(ctx, &kladosv1.StartLogStreamRequest{Context: p.second, Namespace: ns, PodName: pod})
	testza.AssertNoError(t, err)
	_, _ = p.c.log.StopLogStream(ctx, &kladosv1.StopLogStreamRequest{StreamId: logs.GetStreamId()})
	_, err = p.c.log.StartLogStream(ctx, &kladosv1.StartLogStreamRequest{Context: p.first, Namespace: ns, PodName: pod})
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), `not connected to "prod · a.yaml"`)
	_, err = p.c.log.StartLogStream(ctx, &kladosv1.StartLogStreamRequest{Context: "prod", Namespace: ns, PodName: pod})
	assertNotFound(t, err, "prod")

	exec, err := p.c.exec.OpenExecSession(ctx, &kladosv1.OpenExecSessionRequest{Context: p.second, Namespace: ns, PodName: pod})
	testza.AssertNoError(t, err)
	_, _ = p.c.exec.CloseExecSession(ctx, &kladosv1.CloseExecSessionRequest{SessionId: exec.GetSessionId()})
	_, err = p.c.exec.OpenExecSession(ctx, &kladosv1.OpenExecSessionRequest{Context: p.first, Namespace: ns, PodName: pod})
	testza.AssertNotNil(t, err)
	_, err = p.c.exec.OpenExecSession(ctx, &kladosv1.OpenExecSessionRequest{Context: "prod", Namespace: ns, PodName: pod})
	assertNotFound(t, err, "prod")

	_, err = p.c.helm.GetHistory(ctx, &kladosv1.HelmReleaseRequest{Context: p.second, Namespace: ns, ReleaseName: "r"})
	testza.AssertTrue(t, err == nil || !strings.Contains(err.Error(), "not connected"), "by id it reaches the connected cluster: %v", err)
	_, err = p.c.helm.GetHistory(ctx, &kladosv1.HelmReleaseRequest{Context: p.first, Namespace: ns, ReleaseName: "r"})
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), `not connected to "prod · a.yaml"`)
	_, err = p.c.helm.GetHistory(ctx, &kladosv1.HelmReleaseRequest{Context: "prod", Namespace: ns, ReleaseName: "r"})
	assertNotFound(t, err, "prod")

	testza.AssertNoError(t, p.srv.Start(p.srv.ctx))
	t.Cleanup(func() { _ = p.srv.Stop() })
	auth := http.Header{"Cookie": {tokenCookie(p.srv)}}
	download := func(ref string) (int, string) {
		q := url.Values{"context": {ref}, "namespace": {ns}, "pod": {pod}}
		return routeRequest(t, p.srv, http.MethodGet, "/download/logs?"+q.Encode(), "", auth)
	}
	code, body := download(p.first)
	testza.AssertEqual(t, http.StatusBadGateway, code)
	testza.AssertContains(t, body, `not connected to "prod · a.yaml"`)
	code, body = download(p.second)
	testza.AssertFalse(t, strings.Contains(body, "not connected"), "by id the download reaches the connected cluster: %d %s", code, body)
	for _, ref := range []string{"prod", "nope"} {
		code, body = download(ref)
		testza.AssertEqual(t, http.StatusNotFound, code)
		testza.AssertContains(t, body, `context "`+ref+`" is not loaded`)
	}

	bulk := `{"context":"prod","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"` + ns + `","name":"` + pod + `"}]}`
	code, _ = routeRequest(t, p.srv, http.MethodPost, "/bulk/delete", bulk, auth)
	testza.AssertEqual(t, http.StatusNotFound, code, "bulk by name")
}

// A shell is refused on the server for a read-only cluster, the terminal's
// and a UI plugin's ctx.exec.open alike: the context's own setting, the
// global one, never another context of the same name's.
func TestContextRefs_ExecRefusedOnAReadOnlyCluster(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	for _, id := range []string{p.first, p.second} {
		_, err := p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: id})
		testza.AssertNoError(t, err)
	}
	ns, pod := p.apiB.Namespace(synthetic.GVRPods, 0), p.apiB.Name(synthetic.GVRPods, 0)
	open := func(id string) error {
		res, err := p.c.exec.OpenExecSession(ctx, &kladosv1.OpenExecSessionRequest{Context: id, Namespace: ns, PodName: pod})
		if err == nil {
			_, _ = p.c.exec.CloseExecSession(ctx, &kladosv1.CloseExecSessionRequest{SessionId: res.GetSessionId()})
		}
		return err
	}
	refused := func(err error, name string) {
		t.Helper()
		cerr, ok := errors.AsType[*connect.Error](err)
		testza.AssertTrue(t, ok, "a connect error: %v", err)
		if ok {
			testza.AssertEqual(t, connect.CodePermissionDenied, cerr.Code())
			testza.AssertEqual(t, `opening a shell refused: cluster "`+name+`" is read-only`, cerr.Message())
		}
	}

	_, err := p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":true}`)})
	testza.AssertNoError(t, err)
	refused(open(p.second), "prod · b.yaml")
	testza.AssertNoError(t, open(p.first), "the other prod is writable")

	_, err = p.c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: p.second, PatchJson: []byte(`{"readOnly":false}`)})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, open(p.second))

	testza.AssertNoError(t, p.srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	refused(open(p.first), "prod · a.yaml")
}

// Saved port-forwards are kept by context id: one saved for the second
// file's prod is listed and restored for it alone, and its topics go out
// under the id only. A name is NotFound.
func TestContextRefs_PortForwardsByID(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	var mu sync.Mutex
	topics := map[string]int{}
	for _, topic := range []string{"portforward:" + p.first + ":updated", "portforward:prod:updated", "portforward:" + p.second + ":updated"} {
		defer p.srv.hub.On(topic, func([]byte) {
			mu.Lock()
			topics[topic]++
			mu.Unlock()
		})()
	}
	forward := func(id string) []byte {
		b, _ := json.Marshal(config.SavedPortForward{ID: id, Namespace: p.apiB.Namespace(synthetic.GVRPods, 0), TargetKind: "pod", TargetName: p.apiB.Name(synthetic.GVRPods, 0), RemotePort: 80, Enabled: true})
		return b
	}
	_, err := p.c.portForward.SavePortForward(ctx, &kladosv1.PortForwardSaveRequest{Context: p.second, ForwardJson: forward("f-second")})
	testza.AssertNoError(t, err)
	_, err = p.c.portForward.SavePortForward(ctx, &kladosv1.PortForwardSaveRequest{Context: p.first, ForwardJson: forward("f-first")})
	testza.AssertNoError(t, err)
	_, err = p.c.portForward.SavePortForward(ctx, &kladosv1.PortForwardSaveRequest{Context: "prod", ForwardJson: forward("f-name")})
	assertNotFound(t, err, "prod")
	p.srv.deps.App.Config().Read(func(c *config.Config) {
		testza.AssertEqual(t, "f-second", c.PortForwards[p.second][0].ID)
		testza.AssertEqual(t, "f-first", c.PortForwards[p.first][0].ID)
		testza.AssertLen(t, c.PortForwards, 2)
	})

	saved := func(ref string) []config.SavedPortForward {
		res, err := p.c.portForward.ListSavedPortForwards(ctx, &kladosv1.ContextRequest{Context: ref})
		testza.AssertNoError(t, err)
		var out []config.SavedPortForward
		testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &out))
		return out
	}
	testza.AssertEqual(t, "f-first", saved(p.first)[0].ID)
	testza.AssertEqual(t, "f-second", saved(p.second)[0].ID)
	_, err = p.c.portForward.ListSavedPortForwards(ctx, &kladosv1.ContextRequest{Context: "prod"})
	assertNotFound(t, err, "prod")

	status := func(ref string) string {
		res, err := p.c.portForward.ListForwards(ctx, &kladosv1.ContextRequest{Context: ref})
		testza.AssertNoError(t, err)
		var out []struct{ Status string }
		testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &out))
		testza.AssertLen(t, out, 1)
		return out[0].Status
	}
	testza.AssertEqual(t, "waiting", status(p.second))
	_, err = p.c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: p.second})
	testza.AssertNoError(t, err)
	realtimetest.Eventually(t, "the second context's forward is restored", func() bool { return status(p.second) != "waiting" })
	testza.AssertEqual(t, "waiting", status(p.first), "the first context is not connected")

	realtimetest.Eventually(t, "topics under each id", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return topics["portforward:"+p.first+":updated"] > 0 && topics["portforward:"+p.second+":updated"] > 0
	})
	mu.Lock()
	testza.AssertEqual(t, 0, topics["portforward:prod:updated"], "no topic by name")
	mu.Unlock()
}

// Views are keyed by context id: two contexts named prod get their own
// Stores, and a view by name reaches neither.
func TestContextRefs_RealtimeStoresPerID(t *testing.T) {
	p := newTwoProds(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mgr := p.srv.deps.App.ClusterManager()
	for _, id := range []string{p.first, p.second} {
		testza.AssertNoError(t, mgr.Connect(ctx, id))
		_, err := mgr.DiscoverResources(id)
		testza.AssertNoError(t, err)
	}
	rt := p.srv.deps.Realtime
	views := rt.Backend(hubTopics{p.srv.hub}).Views
	acquire := func(ref string) realtime.View {
		v, release, err := views.Acquire(ctx, realtime.Query{Scope: realtime.Scope{Context: ref, GVR: synthetic.GVRPods}})
		testza.AssertNoError(t, err)
		t.Cleanup(release)
		return v
	}
	rows := func(ref string) int {
		v := acquire(ref)
		for ctx.Err() == nil {
			if keys, _, _ := v.Keys(0, 0); v.Status().State == realtime.StateLive {
				return len(keys)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("view of %s never live", ref)
		return 0
	}
	testza.AssertEqual(t, 2, rows(p.first))
	testza.AssertEqual(t, 5, rows(p.second))

	key := func(c string) realtime.SourceKey { return realtime.SourceKey{Context: c, GVR: synthetic.GVRPods} }
	// Compared to nil, not printed: a Store's graph is too large to print.
	testza.AssertTrue(t, rt.Cache.Lookup(key(p.first)) != nil, "the first context's Store")
	testza.AssertTrue(t, rt.Cache.Lookup(key(p.second)) != nil, "the second context's Store")
	testza.AssertEqual(t, 2, rt.Cache.Stats().Stores)

	byName := acquire("prod")
	realtimetest.Eventually(t, "the view by name is of no context", func() bool {
		return byName.Status().State == realtime.StateUnsupported
	})
	keys, _, _ := byName.Keys(0, 0)
	testza.AssertLen(t, keys, 0, "a view by name shows neither cluster's rows")
}

// A held name's parked read-only setting guards its context, addressed by
// id: the prefs the frontend reads say so and why, bulk actions and shells
// are refused; a settings write lands under the id; the name is no
// reference.
func TestContextRefs_HeldNameByID(t *testing.T) {
	freshState(t)
	dir := t.TempDir()
	files := writeKubeconfigs(t, []string{"prod"}, "https://b.invalid:6443")
	t.Setenv("KUBECONFIG", filepath.Join(dir, "missing.yaml")+string(os.PathListSeparator)+files[0])
	cfgPath := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o700))
	testza.AssertNoError(t, os.WriteFile(cfgPath, []byte(`{"clusters":{"prod":{"readOnly":true}}}`), 0o600))
	srv := startServer(t)
	c := inProcess(srv)
	ctx := context.Background()
	id := cluster.ContextID(firstID(t, srv.deps.App.ClusterManager(), "prod"))
	testza.AssertEqual(t, []string{"prod"}, srv.deps.App.Config().HeldNames())

	res, err := c.config.GetResolvedPrefs(ctx, &kladosv1.ContextRequest{Context: string(id)})
	testza.AssertNoError(t, err)
	var prefs config.ResolvedPrefs
	testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &prefs))
	testza.AssertTrue(t, prefs.ReadOnly)
	testza.AssertTrue(t, prefs.HeldReadOnly)
	_, err = c.config.GetResolvedPrefs(ctx, &kladosv1.ContextRequest{Context: "prod"})
	assertNotFound(t, err, "prod")

	testza.AssertNoError(t, srv.Start(srv.ctx))
	t.Cleanup(func() { _ = srv.Stop() })
	bulk := `{"context":"` + string(id) + `","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns","name":"p"}]}`
	code, body := routeRequest(t, srv, http.MethodPost, "/bulk/delete", bulk, http.Header{"Cookie": {tokenCookie(srv)}})
	testza.AssertEqual(t, http.StatusForbidden, code, body)
	testza.AssertContains(t, body, "read-only")
	_, err = c.exec.OpenExecSession(ctx, &kladosv1.OpenExecSessionRequest{Context: string(id), Namespace: "ns", PodName: "p"})
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok, "exec refused by the held read-only flag: %v", err)
	if ok {
		testza.AssertEqual(t, connect.CodePermissionDenied, cerr.Code())
	}

	patch, err := json.Marshal(map[string]any{"displayName": "mine"})
	testza.AssertNoError(t, err)
	_, err = c.config.UpdateClusterSettings(ctx, &kladosv1.ConfigUpdateClusterSettingsRequest{Context: string(id), PatchJson: patch})
	testza.AssertNoError(t, err)
	srv.deps.App.Config().Read(func(cfg *config.Config) {
		testza.AssertEqual(t, "mine", *cfg.Clusters[string(id)].DisplayName, "the write lands under the id")
		testza.AssertNil(t, cfg.Clusters["prod"])
	})

	// Apply to… over the API: the hold ends, merged into the context.
	_, err = c.cluster.ApplyParkedState(ctx, &kladosv1.ParkedStateRequest{Name: "prod", Context: string(id)})
	testza.AssertNoError(t, err)
	srv.deps.App.Config().Read(func(cfg *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"mine"}`, string(must(json.Marshal(cfg.Clusters[string(id)]))))
		testza.AssertLen(t, cfg.HeldContextNames, 0)
	})
	_, err = c.cluster.DiscardParkedState(ctx, &kladosv1.ParkedStateRequest{Name: "prod"})
	testza.AssertNotNil(t, err, "nothing is kept any more")
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// State calls also accept a remembered id that is not loaded; other calls
// only a loaded context.
func TestContextRefs_StateCallsAcceptRememberedIDs(t *testing.T) {
	freshState(t)
	files := writeKubeconfigs(t, []string{"gone", "kept"}, "https://g.invalid:6443")
	srv := startServer(t)
	mgr := srv.deps.App.ClusterManager()
	gone := cluster.ContextID(firstID(t, mgr, "gone"))
	c := inProcess(srv)
	ctx := context.Background()
	// A context removed from its file stays remembered while state is
	// stored under its id.
	_, err := c.config.SetClusterPrefs(ctx, &kladosv1.ConfigSetClusterPrefsRequest{Context: string(gone), PrefsJson: []byte(`{"displayName":"g"}`)})
	testza.AssertNoError(t, err)

	testza.AssertNoError(t, os.WriteFile(files[0], []byte(multiContext("https://g.invalid:6443", "kept")), 0o600))
	mgr.ReloadKubeconfigs(nil)
	_, loaded := mgr.Resolve(string(gone))
	testza.AssertFalse(t, loaded)
	testza.AssertTrue(t, mgr.Remembers(gone))

	_, err = c.config.SetClusterPrefs(ctx, &kladosv1.ConfigSetClusterPrefsRequest{Context: string(gone), PrefsJson: []byte(`{"displayName":"x"}`)})
	testza.AssertNoError(t, err)
	_, err = c.config.SetClusterPrefs(ctx, &kladosv1.ConfigSetClusterPrefsRequest{Context: "gone", PrefsJson: []byte(`{"displayName":"x"}`)})
	assertNotFound(t, err, "gone")
	_, err = c.cluster.Connect(ctx, &kladosv1.ContextRequest{Context: string(gone)})
	assertNotFound(t, err, string(gone))
}

func multiContext(server string, names ...string) string {
	out := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: \"" + server + "\"}\nusers:\n- name: u\n  user: {token: tok}\ncontexts:\n"
	for _, n := range names {
		out += "- name: \"" + n + "\"\n  context: {cluster: c, user: u}\n"
	}
	return out
}

// A plugin command names the cluster it acts on: without one it is refused,
// never run on a guessed cluster; an unknown one is NotFound.
func TestContextRefs_PluginCommandNeedsItsContext(t *testing.T) {
	p := newTwoProds(t)
	ctx := context.Background()
	_, err := p.c.plugin.InvokeCommand(ctx, &kladosv1.PluginInvokeCommandRequest{PluginName: "p", CommandId: "c"})
	cerr, ok := errors.AsType[*connect.Error](err)
	testza.AssertTrue(t, ok, "a connect error: %v", err)
	if ok {
		testza.AssertEqual(t, connect.CodeInvalidArgument, cerr.Code())
	}
	_, err = p.c.plugin.InvokeCommand(ctx, &kladosv1.PluginInvokeCommandRequest{Context: "prod", PluginName: "p", CommandId: "c"})
	assertNotFound(t, err, "prod")
	_, err = p.c.plugin.InvokeCommand(ctx, &kladosv1.PluginInvokeCommandRequest{Context: p.second, PluginName: "p", CommandId: "c"})
	testza.AssertContains(t, err.Error(), `no runtime for plugin "p"`, "by id it reaches the plugin service")
}
