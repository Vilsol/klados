package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	internalmetrics "github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

func usageOfPods(column string, namespaces ...string) realtime.OutsideQuery {
	return realtime.OutsideQuery{Context: "ctx", GVR: "core.v1.pods", Namespaces: namespaces, Column: column, Objects: 10}
}

var serverOnly = internalmetrics.MetricsCapability{HasMetricsServer: true}

// measured is a cluster with a metrics-server, whose requests a test can hold.
func measured(t *testing.T, pods int) (*synthetic.Cluster, *rest.Config, func(func(*http.Request))) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: pods, synthetic.GVRNodes: 2}, Namespaces: 2, Metrics: true})
	var hold atomic.Pointer[func(*http.Request)]
	api := c.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fn := hold.Load(); fn != nil {
			(*fn)(r)
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return c, &rest.Config{Host: srv.URL}, func(fn func(*http.Request)) { hold.Store(&fn) }
}

func TestUsage_OneQuestionForAllWhoAsk(t *testing.T) {
	c, api, _ := measured(t, 300)
	name, ns := c.Name(synthetic.GVRPods, 7), c.Namespace(synthetic.GVRPods, 7)
	c.Uses(name, 1.2344, 300.4*(1<<20))
	f := newMetricsFixture(t, serverOnly, api)
	usage := f.Usage()
	testza.AssertTrue(t, usage.Has("core.v1.pods", internalmetrics.CPUColumn))
	testza.AssertFalse(t, usage.Has("apps.v1.deployments", internalmetrics.CPUColumn))
	testza.AssertFalse(t, usage.Has("core.v1.pods", "Age"))

	var wg sync.WaitGroup
	readings := make([]*realtime.Reading, 6)
	for i := range readings {
		wg.Go(func() {
			r, again, err := usage.Read(t.Context(), usageOfPods([]string{internalmetrics.CPUColumn, internalmetrics.MemoryColumn}[i%2]))
			testza.AssertNoError(t, err)
			testza.AssertTrue(t, again > 0 && again <= usageEvery)
			readings[i] = r
		})
	}
	wg.Wait()
	testza.AssertEqual(t, int64(1), c.Measured())
	for _, r := range readings {
		testza.AssertTrue(t, r == readings[0])
	}
	testza.AssertLen(t, readings[0].Columns[internalmetrics.CPUColumn], 300)
	v, ok := readings[0].Value(internalmetrics.CPUColumn, ns, name)
	testza.AssertTrue(t, ok && v == 1.235, "to the thousandth: %v", v)
	v, _ = readings[0].Value(internalmetrics.MemoryColumn, ns, name)
	testza.AssertEqual(t, 300.0*(1<<20), v)

	// The rows on screen have theirs from the same answer.
	of, err := f.GetRowMetrics(t.Context(), "ctx", "core.v1.pods", []types.NamespacedName{{Namespace: ns, Name: name}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1.235, of[ns+"/"+name][0].Series[0].Points[0].Value)
	testza.AssertEqual(t, int64(1), c.Measured())

	// Of namespaces that somebody chose, one question for each.
	f.forgetUsage(usageKey{context: "ctx", gvr: "core.v1.pods"}, f.used[usageKey{context: "ctx", gvr: "core.v1.pods"}])
	r, _, err := usage.Read(t.Context(), usageOfPods(internalmetrics.CPUColumn, "ns-000", "ns-001"))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, r.Columns[internalmetrics.CPUColumn], 300)
	testza.AssertEqual(t, int64(3), c.Measured())
	r, _, err = usage.Read(t.Context(), realtime.OutsideQuery{Context: "ctx", GVR: "core.v1.nodes", Column: internalmetrics.CPUColumn, Objects: 2})
	testza.AssertNoError(t, err)
	testza.AssertLen(t, r.Columns[internalmetrics.CPUColumn], 2)
}

// A question ends with the last who waits for it, and the next one asks anew.
func TestUsage_EndsWithTheLast(t *testing.T) {
	c, api, hold := measured(t, 3)
	begun, ended := make(chan struct{}, 4), make(chan struct{}, 4)
	hold(func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pods") {
			begun <- struct{}{}
			<-r.Context().Done()
			ended <- struct{}{}
		}
	})
	f := newMetricsFixture(t, serverOnly, api)
	first, endFirst := context.WithCancel(t.Context())
	second, endSecond := context.WithCancel(t.Context())
	done := make(chan error, 2)
	for _, ctx := range []context.Context{first, second} {
		go func() {
			_, _, err := f.Usage().Read(ctx, usageOfPods(internalmetrics.CPUColumn))
			done <- err
		}()
	}
	<-begun
	testenv.Eventually(t, "both wait", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		r := f.used[usageKey{context: "ctx", gvr: "core.v1.pods"}]
		return r != nil && r.waiting == 2
	})
	endFirst()
	testza.AssertErrorIs(t, <-done, context.Canceled)
	testza.AssertLen(t, ended, 0)
	endSecond()
	testza.AssertErrorIs(t, <-done, context.Canceled)
	<-ended
	hold(func(*http.Request) {})
	r, _, err := f.Usage().Read(t.Context(), usageOfPods(internalmetrics.CPUColumn))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, r.Columns[internalmetrics.CPUColumn], 3)
	testza.AssertEqual(t, int64(2), c.Measured(), "the one that was given up, and this")
}

func TestUsage_Refused(t *testing.T) {
	c, api, _ := measured(t, 3)
	q := usageOfPods(internalmetrics.CPUColumn)
	q.Objects = internalmetrics.MostUsed + 1
	_, again, err := newMetricsFixture(t, serverOnly, api).Usage().Read(t.Context(), q)
	testza.AssertContains(t, fmt.Sprint(err), "Select fewer namespaces")
	testza.AssertEqual(t, usageRarest, again)
	testza.AssertEqual(t, int64(0), c.Measured())
	_, _, err = newMetricsFixture(t, internalmetrics.MetricsCapability{}, api).Usage().Read(t.Context(), usageOfPods(internalmetrics.CPUColumn))
	testza.AssertContains(t, fmt.Sprint(err), "no metrics source")
}

func TestUsage_Prometheus(t *testing.T) {
	answers := func(q string) string {
		switch {
		case strings.Contains(q, "node_cpu"):
			return `{"metric":{"instance":"10.0.0.2:9100"},"value":[1700000000,"3.5"]}`
		case strings.Contains(q, "container_cpu"):
			return `{"metric":{"namespace":"shop","pod":"web-0"},"value":[1700000000,"0.2514"]},{"metric":{"namespace":"shop","pod":"web-1"},"value":[1700000000,"NaN"]}`
		}
		return ""
	}
	prom := newFakeProm(t, answers)
	f := newMetricsFixture(t, promCap(prom.URL, false), nil, node("n1", "10.0.0.1"), node("n2", "10.0.0.2"))
	r, again, err := f.Usage().Read(t.Context(), usageOfPods(internalmetrics.CPUColumn, "shop", "a.b"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, again > 0)
	testza.AssertEqual(t, map[realtime.ObjectName]float64{{Namespace: "shop", Name: "web-0"}: 0.251}, r.Columns[internalmetrics.CPUColumn])
	testza.AssertTrue(t, prom.seen(`namespace=~"shop|a\\.b"`))
	testza.AssertFalse(t, prom.seen("memory"), "only what the list is sorted by")

	nodes := realtime.OutsideQuery{Context: "ctx", GVR: "core.v1.nodes", Column: internalmetrics.CPUColumn, Objects: 2}
	r, _, err = f.Usage().Read(t.Context(), nodes)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[realtime.ObjectName]float64{{Name: "n2"}: 3.5}, r.Columns[internalmetrics.CPUColumn])
	testza.AssertEqual(t, "n2", f.hosts["ctx"].nodes["10.0.0.2"])

	// It knows no memory, which metrics-server does.
	c, api, _ := measured(t, 3)
	both := newMetricsFixture(t, promCap(prom.URL, true), api)
	r, _, err = both.Usage().Read(t.Context(), usageOfPods(internalmetrics.MemoryColumn))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, r.Columns[internalmetrics.MemoryColumn], 3)
	testza.AssertEqual(t, int64(1), c.Measured())
}

// The nodes are read once for their addresses, not with every answer.
func TestNodesByHost_AreKept(t *testing.T) {
	f := newMetricsFixture(t, internalmetrics.MetricsCapability{}, nil, node("n1", "10.0.0.1"))
	of := func(instance string) map[string]string {
		found := []internalmetrics.MetricResult{{Series: []internalmetrics.TimeSeries{{Labels: map[string]string{"instance": instance}}}}}
		hosts, err := f.nodesByHost(t.Context(), "ctx", f.conn, found, maxListed)
		testza.AssertNoError(t, err)
		return hosts
	}
	testza.AssertEqual(t, "n1", of("10.0.0.1:9100")["10.0.0.1"])
	testza.AssertNoError(t, f.conn.Clientset.CoreV1().Nodes().Delete(t.Context(), "n1", metav1.DeleteOptions{}))
	_, err := f.conn.Clientset.CoreV1().Nodes().Create(t.Context(), node("n2", "10.0.0.2"), metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "n1", of("10.0.0.1:9100")["10.0.0.1"])
	testza.AssertEqual(t, "", of("10.0.0.2:9100")["10.0.0.2"], "a new one, but it was only read now")
	f.hosts["ctx"].at = time.Now().Add(-time.Minute)
	testza.AssertEqual(t, "n2", of("10.0.0.2:9100")["10.0.0.2"])
}
