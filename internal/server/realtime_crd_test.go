package server

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	discoveryfake "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

var crdGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

// preferredDiscovery answers ServerGroupsAndResources with lists of one version each.
type preferredDiscovery struct {
	*discoveryfake.FakeDiscovery
	lists []*metav1.APIResourceList
}

func (d *preferredDiscovery) ServerGroupsAndResources() (groups []*metav1.APIGroup, lists []*metav1.APIResourceList, err error) {
	for _, l := range d.lists {
		v := metav1.GroupVersionForDiscovery{GroupVersion: l.GroupVersion}
		groups = append(groups, &metav1.APIGroup{Versions: []metav1.GroupVersionForDiscovery{v}, PreferredVersion: v})
	}
	return groups, d.lists, nil
}

func widgetCRD(column, jsonPath string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": "widgets.example.com"},
		"spec": map[string]any{
			"group": "example.com",
			"names": map[string]any{"plural": "widgets", "kind": "Widget"},
			"scope": "Namespaced",
			"versions": []any{map[string]any{
				"name": "v1", "served": true, "storage": true,
				"additionalPrinterColumns": []any{map[string]any{"name": column, "type": "string", "jsonPath": jsonPath}},
			}},
		},
	}}
}

// A kind without a built-in descriptor gets its columns from discovery, and
// a CRD change rediscovered after connect (what the CRD watch triggers)
// reaches the Projector's column set of a kind already in use.
func TestRealtimeDerivesCRDColumnsFromDiscovery(t *testing.T) {
	_, _, deps := bootstrapDeps(t)
	mgr := deps.App.ClusterManager()
	const gvr = "example.com.v1.widgets"
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{crdGVR: "CustomResourceDefinitionList"}, widgetCRD("Phase", ".status.phase"))
	disc := &preferredDiscovery{
		FakeDiscovery: &discoveryfake.FakeDiscovery{Fake: &k8stesting.Fake{}},
		lists: []*metav1.APIResourceList{{GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{
			{Name: "widgets", Kind: "Widget", Namespaced: true},
			{Name: "widgets/scale", Kind: "Scale"},
		}}},
	}
	mgr.SetConnectionForTest("crd", cluster.NewTestConnection(dyn, disc))

	proj := deps.Realtime.Projector
	testza.AssertFalse(t, proj.Columns(gvr).Has("Phase"), "before discovery: fallback columns")

	_, err := mgr.DiscoverResources("crd")
	testza.AssertNoError(t, err)
	realtimetest.Eventually(t, "printer and Replicas columns", func() bool {
		set := proj.Columns(gvr)
		return set.Has("Phase") && set.Has("Replicas") && set.Has("Controlled By")
	})

	_, err = dyn.Resource(crdGVR).Update(context.Background(), widgetCRD("Ready", ".status.ready"), metav1.UpdateOptions{})
	testza.AssertNoError(t, err)
	_, err = mgr.DiscoverResources("crd")
	testza.AssertNoError(t, err)
	realtimetest.Eventually(t, "the changed printer column", func() bool {
		set := proj.Columns(gvr)
		return set.Has("Ready") && !set.Has("Phase")
	})

	testza.AssertFalse(t, proj.Columns("core.v1.pods").Has("Phase"), "built-in descriptors are untouched")
}

type announced struct {
	mu   sync.Mutex
	gvrs []string
}

func (a *announced) add(gvr string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gvrs = append(a.gvrs, gvr)
}

func (a *announced) get() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.gvrs)
}

// Discovery changes the column set of a derived kind only when its winning
// discovery entry changed: kinds with built-in descriptors (pods) are never
// announced, so their Views and Stores are never reset or reprojected, and a
// rediscovery with an unchanged CRD announces nothing.
func TestRealtimeDiscoveryAnnouncesOnlyChangedDerivedKinds(t *testing.T) {
	_, _, deps := bootstrapDeps(t)
	mgr := deps.App.ClusterManager()
	const gvr = "example.com.v1.widgets"
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{crdGVR: "CustomResourceDefinitionList"}, widgetCRD("Phase", ".status.phase"))
	disc := &preferredDiscovery{
		FakeDiscovery: &discoveryfake.FakeDiscovery{Fake: &k8stesting.Fake{}},
		lists: []*metav1.APIResourceList{
			{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod", Namespaced: true}, {Name: "namespaces", Kind: "Namespace"}}},
			{GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{{Name: "widgets", Kind: "Widget", Namespaced: true}}},
		},
	}
	mgr.SetConnectionForTest("crd", cluster.NewTestConnection(dyn, disc))
	proj := deps.Realtime.Projector
	for _, g := range []string{"core.v1.pods", "core.v1.namespaces", gvr} {
		proj.Columns(g)
	}
	cols, reprojected := &announced{}, &announced{}
	defer proj.OnColumnsChanged(cols.add)()
	defer proj.OnReproject(func(_, g string, _ []realtime.ObjectKey) { reprojected.add(g) })()

	// Wait for the announcements, not for Columns: the Projector stores a new
	// set before it announces it (realtime.Projector.OnColumnsChanged), so a
	// new set is visible while its announcement is still on its way.
	_, err := mgr.DiscoverResources("crd")
	testza.AssertNoError(t, err)
	realtimetest.Eventually(t, "the printer column announced", func() bool { return len(cols.get()) >= 1 })
	testza.AssertTrue(t, proj.Columns(gvr).Has("Phase"))

	_, err = mgr.DiscoverResources("crd")
	testza.AssertNoError(t, err)
	_, err = dyn.Resource(crdGVR).Update(context.Background(), widgetCRD("Ready", ".status.ready"), metav1.UpdateOptions{})
	testza.AssertNoError(t, err)
	_, err = mgr.DiscoverResources("crd")
	testza.AssertNoError(t, err)
	realtimetest.Eventually(t, "the changed printer column announced", func() bool { return len(cols.get()) >= 2 })
	testza.AssertTrue(t, proj.Columns(gvr).Has("Ready"))

	testza.AssertEqual(t, []string{gvr, gvr}, cols.get(), "one announcement per CRD change, none for built-in kinds")
	testza.AssertEqual(t, []string(nil), reprojected.get())
}
