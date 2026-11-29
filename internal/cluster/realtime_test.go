package cluster

import (
	"context"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	authv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

func TestConnectSetsSharedRateLimits(t *testing.T) {
	t.Setenv("KUBECONFIG", writeTestKubeconfig(t))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	testza.AssertNoError(t, m.Connect(context.Background(), "test-context"))
	defer func() { _ = m.DisconnectAll() }()
	conn, err := m.GetConnection("test-context")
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
	case <-time.After(5 * time.Second):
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

	m.runHooks(m.onDisconnect, "c")
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("Changed not closed on disconnect")
	}
}
