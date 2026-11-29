package plugin_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

type fakeRuntime struct {
	result []byte
	err    error
	calls  atomic.Int64
	active bool
}

func (f *fakeRuntime) Enrich(context.Context, string, string, []byte) ([]byte, error) {
	f.calls.Add(1)
	return f.result, f.err
}

func (f *fakeRuntime) State() (bool, string) { return f.active, "" }

func newEnricher(rt plugin.EnrichRuntime) *plugin.PluginEnricher {
	return &plugin.PluginEnricher{Runtime: rt, GVR: "core.v1.pods", PluginName: "cert-manager"}
}

func pod() *unstructured.Unstructured {
	return realtimetest.Obj("u1", "default", "web-1", "7", 1)
}

func TestPluginEnricherWritesItsNamespace(t *testing.T) {
	rt := &fakeRuntime{result: []byte(`{"expiresIn":3,"kind":"ignored"}`), active: true}
	obj := pod()
	testza.AssertNoError(t, newEnricher(rt).Enrich("", obj))
	testza.AssertEqual(t, "Pod", obj.Object["kind"])
	testza.AssertEqual(t, map[string]any{"certManager": map[string]any{"expiresIn": int64(3), "kind": "ignored"}}, obj.Object["plugins"])
}

func TestPluginEnricherCachesByResourceVersion(t *testing.T) {
	rt := &fakeRuntime{result: []byte(`{"a":1}`), active: true}
	e := newEnricher(rt)
	for range 3 {
		testza.AssertNoError(t, e.Enrich("", pod()))
	}
	testza.AssertEqual(t, int64(1), rt.calls.Load())
	changed := pod()
	changed.SetResourceVersion("8")
	testza.AssertNoError(t, e.Enrich("", changed))
	testza.AssertEqual(t, int64(2), rt.calls.Load())
}

func TestPluginEnricherFailureLeavesObjectAlone(t *testing.T) {
	for _, rt := range []*fakeRuntime{
		{err: errors.New("wasm trap"), active: true},
		{result: nil, active: true},
		{result: []byte(`{"a":1}`), active: false},
	} {
		obj := pod()
		testza.AssertNoError(t, newEnricher(rt).Enrich("", obj))
		testza.AssertNil(t, obj.Object["plugins"])
	}
}

// fakeK8s is an in-memory K8sAPI.
type fakeK8s struct {
	mu   sync.Mutex
	objs map[string]map[string]any
	gets atomic.Int64
}

func (f *fakeK8s) put(gvr string, obj map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objs == nil {
		f.objs = map[string]map[string]any{}
	}
	u := unstructured.Unstructured{Object: obj}
	f.objs[gvr+"/"+u.GetNamespace()+"/"+u.GetName()] = obj
}

func (f *fakeK8s) ListRaw(_ context.Context, _, gvr, _ string) ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for k, o := range f.objs {
		if len(k) > len(gvr) && k[:len(gvr)+1] == gvr+"/" {
			out = append(out, maps.Clone(o))
		}
	}
	return out, nil
}

func (f *fakeK8s) GetRaw(_ context.Context, _, gvr, ns, name string) (map[string]any, error) {
	f.gets.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objs[gvr+"/"+ns+"/"+name]
	if !ok {
		return nil, fmt.Errorf("%s %s/%s not found", gvr, ns, name)
	}
	return maps.Clone(o), nil
}

func (f *fakeK8s) Create(context.Context, string, string, string, map[string]any) (map[string]any, error) {
	return nil, errors.New("not supported")
}

func (f *fakeK8s) Update(context.Context, string, string, string, map[string]any) (map[string]any, error) {
	return nil, errors.New("not supported")
}

func (f *fakeK8s) Delete(context.Context, string, string, string, string) error {
	return errors.New("not supported")
}

type fakeConnections struct{ conn *cluster.Connection }

func (f fakeConnections) GetConnection(string) (*cluster.Connection, error) { return f.conn, nil }

// Audit C4, scenario B: a looping enricher froze the whole process. On the
// old path the list now waits for one deadline, the plugin degrades, and the
// rest of the list is served without it.
func TestOldPathLoopingEnricherIsBounded(t *testing.T) {
	scheme := runtime.NewScheme()
	podGVR := schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	var objs []runtime.Object
	for i := range 50 {
		objs = append(objs, realtimetest.Obj(uid(i), "default", name(i), "1", int64(i)))
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{podGVR: "PodList"}, objs...)
	enrichers := resource.NewEnricherRegistry()
	engine := resource.NewResourceEngine(fakeConnections{conn: &cluster.Connection{Dynamic: dyn}}, enrichers)
	rt := newGuest(t, "loop", perms(map[string][]string{"core.v1.pods": {"get"}}, nil), plugin.HostAPIDeps{}, plugin.Limits{CallTimeout: 100 * time.Millisecond}, nil)
	enrichers.Register("core.v1.pods", &plugin.PluginEnricher{Runtime: rt, GVR: "core.v1.pods", PluginName: rt.Name(), Ctx: t.Context()})

	start := time.Now()
	items, _, err := engine.List(t.Context(), "kind-a", "core.v1.pods", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 50, len(items))
	testza.AssertTrue(t, time.Since(start) < 3*time.Second, time.Since(start))
	active, _ := rt.State()
	testza.AssertFalse(t, active)

	start = time.Now()
	_, _, err = engine.List(t.Context(), "kind-a", "core.v1.pods", "")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, time.Since(start) < 500*time.Millisecond, time.Since(start))
}

// Audit C4, scenario A: on the old path an enricher calling k8s.get on the
// kind it enriches went ResourceEngine.Get -> enrich -> the same plugin and
// deadlocked. The host API now reads without enriching.
func TestOldPathReentrantGetDoesNotDeadlock(t *testing.T) {
	scheme := runtime.NewScheme()
	podGVR := schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{podGVR: "PodList"}, pod())
	enrichers := resource.NewEnricherRegistry()
	engine := resource.NewResourceEngine(fakeConnections{conn: &cluster.Connection{Dynamic: dyn}}, enrichers)

	ps := perms(map[string][]string{"core.v1.pods": {"get"}}, nil)
	rt := newGuest(t, "reenter", ps, plugin.HostAPIDeps{K8s: engine}, plugin.Limits{}, nil)
	enrichers.Register("core.v1.pods", &plugin.PluginEnricher{Runtime: rt, GVR: "core.v1.pods", PluginName: rt.Name(), Ctx: t.Context()})

	done := make(chan map[string]any, 1)
	go func() {
		obj, err := engine.Get(t.Context(), "kind-a", "core.v1.pods", "default", "web-1")
		testza.AssertNoError(t, err)
		done <- obj
	}()
	select {
	case obj := <-done:
		testza.AssertEqual(t, map[string]any{"guestReenter": map[string]any{"got": "web-1"}}, obj["plugins"])
	case <-time.After(10 * time.Second):
		t.Fatal("engine.Get with a re-entrant plugin did not return")
	}
	active, _ := rt.State()
	testza.AssertTrue(t, active)
}
