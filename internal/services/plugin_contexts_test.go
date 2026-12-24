package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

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
// "prod" (and the first "dev").
func pluginServiceWithContexts(t *testing.T) (*PluginService, *config.Config, *cluster.Manager) {
	t.Helper()
	svc, cfg := newTestPluginService(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	testza.AssertNoError(t, os.WriteFile(a, []byte(kubeconfigA), 0o600))
	testza.AssertNoError(t, os.WriteFile(b, []byte(kubeconfigB), 0o600))
	t.Setenv("KUBECONFIG", a+string(os.PathListSeparator)+b)
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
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
	_, ok := c.Resolve("dev")
	testza.AssertFalse(t, ok, "a name is no reference")
	_, ok = c.Resolve("nope")
	testza.AssertFalse(t, ok)

	testza.AssertEqual(t, prods, c.ByName("prod"))
	testza.AssertEqual(t, []string{dev}, c.ByName("dev"))
	testza.AssertLen(t, c.ByName("nope"), 0)
	testza.AssertEqual(t, "prod", c.Name(prods[1]))
	testza.AssertEqual(t, "dev", c.Name(dev))
	testza.AssertEqual(t, "", c.Name("knope000000"))
}

func TestPluginContexts_ReadOnlyIsTheEffectiveSetting(t *testing.T) {
	svc, cfg, mgr := pluginServiceWithContexts(t)
	c := svc.contexts()
	prods := contextIDs(t, mgr, "prod")
	on, off := true, false

	testza.AssertFalse(t, c.ReadOnly(prods[1]))
	testza.AssertNoError(t, cfg.Update(func(cf *config.Config) {
		cf.Clusters = map[string]*config.ClusterPrefs{prods[1]: {ReadOnly: &on}}
	}))
	testza.AssertTrue(t, c.ReadOnly(prods[1]))
	testza.AssertFalse(t, c.ReadOnly(prods[0]))

	// The global flag, and a cluster that overrides it.
	testza.AssertNoError(t, cfg.Update(func(cf *config.Config) {
		cf.ReadOnly = true
		cf.Clusters = map[string]*config.ClusterPrefs{prods[1]: {ReadOnly: &off}}
	}))
	testza.AssertTrue(t, c.ReadOnly(prods[0]))
	testza.AssertFalse(t, c.ReadOnly(prods[1]))
}

// A held name's parked read-only setting protects every context of the
// name from plugin writes; a name-keyed entry that is not held protects
// nothing (it is no context's).
func TestPluginContexts_HeldNameReadOnlyIsHonoured(t *testing.T) {
	svc, cfg, mgr := pluginServiceWithContexts(t)
	c := svc.contexts()
	prods := contextIDs(t, mgr, "prod")
	testza.AssertNoError(t, cfg.Update(func(cf *config.Config) {
		cf.Clusters = map[string]*config.ClusterPrefs{"prod": {ReadOnly: new(true)}}
	}))
	testza.AssertFalse(t, c.ReadOnly(prods[0]))
	testza.AssertNoError(t, cfg.Update(func(cf *config.Config) {
		cf.Clusters = nil
		cf.HeldContextNames = []string{"prod"}
		cf.LegacyContexts = map[string]*config.LegacyContext{"prod": {Cluster: []byte(`{"readOnly":true}`)}}
	}))
	for _, id := range prods {
		testza.AssertTrue(t, c.ReadOnly(id))
	}
	testza.AssertFalse(t, c.ReadOnly(idOf(t, mgr, "dev")))
}

// startGuest installs the test guest as name, with storage, and starts the
// plugin service.
func startGuest(t *testing.T, svc *PluginService, name string) {
	t.Helper()
	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	t.Cleanup(func() { _ = os.RemoveAll(pluginsDir) })
	wasm := filepath.Join(t.TempDir(), "guest.wasm")
	buildGuest(t, "guest", wasm)
	data, err := os.ReadFile(wasm)
	testza.AssertNoError(t, err)
	dir := filepath.Join(pluginsDir, name)
	writePlugin(t, dir, baseManifest(name, map[string]any{
		"permissions": map[string]any{"resources": podGet["resources"], "storage": true},
		"extensions":  map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}},
	}))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "plugin.wasm"), data, 0o644))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
}

// A command runs on the context its caller names, never on a guessed one:
// with both prods connected, the second's id reaches the plugin as its
// context, with its name; a read-only cluster runs it too (the host API
// refuses its writes, see internal/plugin/readonly_test.go). A command
// without a context is refused and does not run.
func TestInvokeCommand_RunsOnTheContextGiven(t *testing.T) {
	svc, cfg, mgr := pluginServiceWithContexts(t)
	prods := contextIDs(t, mgr, "prod")
	for _, id := range prods {
		mgr.SetConnectionForTest(id, &cluster.Connection{KubeContext: cluster.KubeContext{Name: "prod", Status: cluster.StatusConnected}})
	}
	on := true
	testza.AssertNoError(t, cfg.Update(func(cf *config.Config) {
		cf.Clusters = map[string]*config.ClusterPrefs{prods[1]: {ReadOnly: &on}}
	}))
	startGuest(t, svc, "guest-cmd")

	err := svc.InvokeCommand("", "guest-cmd", "write")
	testza.AssertTrue(t, errors.Is(err, ErrNoCommandContext), err)
	testza.AssertNoError(t, svc.InvokeCommand(prods[1], "guest-cmd", "write"))
	var got map[string]string
	deadline := time.Now().Add(10 * time.Second)
	for got == nil && time.Now().Before(deadline) {
		if raw, err := svc.GetPluginStorageKey("guest-cmd", "write"); err == nil && raw != "" {
			testza.AssertNoError(t, json.Unmarshal([]byte(raw), &got))
		}
		time.Sleep(10 * time.Millisecond)
	}
	testza.AssertEqual(t, prods[1], got["context"], "the context given, not the first connected")
	testza.AssertEqual(t, "prod", got["contextName"])

	// Enabled once more, as by a second click: one of it runs.
	was, _ := svc.runtime("guest-cmd")
	testza.AssertNoError(t, svc.EnablePlugin("guest-cmd"))
	testza.AssertErrorIs(t, was.RunCommand(prods[1], "write", true, nil), plugin.ErrClosed)
	testza.AssertNoError(t, svc.InvokeCommand(prods[1], "guest-cmd", "write"))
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
	// The service layer sends the id, with or without the name.
	svc.EmitClusterEvent("cluster:connected", []byte(`{"context":"`+dev+`"}`))
	svc.EmitClusterEvent("cluster:connected", []byte(`{"context":"`+dev+`","contextName":"dev"}`))
	svc.EmitClusterEvent("namespace:changed", []byte(`{"context":"`+dev+`","namespace":"kube-system"}`))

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

func TestOpenObjectStream_ChecksTheContext(t *testing.T) {
	svc, _, mgr := pluginServiceWithContexts(t)
	dev := idOf(t, mgr, "dev")
	stores := &recordingStores{}
	svc.rtStores = stores
	svc.pluginPerms["p"] = plugin.NewPermissionSet(&types.Permissions{Resources: []types.ResourcePermission{
		{Version: "v1", Resource: "pods", Verbs: []types.ResourcePermissionVerbsElem{"watch"}},
	}})

	_, err := svc.OpenObjectStream(t.Context(), "p", realtime.SourceKey{Context: dev, GVR: "core.v1.pods"}, func() {})
	testza.AssertEqual(t, "recorded", err.Error())
	testza.AssertEqual(t, []string{dev}, []string{stores.keys[0].Context})

	for _, ref := range []string{"dev", "nope"} {
		_, err := svc.OpenObjectStream(t.Context(), "p", realtime.SourceKey{Context: ref, GVR: "core.v1.pods"}, func() {})
		var rerr *realtime.Error
		testza.AssertTrue(t, errors.As(err, &rerr), err)
		testza.AssertEqual(t, realtime.CodeNotFound, rerr.Code, ref)
	}
	testza.AssertLen(t, stores.keys, 1)
}
