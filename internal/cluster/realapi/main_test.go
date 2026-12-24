//go:build realapi && linux

package realapi_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/testenv"
)

// shared is the API server of all tests but those that take one down.
var shared *realapi.Server

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	home, err := os.MkdirTemp("", "klados-realapi")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	testenv.Isolate(home)
	if shared, err = realapi.New(mustDir(home + "/server")); err != nil {
		panic(err)
	}
	if err := shared.Start(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer shared.Stop()
	return m.Run()
}

func mustDir(path string) string {
	if err := os.MkdirAll(path, 0o700); err != nil {
		panic(err)
	}
	return path
}

// app is klados with all of its services, on one context of a real API server.
type app struct {
	server.Deps
	t      *testing.T
	api    *realapi.Server
	hub    *server.Hub
	id     string
	kube   kubernetes.Interface // as the administrator, beside klados
	dyn    dynamic.Interface
	ctx    context.Context
	config *config.Config
}

// klados starts it as user of api.
func klados(t *testing.T, api *realapi.Server, user string) *app {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Setenv("KUBECONFIG", api.Kubeconfig())
	hub, cfg := server.NewHub(ctx), config.DefaultConfig()
	deps, err := server.Bootstrap(ctx, hub, cfg, sessiontest.New(t), server.Capabilities{Mode: "server", NoPlugins: true, NoOrphanScan: true})
	must(t, err)
	t.Cleanup(deps.Shutdown)
	a := &app{Deps: deps, t: t, api: api, hub: hub, ctx: ctx, config: cfg}
	for _, c := range deps.App.ClusterManager().ListContexts() {
		if c.Name == user {
			a.id = string(c.ID)
		}
	}
	a.kube, err = kubernetes.NewForConfig(api.Config(realapi.Admin))
	must(t, err)
	a.dyn, err = dynamic.NewForConfig(api.Config(realapi.Admin))
	must(t, err)
	must(t, deps.App.ClusterManager().Connect(ctx, a.id))
	must(t, deps.Cluster.Activate(a.id))
	return a
}

// connected is klados for the shared API server, once it knows its kinds.
func connected(t *testing.T, user string) *app {
	t.Helper()
	a := klados(t, shared, user)
	a.awaitDiscovery()
	return a
}

func (a *app) awaitDiscovery() {
	a.t.Helper()
	a.awaitKind(pods)
}

// awaitKind returns once klados knows gvr.
func (a *app) awaitKind(gvr string) {
	a.t.Helper()
	a.eventually(gvr+" to be discovered", func() bool {
		_, known := a.Realtime.Info.Namespaced(a.id, gvr)
		return known
	})
}

func (a *app) state() (cluster.ConnectionStatus, *cluster.Problem) {
	return a.App.ClusterManager().ConnectionState(a.id)
}

func (a *app) eventually(what string, cond func() bool) {
	a.t.Helper()
	testenv.Eventually(a.t, what, cond)
}

// namespace makes one of the test's own.
func (a *app) namespace() string {
	a.t.Helper()
	ns, err := a.kube.CoreV1().Namespaces().Create(a.ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "test-"}}, metav1.CreateOptions{})
	must(a.t, err)
	return ns.Name
}

// put creates the objects of a manifest as the administrator, beside klados.
func (a *app) put(gvr, namespace, manifest string) *unstructured.Unstructured {
	a.t.Helper()
	made, err := a.dyn.Resource(parse(a.t, gvr)).Namespace(namespace).Create(a.ctx, &unstructured.Unstructured{Object: object(a.t, manifest)}, metav1.CreateOptions{})
	must(a.t, err)
	return made
}

func (a *app) get(gvr, namespace, name string) *unstructured.Unstructured {
	a.t.Helper()
	u, err := a.dyn.Resource(parse(a.t, gvr)).Namespace(namespace).Get(a.ctx, name, metav1.GetOptions{})
	must(a.t, err)
	return u
}

// view opens a list as the frontends do.
func (a *app) view(q realtime.Query) realtime.View {
	a.t.Helper()
	q.Context = a.id
	v, release, err := a.Realtime.Backend(nil).Views.Acquire(a.ctx, q)
	must(a.t, err)
	a.t.Cleanup(release)
	return v
}

func rows(v realtime.View) map[string]*realtime.Record {
	out := map[string]*realtime.Record{}
	for _, r := range v.Window(realtime.WindowRequest{Limit: 1 << 20}).Records {
		out[r.Name] = r
	}
	return out
}

func parse(t *testing.T, gvr string) schema.GroupVersionResource {
	t.Helper()
	k, err := resource.ParseGVR(gvr)
	must(t, err)
	return k
}

func object(t *testing.T, manifest string) map[string]any {
	t.Helper()
	var obj map[string]any
	must(t, yaml.Unmarshal([]byte(strings.ReplaceAll(manifest, "\t", "  ")), &obj))
	return obj
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		testza.AssertNoError(t, err)
		t.FailNow()
	}
}

var deleteNow = metav1.DeleteOptions{GracePeriodSeconds: new(int64)}

var getOptions, listOptions, updateOptions, logOptions = metav1.GetOptions{}, metav1.ListOptions{}, metav1.UpdateOptions{}, &corev1.PodLogOptions{}
