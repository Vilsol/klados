package cluster

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/discovery"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

var crdsGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

// roundsDiscovery answers each round with the next of its lists; a group
// version that is missing there could not be read. The last one repeats.
type roundsDiscovery struct {
	discovery.DiscoveryInterface
	round  *atomic.Int32
	rounds [][]string
}

func (d roundsDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	all := map[string]*metav1.APIResourceList{
		"apps/v1":   {GroupVersion: "apps/v1", APIResources: []metav1.APIResource{{Name: "deployments", Kind: "Deployment", Namespaced: true}}},
		"xyz.io/v1": {GroupVersion: "xyz.io/v1", APIResources: []metav1.APIResource{{Name: "things", Kind: "Thing"}, {Name: "things/scale", Kind: "Scale"}}},
	}
	var lists []*metav1.APIResourceList
	n := min(int(d.round.Add(1)), len(d.rounds))
	for _, gv := range d.rounds[n-1] {
		lists = append(lists, all[gv])
		delete(all, gv)
	}
	if len(all) == 0 {
		return groupsOf(lists), lists, nil
	}
	failed := &discovery.ErrGroupDiscoveryFailed{Groups: map[schema.GroupVersion]error{}}
	for gv := range all {
		parsed, _ := schema.ParseGroupVersion(gv)
		failed.Groups[parsed] = errors.New("down")
	}
	return groupsOf(lists), lists, failed
}

func thingsCRD() *unstructured.Unstructured {
	crd := crdNamed("things.xyz.io")
	crd.Object["spec"] = map[string]any{
		"group": "xyz.io",
		"names": map[string]any{"plural": "things", "kind": "Thing"},
		"versions": []any{map[string]any{
			"name": "v1", "served": true, "storage": true,
			"additionalPrinterColumns": []any{map[string]any{"name": "Size", "type": "string", "jsonPath": ".spec.size"}},
			"subresources":             map[string]any{"scale": map[string]any{"specReplicasPath": ".spec.size", "statusReplicasPath": ".status.size"}},
		}},
	}
	return crd
}

func thingsManager(rounds ...[]string) (*Manager, *Connection, *dynamicfake.FakeDynamicClient) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{crdsGVR: "CustomResourceDefinitionList"}, thingsCRD())
	m := NewManager(func(string, any) {}, nil, noopLogger())
	conn := NewTestConnection(dyn, roundsDiscovery{round: new(atomic.Int32), rounds: rounds})
	m.SetConnectionForTest("c", conn)
	return m, conn, dyn
}

// While an API group cannot be read its resources stay what they were:
// scaling goes by them.
func TestDiscovery_KeepsWhatAFailedGroupHad(t *testing.T) {
	m, conn, _ := thingsManager([]string{"apps/v1", "xyz.io/v1"}, []string{"apps/v1"}, []string{"xyz.io/v1"})
	defer conn.CloseForTest()
	for _, failed := range []bool{false, true, true} {
		res, err := m.DiscoverResources("c")
		testza.AssertEqual(t, failed, err != nil)
		testza.AssertLen(t, res, 2)
		testza.AssertTrue(t, m.HasScaleSubresource("c", "xyz.io.v1.things"))
	}
}

func TestDiscovery_KeepsThePrinterColumnsOfUnreadableCRDs(t *testing.T) {
	m, conn, dyn := thingsManager([]string{"apps/v1", "xyz.io/v1"})
	defer conn.CloseForTest()
	columns := func() int {
		for _, r := range m.discoveredResources["c"] {
			if r.GVR == "xyz.io.v1.things" {
				return len(r.PrinterColumns)
			}
		}
		return -1
	}
	_, err := m.DiscoverResources("c")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, columns())

	fail := k8serrors.NewInternalError(errors.New("etcd is slow"))
	dyn.PrependReactor("list", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, fail })
	_, err = m.DiscoverResources("c")
	testza.AssertNotNil(t, err) // has the loop try again
	testza.AssertEqual(t, 1, columns())

	fail = k8serrors.NewForbidden(crdsGVR.GroupResource(), "", nil)
	_, err = m.DiscoverResources("c")
	testza.AssertNoError(t, err)
}

// An API group that is down for good, as that of metrics often is, has the
// loop wait longer and longer between its tries. A CRD that is installed
// meanwhile does not wait with it, and the CRDs are not read for each try.
func TestDiscovery_ATriggerDoesNotWaitForTheRetry(t *testing.T) {
	m, conn, dyn := thingsManager([]string{"apps/v1"})
	defer conn.CloseForTest()
	lists := func() (n int) {
		for _, a := range dyn.Actions() {
			if a.GetVerb() == "list" {
				n++
			}
		}
		return n
	}
	run := newDiscoveryRun(conn.Context())
	rounds := conn.Discovery.(roundsDiscovery).round
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		m.discover(run.ctx, conn, run)
	}()
	eventually(t, "a second try", func() bool { return rounds.Load() == 2 })
	testza.AssertEqual(t, 1, lists())
	run.again <- struct{}{}
	select {
	case <-ended:
	case <-time.After(3 * time.Second): // the next try is 4 seconds away
		t.Fatal("the run did not give way")
	}
}

// Resources asks nothing of a cluster whose resources are known and watched.
func TestResources_OfAnActivatedContextAreKnown(t *testing.T) {
	m, conn, _ := thingsManager([]string{"apps/v1", "xyz.io/v1"})
	defer conn.CloseForTest()
	rounds := conn.Discovery.(roundsDiscovery).round
	for _, want := range []int32{1, 2} { // nobody keeps them current yet
		res, err := m.Resources("c")
		testza.AssertNoError(t, err)
		testza.AssertLen(t, res, 2)
		testza.AssertEqual(t, want, rounds.Load())
	}
	conn.activated = true
	res, err := m.Resources("c")
	testza.AssertNoError(t, err)
	testza.AssertLen(t, res, 2)
	testza.AssertEqual(t, int32(2), rounds.Load())
}

// A watch that the server ended goes on from where it was, without another
// list of all CRDs, until the server no longer knows that place.
func TestWatchCRDs_GoesOnWithoutAList(t *testing.T) {
	m, conn, dyn := thingsManager([]string{"apps/v1", "xyz.io/v1"})
	dyn.PrependReactor("list", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		list := &unstructured.UnstructuredList{Object: map[string]any{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinitionList"}}
		list.SetResourceVersion("10")
		return true, list, nil
	})
	type opened struct {
		w    *watch.FakeWatcher
		from string
	}
	open := make(chan opened)
	dyn.PrependWatchReactor("customresourcedefinitions", func(a k8stesting.Action) (bool, watch.Interface, error) {
		w := watch.NewFake()
		open <- opened{w, a.(k8stesting.WatchActionImpl).ListOptions.ResourceVersion}
		return true, w, nil
	})
	m.kinds.pause = 0
	ctx, cancel := context.WithCancel(conn.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.watchKinds(ctx, conn, crdGVR)
	}()
	next := func() opened {
		select {
		case o := <-open:
			return o
		case <-time.After(30 * time.Second):
			t.Fatal("no watch")
			return opened{}
		}
	}
	first := next()
	testza.AssertEqual(t, "10", first.from)
	bookmark := crdNamed("")
	bookmark.SetResourceVersion("25")
	first.w.Action(watch.Bookmark, bookmark)
	first.w.Stop()

	second := next()
	testza.AssertEqual(t, "25", second.from)
	second.w.Error(&k8serrors.NewResourceExpired("too old").ErrStatus)
	second.w.Stop()

	third := next()
	testza.AssertEqual(t, "10", third.from)
	cancel()
	third.w.Stop()
	select {
	case last := <-open:
		last.w.Stop()
	case <-done:
	}
	<-done
	conn.CloseForTest()
}
