package services

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/resource"
)

// The dialog that creates an object sends a namespace with every kind, and a
// Namespace, a ClusterRole or a custom resource without one is not found below it.
func TestWrites_OfClusterScopedKindsAreInNoNamespace(t *testing.T) {
	kinds := map[string]string{"core.v1.namespaces": "Namespace", "xyz.io.v1.things": "Thing", "core.v1.configmaps": "ConfigMap"}
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "xyz.io", Version: "v1", Resource: "things"}: "ThingList",
	})
	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, context.Background())
	mgr.SetConnectionForTest("c", &cluster.Connection{Dynamic: dyn})
	mgr.SetDiscoveredResourcesForTest("c", []cluster.APIResource{{GVR: "xyz.io.v1.things", Kind: "Thing"}, {GVR: "core.v1.configmaps", Kind: "ConfigMap", Namespaced: true}})
	registry, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	enrichers := resource.NewEnricherRegistry()
	testza.AssertNoError(t, resource.RegisterBuiltin(registry, enrichers, nil))
	s := &ResourceService{appService: &AppService{clusterMgr: mgr}, registry: registry, engine: resource.NewResourceEngine(mgr, enrichers), ctx: context.Background()}

	for gvr, kind := range kinds {
		gv, err := resource.ParseGVR(gvr)
		testza.AssertNoError(t, err)
		obj := func() map[string]any {
			return map[string]any{"apiVersion": gv.GroupVersion().String(), "kind": kind, "metadata": map[string]any{"name": "x"}}
		}
		dyn.ClearActions()
		_, err = s.CreateResource("c", gvr, "default", obj())
		testza.AssertNoError(t, err)
		_, err = s.UpdateResource("c", gvr, "default", obj())
		testza.AssertNoError(t, err)
		_, err = s.UpdateResourceRaw("c", gvr, "default", obj())
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, s.ForceDeleteResource("c", gvr, "default", "x"))
		want := map[bool]string{true: "default", false: ""}[kind == "ConfigMap"]
		testza.AssertLen(t, dyn.Actions(), 4)
		for _, a := range dyn.Actions() {
			testza.AssertEqual(t, want, a.GetNamespace(), a)
		}
	}
}
