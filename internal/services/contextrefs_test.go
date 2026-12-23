package services

import (
	"encoding/json"
	"os"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// twoProdApp is the app over two files that both define prod, a.yaml first;
// it returns both ids in that order.
func twoProdApp(t *testing.T) (*AppService, *ClusterService, string, string) {
	t.Helper()
	dir := t.TempDir()
	a := prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	writeStateFiles(t, `{"kubeconfigPaths":["`+a+`","`+b+`"]}`, `{}`)
	t.Setenv("KUBECONFIG", "")
	testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
	app, svc := startApp(t)
	return app, svc, idFrom(t, app.clusterMgr, "prod", a), idFrom(t, app.clusterMgr, "prod", b)
}

// Plugin cluster events carry the context's id and its kubeconfig name.
func TestClusterEventPayload_IDAndName(t *testing.T) {
	_, svc, first, second := twoProdApp(t)
	decode := func(b []byte) map[string]string {
		var m map[string]string
		testza.AssertNoError(t, json.Unmarshal(b, &m))
		return m
	}
	testza.AssertEqual(t, map[string]string{"context": second, "contextName": "prod"}, decode(svc.eventPayload(second, nil)))
	testza.AssertEqual(t, map[string]string{"context": first, "contextName": "prod", "namespace": "ns"}, decode(svc.eventPayload(first, map[string]string{"namespace": "ns"})))
}

// Per-context events the services publish go out under the id only.
func TestEmitContext_UnderID(t *testing.T) {
	app, _, first, second := twoProdApp(t)
	var mu sync.Mutex
	var got []string
	app.emit = func(name string, _ any) {
		mu.Lock()
		got = append(got, name)
		mu.Unlock()
	}
	app.emitContext(first, "drain:", ":updated", nil)
	app.emitContext(second, "drain:", ":updated", nil)
	testza.AssertEqual(t, []string{"drain:" + first + ":updated", "drain:" + second + ":updated"}, got)
}

// Handlers check references with ContextID: a context id, never a name;
// state calls also take a remembered id and a held name as they are.
func TestContextID_AndStateContextID(t *testing.T) {
	app, _, first, second := twoProdApp(t)
	for _, ref := range []string{first, second} {
		id, ok := app.ContextID(ref)
		testza.AssertTrue(t, ok, ref)
		testza.AssertEqual(t, ref, id, ref)
	}
	for _, ref := range []string{"prod", "nope"} {
		_, ok := app.ContextID(ref)
		testza.AssertFalse(t, ok, ref)
		_, ok = app.StateContextID(ref)
		testza.AssertFalse(t, ok, ref)
	}
}

// Errors a user reads name a context by its display name: two contexts of
// one name read apart.
func TestErrors_NameTheContextByItsDisplayName(t *testing.T) {
	app, _, first, second := twoProdApp(t)
	_, err := app.GetClusterHealth(app.ctx, first)
	testza.AssertEqual(t, `not connected to "prod · a.yaml"`, err.Error())
	metricsSvc := &MetricsService{appService: app, ctx: app.ctx}
	_, err = metricsSvc.GetResourceMetrics(t.Context(), second, "core.v1.pods", "ns", "p", 0)
	testza.AssertEqual(t, `no metrics source available for "prod · b.yaml"`, err.Error())
}
