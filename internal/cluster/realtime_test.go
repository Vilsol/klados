package cluster

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	discoveryfake "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

func TestConnectSetsSharedRateLimits(t *testing.T) {
	t.Setenv("KUBECONFIG", writeTestKubeconfig(t))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "test-context"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, float32(DefaultQPS), conn.Config.QPS)
	testza.AssertEqual(t, DefaultBurst, conn.Config.Burst)
	testza.AssertNotNil(t, conn.Config.RateLimiter)
	testza.AssertEqual(t, float32(DefaultQPS), conn.Config.RateLimiter.QPS())
}

func infoManager(t *testing.T) (*Manager, *RealtimeInfo, *Connection) {
	m := NewManager(func(string, any) {}, nil, noopLogger())
	conn := NewTestConnection(nil, nil)
	conn.Name = "c"
	conn.Namespace = "team-a"
	m.SetConnectionForTest("c", conn)
	m.SetDiscoveredResourcesForTest("c", []APIResource{
		{GVR: "core.v1.pods", Kind: "Pod", Namespaced: true},
		{GVR: "core.v1.nodes", Kind: "Node", Namespaced: false},
	})
	ri := m.RealtimeInfo(map[string]VirtualResource{"helm.klados.io.v1.releases": {Namespaced: true, Backing: "core.v1.secrets"}})
	return m, ri, conn
}

func TestRealtimeInfoNamespaced(t *testing.T) {
	_, ri, _ := infoManager(t)
	for _, c := range []struct {
		gvr               string
		namespaced, known bool
	}{
		{"core.v1.pods", true, true},
		{"core.v1.nodes", false, true},
		{"example.com.v1.widgets", false, false},
		{"helm.klados.io.v1.releases", true, true},
	} {
		namespaced, known := ri.Namespaced("c", c.gvr)
		testza.AssertEqual(t, c.namespaced, namespaced, c.gvr)
		testza.AssertEqual(t, c.known, known, c.gvr)
	}
	_, known := ri.Namespaced("other", "core.v1.pods")
	testza.AssertFalse(t, known)
}

// preferredDiscovery answers ServerGroupsAndResources with lists and err.
type preferredDiscovery struct {
	*discoveryfake.FakeDiscovery
	lists []*metav1.APIResourceList
	err   error
}

func (d *preferredDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	return groupsOf(d.lists), d.lists, d.err
}

// A kind discovery does not list is "not served" only once a discovery round
// finished and read its group/version: not before the first round, and not
// while its group keeps failing.
func TestRealtimeInfoDiscovered(t *testing.T) {
	m := NewManager(func(string, any) {}, nil, noopLogger())
	disc := &preferredDiscovery{
		FakeDiscovery: &discoveryfake.FakeDiscovery{Fake: &k8stesting.Fake{}},
		lists:         []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod", Namespaced: true}}}},
		err: &discovery.ErrGroupDiscoveryFailed{Groups: map[schema.GroupVersion]error{
			{Group: "metrics.k8s.io", Version: "v1beta1"}: errors.New("service unavailable"),
		}},
	}
	conn := NewTestConnection(nil, disc)
	conn.Name = "c"
	m.SetConnectionForTest("c", conn)
	ri := m.RealtimeInfo(map[string]VirtualResource{"helm.klados.io.v1.releases": {Namespaced: true}})

	testza.AssertFalse(t, ri.Discovered("c", "example.com.v1.widgets"), "before the first round")
	testza.AssertTrue(t, ri.Discovered("c", "helm.klados.io.v1.releases"), "virtual resources need no discovery")

	_, err := m.DiscoverResources("c")
	testza.AssertNotNil(t, err)
	testza.AssertTrue(t, ri.Discovered("c", "core.v1.pods"))
	testza.AssertTrue(t, ri.Discovered("c", "example.com.v1.widgets"), "a round that read every other group says it is not served")
	testza.AssertFalse(t, ri.Discovered("c", "metrics.k8s.io.v1beta1.pods"), "its group failed")
	testza.AssertTrue(t, ri.Discovered("nowhere", "core.v1.pods"), "an unknown context has nothing to discover")

	disc.err = nil
	_, err = m.DiscoverResources("c")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, ri.Discovered("c", "metrics.k8s.io.v1beta1.pods"))
}

func TestRealtimeInfoListAccess(t *testing.T) {
	m, ri, conn := infoManager(t)
	testza.AssertEqual(t, realtime.ListAccess{}, ri.ListAccess("c", "core.v1.pods"), "before permissions are fetched")

	m.mu.Lock()
	conn.permsFetched = true
	conn.Permissions = PermissionSet{Rules: []authv1.ResourceRule{
		{Verbs: []string{"get", "list", "watch"}, APIGroups: []string{""}, Resources: []string{"pods"}},
		{Verbs: []string{"list"}, APIGroups: []string{""}, Resources: []string{"secrets"}, ResourceNames: []string{"one"}},
		{Verbs: []string{"*"}, APIGroups: []string{"apps"}, Resources: []string{"*"}},
	}}
	m.mu.Unlock()

	a := ri.ListAccess("c", "core.v1.pods")
	testza.AssertFalse(t, a.Known, "a kube-system review cannot prove namespaces")
	testza.AssertFalse(t, a.ClusterWideDenied, "listing is allowed in kube-system, maybe cluster-wide")
	testza.AssertEqual(t, []string{"kube-system", "team-a"}, a.Namespaces)
	secrets := ri.ListAccess("c", "core.v1.secrets")
	testza.AssertTrue(t, secrets.ClusterWideDenied, "a complete review without a list rule proves no cluster-wide list")
	testza.AssertFalse(t, secrets.Known)
	testza.AssertEqual(t, []string{"kube-system", "team-a"}, ri.ListAccess("c", "apps.v1.deployments").Namespaces)
	testza.AssertEqual(t, []string{"team-a"}, ri.ListAccess("c", "core.v1.secrets").Namespaces, "a rule limited to names does not allow listing")
	testza.AssertEqual(t, []string{"team-a"}, ri.ListAccess("c", "helm.klados.io.v1.releases").Namespaces, "virtual resources use their backing GVR")

	m.mu.Lock()
	conn.Permissions.Incomplete = true
	m.mu.Unlock()
	testza.AssertFalse(t, ri.ListAccess("c", "core.v1.secrets").ClusterWideDenied, "an incomplete review proves nothing")

	m.mu.Lock()
	conn.Permissions = PermissionSet{Inferred: true}
	m.mu.Unlock()
	testza.AssertEqual(t, realtime.ListAccess{}, ri.ListAccess("c", "core.v1.pods"))
}

func TestRealtimeInfoOnChange(t *testing.T) {
	m, ri, _ := infoManager(t)
	got := make(chan string, 10)
	cancel := ri.OnChange(func(ctx string) { got <- ctx })
	m.infoChanged("c")
	select {
	case ctx := <-got:
		testza.AssertEqual(t, "c", ctx)
	case <-time.After(30 * time.Second):
		t.Fatal("no change delivered")
	}
	cancel()
	cancel()
	m.infoChanged("c")
	select {
	case <-got:
		t.Fatal("delivered after cancel")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestRealtimeConnector(t *testing.T) {
	m := NewManager(func(string, any) {}, nil, noopLogger())
	c := m.RealtimeConnector()
	key := realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: "ns"}
	_, err := c.API(key)
	testza.AssertErrorIs(t, err, source.ErrDisconnected)

	changed := c.Changed("c")
	conn := NewTestConnection(fake.NewSimpleDynamicClient(runtime.NewScheme()), nil)
	conn.Name = "c"
	// Never contacted: building the API dials nothing.
	conn.Config = &rest.Config{Host: "http://127.0.0.1:1"}
	m.SetConnectionForTest("c", conn)
	api, err := c.API(key)
	testza.AssertNoError(t, err)
	again, _ := c.API(key)
	testza.AssertTrue(t, api == again, "APIs are cached per connection")
	for i := range 20 {
		_, err := c.API(realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: "ns", FieldSelector: fmt.Sprint("metadata.name=pod-", i)})
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, 1, len(c.apis[conn]), "but not one for each object that was opened")

	m.runHooks(m.onDisconnect, "c")
	select {
	case <-changed:
	case <-time.After(30 * time.Second):
		t.Fatal("Changed not closed on disconnect")
	}
}

func TestRealtimeInfo_ForgetsContextsThatAreGone(t *testing.T) {
	dir := t.TempDir()
	stays := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("stays", "default", "http://127.0.0.1:1", "admin", "t"))
	goes := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("goes", "default", "http://127.0.0.1:1", "admin", "t"))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{stays, goes}))
	info := m.RealtimeInfo(nil)
	told := make(chan string, 4)
	defer info.OnChange(func(id string) { told <- id })()
	ids := map[string]string{}
	for _, name := range []string{"stays", "goes"} {
		ids[name] = string(onlyID(t, m, name))
		m.SetDiscoveredResourcesForTest(ids[name], []APIResource{{GVR: "core.v1.pods", Kind: "Pod"}})
	}

	testza.AssertNoError(t, m.LoadKubeconfigs([]string{stays}))
	select {
	case id := <-told:
		testza.AssertEqual(t, ids["goes"], id)
	case <-time.After(30 * time.Second):
		t.Fatal("nobody was told")
	}
	testza.AssertLen(t, info.Resources(ids["goes"]), 0)
	testza.AssertLen(t, info.Resources(ids["stays"]), 1)
	testza.AssertLen(t, m.discoveredResources, 1)
	testza.AssertLen(t, m.discoveryFailed, 1)
}
