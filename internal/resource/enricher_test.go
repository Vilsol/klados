package resource_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/Vilsol/klados/internal/resource"
)

type trackingEnricher struct {
	key   string
	value string
	order *[]string
}

func (e *trackingEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	if e.order != nil {
		*e.order = append(*e.order, e.key)
	}
	obj.Object[e.key] = e.value
	return nil
}

func TestEnricherRegistry_Chaining_OrderPreserved(t *testing.T) {
	reg := resource.NewEnricherRegistry()

	var order []string
	reg.Register("apps.v1.deployments", &trackingEnricher{key: "first", value: "1", order: &order})
	reg.Register("apps.v1.deployments", &trackingEnricher{key: "second", value: "2", order: &order})

	obj := &unstructured.Unstructured{Object: map[string]any{"kind": "Deployment"}}
	for _, e := range reg.GetAll("apps.v1.deployments") {
		testza.AssertNil(t, e.Enrich("", obj))
	}

	testza.AssertEqual(t, "1", obj.Object["first"])
	testza.AssertEqual(t, "2", obj.Object["second"])
	testza.AssertEqual(t, []string{"first", "second"}, order)
}

type readingEnricher struct{}

func (e *readingEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	if obj.Object["base"] == "set" {
		obj.Object["derived"] = "yes"
	}
	return nil
}

func TestEnricherRegistry_SecondEnricherSeesFirstOutput(t *testing.T) {
	reg := resource.NewEnricherRegistry()
	reg.Register("core.v1.pods", &trackingEnricher{key: "base", value: "set"})
	reg.Register("core.v1.pods", &readingEnricher{})

	obj := &unstructured.Unstructured{Object: map[string]any{}}
	for _, e := range reg.GetAll("core.v1.pods") {
		testza.AssertNil(t, e.Enrich("", obj))
	}

	testza.AssertEqual(t, "set", obj.Object["base"])
	testza.AssertEqual(t, "yes", obj.Object["derived"])
}

func TestEnricherRegistry_DifferentGVRsAreIndependent(t *testing.T) {
	reg := resource.NewEnricherRegistry()
	reg.Register("apps.v1.deployments", &trackingEnricher{key: "fromDeploy", value: "yes"})
	reg.Register("core.v1.pods", &trackingEnricher{key: "fromPod", value: "yes"})

	obj := &unstructured.Unstructured{Object: map[string]any{}}
	for _, e := range reg.GetAll("apps.v1.deployments") {
		_ = e.Enrich("", obj)
	}
	testza.AssertEqual(t, "yes", obj.Object["fromDeploy"])
	testza.AssertNil(t, obj.Object["fromPod"])
}

type pluginEnricher struct{ plugin string }

func (e *pluginEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	obj.Object["enrichedBy"] = e.plugin
	return nil
}

func (e *pluginEnricher) GetPluginName() string { return e.plugin }

func TestEnricherRegistry_PluginReloadDuringList(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		podGVR: "PodList",
	}, makePod("a", "default"), makePod("b", "default"))

	reg := resource.NewEnricherRegistry()
	engine := resource.NewResourceEngine(&fakeProvider{dyn}, reg)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := range 4 {
		wg.Go(func() {
			name := fmt.Sprintf("plugin-%d", i)
			for {
				select {
				case <-stop:
					return
				default:
				}
				reg.Register("core.v1.pods", &pluginEnricher{plugin: name})
				reg.Register("apps.v1.deployments", &pluginEnricher{plugin: name})
				reg.UnregisterPlugin(name)
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 50 {
				_, _, err := engine.List(context.Background(), "ctx", "core.v1.pods", "default")
				testza.AssertNoError(t, err)
				for _, e := range reg.GetAll("core.v1.pods") {
					_ = e.Enrich("ctx", &unstructured.Unstructured{Object: map[string]any{}})
				}
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func TestEnricherRegistry_GetAllUnaffectedByLaterWrites(t *testing.T) {
	reg := resource.NewEnricherRegistry()
	reg.Register("core.v1.pods", &pluginEnricher{plugin: "a"})
	reg.Register("core.v1.pods", &pluginEnricher{plugin: "b"})

	snapshot := reg.GetAll("core.v1.pods")
	reg.UnregisterPlugin("a")
	reg.Register("core.v1.pods", &pluginEnricher{plugin: "c"})

	testza.AssertEqual(t, 2, len(snapshot))
	testza.AssertEqual(t, "a", snapshot[0].(*pluginEnricher).plugin)
	testza.AssertEqual(t, "b", snapshot[1].(*pluginEnricher).plugin)

	got := reg.GetAll("core.v1.pods")
	testza.AssertEqual(t, 2, len(got))
	testza.AssertEqual(t, "b", got[0].(*pluginEnricher).plugin)
	testza.AssertEqual(t, "c", got[1].(*pluginEnricher).plugin)
}
