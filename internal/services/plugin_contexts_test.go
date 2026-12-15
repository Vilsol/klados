package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
)

const kubeconfigA = `apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
users: [{name: u, user: {}}]
contexts: [{name: prod, context: {cluster: c, user: u}}, {name: dev, context: {cluster: c, user: u}}]
`

const kubeconfigB = `apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://127.0.0.1:2"}}]
users: [{name: u, user: {}}]
contexts: [{name: prod, context: {cluster: c, user: u}}]
`

// pluginServiceWithContexts loads two kubeconfig files that both define
// "prod" (and the first "dev"); held names are held before the load.
func pluginServiceWithContexts(t *testing.T, held ...string) (*PluginService, *config.Config, *cluster.Manager) {
	t.Helper()
	svc, cfg := newTestPluginService(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	testza.AssertNoError(t, os.WriteFile(a, []byte(kubeconfigA), 0o600))
	testza.AssertNoError(t, os.WriteFile(b, []byte(kubeconfigB), 0o600))
	t.Setenv("KUBECONFIG", a+string(os.PathListSeparator)+b)
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.SetHeldNames(func(name string) bool {
		for _, h := range held {
			if h == name {
				return true
			}
		}
		return false
	})
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	svc.appService.clusterMgr = mgr
	return svc, cfg, mgr
}

func contextIDs(t *testing.T, mgr *cluster.Manager, name string) []string {
	t.Helper()
	var ids []string
	for _, kc := range mgr.ListContexts() {
		if kc.Name == name {
			ids = append(ids, string(kc.ID))
		}
	}
	return ids
}

func TestPluginContexts_ResolveAndName(t *testing.T) {
	svc, _, mgr := pluginServiceWithContexts(t)
	c := svc.contexts()
	prods := contextIDs(t, mgr, "prod")
	testza.AssertLen(t, prods, 2)
	dev := idOf(t, mgr, "dev")

	for _, id := range append(prods, dev) {
		got, ok := c.Resolve(id)
		testza.AssertTrue(t, ok, id)
		testza.AssertEqual(t, id, got)
	}
	got, ok := c.Resolve("dev")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, dev, got)
	_, ok = c.Resolve("nope")
	testza.AssertFalse(t, ok)

	testza.AssertTrue(t, c.Ambiguous("prod"))
	testza.AssertFalse(t, c.Ambiguous("dev"))
	testza.AssertEqual(t, "prod", c.Name(prods[1]))
	testza.AssertEqual(t, "dev", c.Name(dev))
	testza.AssertEqual(t, "", c.Name("knope000000"))
}

func TestEmitClusterEvent_CarriesIDAndName(t *testing.T) {
	svc, _, mgr := pluginServiceWithContexts(t)
	dev := idOf(t, mgr, "dev")
	var mu sync.Mutex
	var got []any
	svc.appService.emit = func(name string, data any) {
		if name == "plugin:event" {
			mu.Lock()
			got = append(got, data.(map[string]any)["payload"])
			mu.Unlock()
		}
	}
	// Before identity task 4 the service layer sends the name; after it,
	// the id and the name.
	svc.EmitClusterEvent("cluster:connected", []byte(`{"context":"dev"}`))
	svc.EmitClusterEvent("cluster:connected", []byte(`{"context":"`+dev+`","contextName":"dev"}`))
	svc.EmitClusterEvent("namespace:changed", []byte(`{"context":"dev","namespace":"kube-system"}`))

	want := map[string]any{"context": dev, "contextName": "dev"}
	testza.AssertEqual(t, []any{want, want, map[string]any{"context": dev, "contextName": "dev", "namespace": "kube-system"}}, got)
}

type recordingStores struct {
	realtime.Stores
	keys []realtime.SourceKey
}

func (s *recordingStores) Acquire(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	s.keys = append(s.keys, key)
	return nil, nil, errors.New("recorded")
}

func TestOpenObjectStream_ResolvesTheContext(t *testing.T) {
	svc, _, mgr := pluginServiceWithContexts(t)
	dev := idOf(t, mgr, "dev")
	stores := &recordingStores{}
	svc.rtStores = stores
	svc.pluginPerms["p"] = plugin.NewPermissionSet(&types.Permissions{Resources: []types.ResourcePermission{
		{Version: "v1", Resource: "pods", Verbs: []types.ResourcePermissionVerbsElem{"watch"}},
	}})

	for _, ref := range []string{"dev", dev} {
		_, err := svc.OpenObjectStream(t.Context(), "p", realtime.SourceKey{Context: ref, GVR: "core.v1.pods"}, func() {})
		testza.AssertEqual(t, "recorded", err.Error())
	}
	testza.AssertEqual(t, []string{dev, dev}, []string{stores.keys[0].Context, stores.keys[1].Context})

	_, err := svc.OpenObjectStream(t.Context(), "p", realtime.SourceKey{Context: "nope", GVR: "core.v1.pods"}, func() {})
	var rerr *realtime.Error
	testza.AssertTrue(t, errors.As(err, &rerr), err)
	testza.AssertEqual(t, realtime.CodeNotFound, rerr.Code)
	testza.AssertLen(t, stores.keys, 2)
}
