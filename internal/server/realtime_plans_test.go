package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

func bootstrapDeps(t *testing.T) (*Hub, *config.Config, Deps) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	t.Cleanup(func() {
		_ = cfg.Update(func(c *config.Config) {
			c.Realtime.Loading = config.LoadingConfig{}
			c.Clusters = nil
		})
	})
	sess := sessiontest.Load(t)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sess, Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	return hub, cfg, deps
}

type contexts struct {
	mu  sync.Mutex
	got []string
}

func (c *contexts) add(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, name)
}

func (c *contexts) has(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, g := range c.got {
		if g == name {
			return true
		}
	}
	return false
}

// writeKubeconfigs writes one kubeconfig per server, each with a context per
// name, and points $KUBECONFIG at them in that order.
func writeKubeconfigs(t *testing.T, names []string, servers ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, server := range servers {
		var b strings.Builder
		fmt.Fprintf(&b, "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: %q}\nusers:\n- name: u\n  user: {token: tok}\ncontexts:\n", server)
		for _, n := range names {
			fmt.Fprintf(&b, "- name: %q\n  context: {cluster: c, user: u}\n", n)
		}
		p := filepath.Join(dir, fmt.Sprintf("kubeconfig-%d.yaml", i))
		testza.AssertNoError(t, os.WriteFile(p, []byte(b.String()), 0o600))
		paths = append(paths, p)
	}
	t.Setenv("KUBECONFIG", strings.Join(paths, string(os.PathListSeparator)))
	return paths
}

// firstID is the id of the first context named name in load order.
func firstID(t *testing.T, mgr *cluster.Manager, name string) string {
	t.Helper()
	id, match := mgr.ResolveName(name)
	testza.AssertNotEqual(t, cluster.NameUnknown, match, name)
	return string(id)
}

// Settings saved through the config service reach the engine's plans, global
// and per cluster, and announce the change to the Stores (review S4). Plans
// are by context id.
func TestRealtimePlansFollowLoadingSettings(t *testing.T) {
	// Per-cluster settings are stored only for a loaded context.
	writeKubeconfigs(t, []string{"prod", "dev"}, "https://p.invalid:6443")
	_, _, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	prod, dev := firstID(t, deps.App.ClusterManager(), "prod"), firstID(t, deps.App.ClusterManager(), "dev")
	testza.AssertNil(t, plans.Plan(prod, "core.v1.pods").First)
	changed := &contexts{}
	defer plans.OnChange(changed.add)()

	testza.AssertNoError(t, deps.Config.SetRealtimeLoading(config.LoadingConfig{MetadataFirst: new(true)}))
	realtimetest.Eventually(t, "global metadata first", func() bool { return plans.Plan(prod, "core.v1.pods").First != nil })
	realtimetest.Eventually(t, "every context announced", func() bool { return changed.has("") })

	testza.AssertNoError(t, deps.Config.UpdateClusterSettings(prod, config.ClusterSettingsPatch{
		MetadataFirst: config.Optional[bool]{Set: true, Value: new(false)},
	}))
	realtimetest.Eventually(t, "the cluster turns it off", func() bool { return plans.Plan(prod, "core.v1.pods").First == nil })
	realtimetest.Eventually(t, "the cluster announced", func() bool { return changed.has(prod) })
	testza.AssertNotNil(t, plans.Plan(dev, "core.v1.pods").First, "other clusters keep the global setting")

	testza.AssertNoError(t, deps.Config.UpdateClusterSettings(prod, config.ClusterSettingsPatch{MetadataFirst: config.Optional[bool]{Set: true}}))
	realtimetest.Eventually(t, "the cluster inherits again", func() bool { return plans.Plan(prod, "core.v1.pods").First != nil })
}

// A per-cluster override stays with its context when a kubeconfig reload
// changes the load order: the other context of the name keeps the global
// setting.
func TestRealtimePlansFollowKubeconfigReloads(t *testing.T) {
	files := writeKubeconfigs(t, []string{"prod"}, "https://a.invalid:6443", "https://b.invalid:6443")
	_, _, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	first := firstID(t, deps.App.ClusterManager(), "prod")
	testza.AssertNoError(t, deps.Config.SetRealtimeLoading(config.LoadingConfig{MetadataFirst: new(true)}))
	testza.AssertNoError(t, deps.Config.UpdateClusterSettings(first, config.ClusterSettingsPatch{
		MetadataFirst: config.Optional[bool]{Set: true, Value: new(false)},
	}))
	realtimetest.Eventually(t, "the first file's prod turns it off", func() bool { return plans.Plan(first, "core.v1.pods").First == nil })

	t.Setenv("KUBECONFIG", files[1]+string(os.PathListSeparator)+files[0])
	deps.App.ClusterManager().ReloadKubeconfigs(nil)
	second := firstID(t, deps.App.ClusterManager(), "prod")
	testza.AssertNotEqual(t, first, second)
	testza.AssertNotNil(t, plans.Plan(second, "core.v1.pods").First, "prod, now the second file's, has the global setting")
	testza.AssertNil(t, plans.Plan(first, "core.v1.pods").First, "the first file's context keeps its override")
}

// A held name's loading override (a listed file that did not load comes
// before its context) is the one its views get, never shadowed by an entry
// under the context's id.
func TestRealtimePlansHeldNameOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()
	files := writeKubeconfigs(t, []string{"prod", "dev"}, "https://b.invalid:6443")
	missing := filepath.Join(dir, "missing.yaml")
	t.Setenv("KUBECONFIG", missing+string(os.PathListSeparator)+files[0])
	cfgPath := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o700))
	testza.AssertNoError(t, os.WriteFile(cfgPath, []byte(`{"realtime":{"loading":{"metadataFirst":true}},"clusters":{"prod":{"realtime":{"loading":{"metadataFirst":false}}}}}`), 0o600))
	_, cfg, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	id := firstID(t, deps.App.ClusterManager(), "prod")
	realtimetest.Eventually(t, "the held override", func() bool { return plans.Plan(id, "core.v1.pods").First == nil })

	devID := firstID(t, deps.App.ClusterManager(), "dev")
	override := func(on bool) *config.ClusterPrefs {
		return &config.ClusterPrefs{Realtime: &config.ClusterRealtimeConfig{Loading: &config.LoadingConfig{MetadataFirst: new(on)}}}
	}
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Clusters[id] = override(true)
		c.Clusters[devID] = override(false)
	}))
	realtimetest.Eventually(t, "the plans refreshed", func() bool { return plans.Plan(devID, "core.v1.pods").First == nil })
	testza.AssertNil(t, plans.Plan(id, "core.v1.pods").First, "the id's override does not shadow the held one")
}

// A descriptor change reaches the plans on plugins:loaded, which is when the
// plugin service has changed what MergeDescriptor returns.
func TestRealtimePlansFollowPluginsLoaded(t *testing.T) {
	hub, _, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	const gvr = "example.com.v1.widgets"
	register := func(fidelity string) {
		testza.AssertNoError(t, deps.Resource.Registry().Register(&resource.Descriptor{
			Group: "example.com", Version: "v1", Resource: "widgets", Columns: resource.FallbackColumns,
			LoadPlan: &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: fidelity}}},
		}))
	}
	fidelity := func() realtime.Fidelity { return plans.Plan("c", gvr).Steps[0].Fidelity }
	testza.AssertEqual(t, realtime.FidelityFull, fidelity())

	// The plugin service's own plugins:loaded at startup may still be on its
	// way; it refreshes once. Plans are cached, so a descriptor change shows
	// only after a refresh: wait until one stays unseen.
	want := "metadata"
	for range 3 {
		register(want)
		time.Sleep(300 * time.Millisecond)
		if (fidelity() == realtime.FidelityMetadata) != (want == "metadata") {
			break
		}
		want = map[string]string{"metadata": "full", "full": "metadata"}[want]
	}
	changed := &contexts{}
	defer plans.OnChange(changed.add)()
	before := fidelity()
	hub.Emit("plugins:loaded", nil)
	realtimetest.Eventually(t, "the new plan", func() bool { return fidelity() != before })
	realtimetest.Eventually(t, "every context announced", func() bool { return changed.has("") })
}
