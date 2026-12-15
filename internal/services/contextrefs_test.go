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
	testza.AssertEqual(t, map[string]string{"context": first, "contextName": "prod", "namespace": "ns"}, decode(svc.eventPayload("prod", map[string]string{"namespace": "ns"})))
}

// Per-context events the services publish go out under the id and, for the
// context a name resolves to, under the name too.
func TestEmitContext_UnderIDAndKey(t *testing.T) {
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
	testza.AssertEqual(t, []string{"drain:" + first + ":updated", "drain:prod:updated", "drain:" + second + ":updated"}, got)
}

// Handlers resolve references with ContextID; state calls also take a
// remembered id and a held name as they are.
func TestContextID_AndStateContextID(t *testing.T) {
	app, _, first, second := twoProdApp(t)
	for ref, want := range map[string]string{"prod": first, first: first, second: second} {
		id, ok := app.ContextID(ref)
		testza.AssertTrue(t, ok, ref)
		testza.AssertEqual(t, want, id, ref)
	}
	_, ok := app.ContextID("nope")
	testza.AssertFalse(t, ok)
	_, ok = app.StateContextID("nope")
	testza.AssertFalse(t, ok)
}
