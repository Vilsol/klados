package services

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	internalmetrics "github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/session"
)

// fakeProm answers every query with what series returns for it, and counts
// the connections made to it.
type fakeProm struct {
	*httptest.Server
	mu      sync.Mutex
	series  func(query string) string
	queries []string
	opened  int
	closed  chan struct{}
}

func newFakeProm(t *testing.T, series func(query string) string) *fakeProm {
	p := &fakeProm{series: series, closed: make(chan struct{}, 64)}
	p.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/query") {
			return
		}
		q := r.URL.Query().Get("query")
		p.mu.Lock()
		p.queries = append(p.queries, q)
		p.mu.Unlock()
		kind := "matrix"
		if r.URL.Path == "/api/v1/query" {
			kind = "vector"
		}
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":%q,"result":[%s]}}`, kind, p.series(q))
	}))
	p.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			p.mu.Lock()
			p.opened++
			p.mu.Unlock()
		case http.StateClosed:
			p.closed <- struct{}{}
		}
	}
	p.Start()
	t.Cleanup(p.Close)
	return p
}

func (p *fakeProm) seen(part string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, q := range p.queries {
		if strings.Contains(q, part) {
			return true
		}
	}
	return false
}

func noSeries(string) string { return "" }

func matrix(labels string, value string) string {
	return fmt.Sprintf(`{"metric":{%s},"values":[[1700000000,"0.1"],[1700000015,%q]]}`, labels, value)
}

// fakeMetricsAPI is a cluster whose metrics API knows the pods, each using
// 250m and 64Mi, and one node.
func fakeMetricsAPI(t *testing.T, pods ...string) *rest.Config {
	const usage = `"usage":{"cpu":"250m","memory":"64Mi"}`
	item := func(ref string) string {
		ns, name, _ := strings.Cut(ref, "/")
		return fmt.Sprintf(`{"metadata":{"namespace":%q,"name":%q},"timestamp":"2026-01-01T00:00:00Z","containers":[{"name":"app",%s}]}`, ns, name, usage)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/apis/metrics.k8s.io/v1beta1")
		if path == "/nodes" {
			fmt.Fprintf(w, `{"kind":"NodeMetricsList","apiVersion":"metrics.k8s.io/v1beta1","items":[{"metadata":{"name":"n1"},%s}]}`, usage)
			return
		}
		ns := ""
		if rest, ok := strings.CutPrefix(path, "/namespaces/"); ok {
			ns, path, _ = strings.Cut(rest, "/")
			path = "/" + path
		}
		var items []string
		for _, ref := range pods {
			if ns != "" && !strings.HasPrefix(ref, ns+"/") {
				continue
			}
			if path == "/pods/"+strings.TrimPrefix(ref, ns+"/") {
				fmt.Fprint(w, strings.Replace(item(ref), "{", `{"kind":"PodMetrics","apiVersion":"metrics.k8s.io/v1beta1",`, 1))
				return
			}
			items = append(items, item(ref))
		}
		if path != "/pods" {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"not found"}`)
			return
		}
		fmt.Fprintf(w, `{"kind":"PodMetricsList","apiVersion":"metrics.k8s.io/v1beta1","items":[%s]}`, strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	return &rest.Config{Host: srv.URL}
}

// metricsFixture is a MetricsService with one connected context, "ctx".
type metricsFixture struct {
	*MetricsService
	conn   *cluster.Connection
	events chan string
	cfg    *ConfigService
}

func newMetricsFixture(t *testing.T, cap internalmetrics.MetricsCapability, metricsAPI *rest.Config, objects ...runtime.Object) *metricsFixture {
	f := &metricsFixture{events: make(chan string, 64)}
	var onConfig func([]byte)
	emit := func(topic string, _ any) {
		if topic == "config:updated" && onConfig != nil {
			onConfig(nil)
		}
		f.events <- topic
	}
	on := func(topic string, fn func([]byte)) func() {
		testza.AssertEqual(t, "config:updated", topic)
		onConfig = fn
		return func() {}
	}
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	app := NewAppService(cfg, &session.Session{}, context.Background(), emit, on)
	app.clusterMgr = cluster.NewManager(emit, cfg, context.Background())
	clientset := fake.NewClientset(objects...)
	f.conn = cluster.NewTestConnection(nil, clientset.Discovery())
	f.conn.Clientset, f.conn.MetricsCapability, f.conn.Config = clientset, cap, metricsAPI
	app.clusterMgr.SetConnectionForTest("ctx", f.conn)

	f.cfg = NewConfigService(context.Background(), cfg)
	f.cfg.SetAppService(app)
	testza.AssertNoError(t, f.cfg.Startup(context.Background()))
	f.MetricsService = NewMetricsService(app)
	testza.AssertNoError(t, f.Startup(context.Background()))
	t.Cleanup(func() { _ = f.Shutdown(); f.conn.CloseForTest() })
	return f
}

func promCap(url string, metricsServer bool) internalmetrics.MetricsCapability {
	return internalmetrics.MetricsCapability{HasPrometheus: true, PrometheusURL: url, HasMetricsServer: metricsServer}
}

func seriesValues(resp *internalmetrics.MetricsResponse, metric, label string) map[string]float64 {
	out := map[string]float64{}
	for _, m := range resp.Metrics {
		if m.Name == metric {
			for _, s := range m.Series {
				out[s.Labels[label]] = s.Points[len(s.Points)-1].Value
			}
		}
	}
	return out
}

// An idle container with a CPU limit divides 0 by 0.
func TestGetResourceMetrics_NaNIsAGap(t *testing.T) {
	prom := newFakeProm(t, func(q string) string {
		if strings.Contains(q, "cfs") {
			return matrix(`"container":"app"`, "NaN")
		}
		return matrix(`"container":"app"`, "0.2")
	})
	f := newMetricsFixture(t, promCap(prom.URL, false), nil)
	resp, err := f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "web-0", 15)
	testza.AssertNoError(t, err)
	_, err = json.Marshal(resp)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "prometheus", resp.Source)
	testza.AssertEqual(t, map[string]float64{"app": 0.2}, seriesValues(resp, "CPU Usage", "container"))
}

func TestEmptyPrometheusFallsBackToTheMetricsAPI(t *testing.T) {
	prom := newFakeProm(t, noSeries)
	api := fakeMetricsAPI(t, "shop/web-0", "shop/api-7d9f8c6b5-x2x4z", "shop/api-gateway-b5c6d", "blog/web-0")
	f := newMetricsFixture(t, promCap(prom.URL, true), api)

	pod, err := f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "web-0", 15)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "metrics-server", pod.Source)
	testza.AssertEqual(t, map[string]float64{"app": 0.25}, seriesValues(pod, "CPU Usage", "container"))

	deployment, err := f.GetResourceMetrics(t.Context(), "ctx", "apps.v1.deployments", "shop", "api", 15)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]float64{"api-7d9f8c6b5-x2x4z": 0.25}, seriesValues(deployment, "CPU Usage", "pod"))

	namespace, err := f.GetNamespaceMetrics("ctx", "shop", 15)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]float64{"shop": 0.75}, seriesValues(namespace, "CPU Usage", "namespace"))

	list, err := f.GetListMetrics("ctx", "core.v1.pods", "blog")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.25, list["web-0"][0].Series[0].Points[0].Value)

	nodes, err := f.GetListMetrics("ctx", "core.v1.nodes", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.25, nodes["n1"][0].Series[0].Points[0].Value)
}

// Neither source has samples of a pod that has ended: no error, no samples.
func TestNoSamplesAnywhereIsNoError(t *testing.T) {
	prom := newFakeProm(t, noSeries)
	for _, metricsServer := range []bool{true, false} {
		f := newMetricsFixture(t, promCap(prom.URL, metricsServer), fakeMetricsAPI(t))
		resp, err := f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "gone", 15)
		testza.AssertNoError(t, err)
		testza.AssertFalse(t, resp.HasData())
		resp, err = f.GetNamespaceMetrics("ctx", "shop", 15)
		testza.AssertNoError(t, err)
		testza.AssertNotNil(t, resp)
	}
}

func TestGetListMetrics_AllNamespaces(t *testing.T) {
	series := matrix(`"namespace":"shop","pod":"web-0"`, "0.2") + "," + matrix(`"namespace":"blog","pod":"web-0"`, "0.7")
	prom := newFakeProm(t, func(q string) string {
		if strings.HasPrefix(q, "count(") {
			return `{"metric":{},"value":[1700000000,"2"]}`
		}
		return series
	})
	f := newMetricsFixture(t, promCap(prom.URL, false), nil)
	list, err := f.GetListMetrics("ctx", "core.v1.pods", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.2, list["shop/web-0"][0].Series[0].Points[1].Value)
	testza.AssertEqual(t, 0.7, list["blog/web-0"][0].Series[0].Points[1].Value)

	viaAPI := newMetricsFixture(t, internalmetrics.MetricsCapability{HasMetricsServer: true}, fakeMetricsAPI(t, "shop/web-0", "blog/web-0"))
	list, err = viaAPI.GetListMetrics("ctx", "core.v1.pods", "")
	testza.AssertNoError(t, err)
	testza.AssertLen(t, list, 2)
	testza.AssertNotNil(t, list["blog/web-0"])
}

func TestGetListMetrics_TooManyPodsAreNotFetched(t *testing.T) {
	prom := newFakeProm(t, func(q string) string { return `{"metric":{},"value":[1700000000,"201"]}` })
	f := newMetricsFixture(t, promCap(prom.URL, true), fakeMetricsAPI(t, "shop/web-0"))
	_, err := f.GetListMetrics("ctx", "core.v1.pods", "")
	testza.AssertErrorIs(t, err, internalmetrics.ErrTooManyResources)
	testza.AssertFalse(t, prom.seen("rate("))
}

func TestGetRowMetrics(t *testing.T) {
	rows := []types.NamespacedName{{Namespace: "shop", Name: "web-0"}, {Namespace: "blog", Name: "web.1"}}
	series := matrix(`"namespace":"shop","pod":"web-0"`, "0.2") + "," + matrix(`"namespace":"blog","pod":"web.1"`, "0.7")
	prom := newFakeProm(t, func(q string) string { return series })
	f := newMetricsFixture(t, promCap(prom.URL, false), nil)
	of, err := f.GetRowMetrics(t.Context(), "ctx", "core.v1.pods", rows)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.7, of["blog/web.1"][0].Series[0].Points[1].Value)
	testza.AssertTrue(t, prom.seen(`namespace=~"shop|blog", pod=~"web-0|web\\.1"`))
	testza.AssertFalse(t, prom.seen("count("))

	// metrics-server has them all: those of the one namespace, or of the cluster.
	api := newMetricsFixture(t, internalmetrics.MetricsCapability{HasMetricsServer: true}, fakeMetricsAPI(t, "shop/web-0", "shop/web-1", "blog/web-0"))
	for want, rows := range map[string][]types.NamespacedName{"shop/web-0 shop/web-1": rows[:1], "blog/web-0 shop/web-0 shop/web-1": rows} {
		of, err := api.GetRowMetrics(t.Context(), "ctx", "core.v1.pods", rows)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, strings.Join(slices.Sorted(maps.Keys(of)), " "))
	}
	nodes, err := api.GetRowMetrics(t.Context(), "ctx", "core.v1.nodes", []types.NamespacedName{{Name: "n1"}})
	testza.AssertNoError(t, err)
	testza.AssertLen(t, nodes, 1)
}

func node(name, ip string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status:     corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: ip}, {Type: corev1.NodeHostName, Address: name}}},
	}
}

func TestNodeMetrics_ByAddress(t *testing.T) {
	prom := newFakeProm(t, func(q string) string {
		return matrix(`"instance":"10.0.0.1:9100"`, "0.5") + "," + matrix(`"instance":"10.0.0.99:9100"`, "9")
	})
	f := newMetricsFixture(t, promCap(prom.URL, false), nil, node("n1", "10.0.0.1"), node("n2", "10.0.0.2"))
	list, err := f.GetListMetrics("ctx", "core.v1.nodes", "")
	testza.AssertNoError(t, err)
	testza.AssertLen(t, list, 1)
	testza.AssertEqual(t, 0.5, list["n1"][0].Series[0].Points[1].Value)

	_, err = f.GetResourceMetrics(t.Context(), "ctx", "core.v1.nodes", "", "n1", 15)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, prom.seen(`instance=~"(n1|10\\.0\\.0\\.1|n1)(:[0-9]+)?"`))
}

func TestDeploymentMetrics_AskForItsReplicaSets(t *testing.T) {
	labels := map[string]string{"app": "api"}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api", UID: "u1"},
		Spec:       appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: labels}},
	}
	replicaSet := func(name string, owner types.UID) *appsv1.ReplicaSet {
		return &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: name, Labels: labels,
			OwnerReferences: []metav1.OwnerReference{{UID: owner, Controller: new(true)}},
		}}
	}
	prom := newFakeProm(t, noSeries)
	f := newMetricsFixture(t, promCap(prom.URL, false), nil, deployment,
		replicaSet("api-7d9f8c6b5", "u1"), replicaSet("api-5c7b9d8f4", "u1"), replicaSet("api-other", "u2"))
	_, err := f.GetResourceMetrics(t.Context(), "ctx", "apps.v1.deployments", "shop", "api", 15)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, prom.seen(`api-5c7b9d8f4-`))
	testza.AssertTrue(t, prom.seen(`api-7d9f8c6b5-`))
	testza.AssertFalse(t, prom.seen(`api-other-`))
}

func TestOnePrometheusProviderPerConnection(t *testing.T) {
	prom := newFakeProm(t, noSeries)
	f := newMetricsFixture(t, promCap(prom.URL, false), nil)
	for range 3 {
		_, err := f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "web-0", 15)
		testza.AssertNoError(t, err)
	}
	prom.mu.Lock()
	testza.AssertEqual(t, 1, prom.opened)
	prom.mu.Unlock()
	first, err := f.getPrometheusProvider("ctx")
	testza.AssertNoError(t, err)

	// Another URL is another provider, and the connections to the old end.
	other := newFakeProm(t, noSeries)
	f.appService.clusterMgr.SetMetricsCapability("ctx", promCap(other.URL, false))
	second, err := f.getPrometheusProvider("ctx")
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, first == second)
	<-prom.closed

	_, err = f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "web-0", 15)
	testza.AssertNoError(t, err)
	f.conn.CloseForTest()
	<-other.closed
	f.mu.Lock()
	defer f.mu.Unlock()
	testza.AssertLen(t, f.providers, 0)
}

// waitFor returns after the next event of the topic.
func (f *metricsFixture) waitFor(topic string) {
	for e := range f.events {
		if e == topic {
			return
		}
	}
}

func (f *metricsFixture) saveURL(t *testing.T, url string) {
	t.Helper()
	patch := config.ClusterSettingsPatch{PrometheusURL: config.Optional[string]{Set: true, Value: &url}}
	// The manager of the test lists no context, so write past writeState.
	testza.AssertNoError(t, f.cfg.config.UpdateClusterSettings("ctx", patch))
}

// Who asked is gone: a Prometheus that takes its time is not waited for.
func TestGetResourceMetrics_EndsWithItsContext(t *testing.T) {
	asked := make(chan struct{}, 16)
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	f := newMetricsFixture(t, promCap(slow.URL, false), &rest.Config{Host: "http://127.0.0.1:1"})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := f.GetResourceMetrics(ctx, "ctx", "core.v1.pods", "shop", "web-0", 15)
		done <- err
	}()
	<-asked
	cancel()
	testza.AssertErrorIs(t, <-done, context.Canceled)
}

func TestPrometheusURL_AppliedWhenSaved(t *testing.T) {
	first, second := newFakeProm(t, noSeries), newFakeProm(t, noSeries)
	f := newMetricsFixture(t, internalmetrics.MetricsCapability{}, &rest.Config{Host: "http://127.0.0.1:1"})
	testza.AssertFalse(t, f.GetCapabilities("ctx").HasPrometheus)

	f.saveURL(t, first.URL)
	f.waitFor("metrics:ctx:capabilities")
	testza.AssertEqual(t, first.URL, f.GetCapabilities("ctx").PrometheusURL)

	f.saveURL(t, second.URL)
	f.waitFor("metrics:ctx:capabilities")
	testza.AssertEqual(t, second.URL, f.GetCapabilities("ctx").PrometheusURL)
	_, err := f.GetResourceMetrics(t.Context(), "ctx", "core.v1.pods", "shop", "web-0", 15)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, second.seen("container_memory_working_set_bytes"))

	f.saveURL(t, "")
	f.waitFor("metrics:ctx:capabilities")
	testza.AssertFalse(t, f.GetCapabilities("ctx").HasPrometheus)
}

// A slow detection for an earlier URL does not undo a later one.
func TestPrometheusURL_LatestWins(t *testing.T) {
	probed := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(probed)
		<-r.Context().Done()
	}))
	defer slow.Close()
	prom := newFakeProm(t, noSeries)
	f := newMetricsFixture(t, internalmetrics.MetricsCapability{}, &rest.Config{Host: "http://127.0.0.1:1"})
	f.saveURL(t, slow.URL)
	<-probed
	f.saveURL(t, prom.URL)
	f.waitFor("metrics:ctx:capabilities")
	testza.AssertEqual(t, prom.URL, f.GetCapabilities("ctx").PrometheusURL)
}

// The URL has an older place in the config, which SetPrometheusEndpoint
// writes and the settings page's field wins over.
func TestPrometheusURL_TwoPlaces(t *testing.T) {
	work := writeFile(t, t.TempDir(), "work.yaml", multiContextKubeconfig("https://work.invalid:6443", "prod"))
	t.Setenv("KUBECONFIG", work)
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	app, _ := startApp(t)
	settings := NewConfigService(app.ctx, app.config)
	settings.SetAppService(app)
	svc := &MetricsService{appService: app, ctx: app.ctx}
	id := idFrom(t, app.clusterMgr, "prod", work)
	save := func(url string) {
		testza.AssertNoError(t, settings.UpdateClusterSettings(id, config.ClusterSettingsPatch{PrometheusURL: config.Optional[string]{Set: true, Value: &url}}))
	}

	_ = svc.SetPrometheusEndpoint(id, "http://older")
	testza.AssertEqual(t, "http://older", svc.configuredURL(id))
	save("http://page")
	testza.AssertEqual(t, "http://page", svc.configuredURL(id))
	_ = svc.SetPrometheusEndpoint(id, "http://rpc")
	testza.AssertEqual(t, "http://rpc", svc.configuredURL(id))
	save("")
	testza.AssertEqual(t, "", svc.configuredURL(id))
}
