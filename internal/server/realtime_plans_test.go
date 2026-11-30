package server

import (
	"context"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/session"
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
	sess, err := session.Load()
	testza.AssertNoError(t, err)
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

// Settings saved through the config service reach the engine's plans, global
// and per cluster, and announce the change to the Stores (review S4).
func TestRealtimePlansFollowLoadingSettings(t *testing.T) {
	_, _, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	testza.AssertNil(t, plans.Plan("prod", "core.v1.pods").First)
	changed := &contexts{}
	defer plans.OnChange(changed.add)()

	testza.AssertNoError(t, deps.Config.SetRealtimeLoading(config.LoadingConfig{MetadataFirst: new(true)}))
	realtimetest.Eventually(t, "global metadata first", func() bool { return plans.Plan("prod", "core.v1.pods").First != nil })
	realtimetest.Eventually(t, "every context announced", func() bool { return changed.has("") })

	testza.AssertNoError(t, deps.Config.SetClusterPrefs("prod", &config.ClusterPrefs{Realtime: &config.ClusterRealtimeConfig{
		Loading: &config.LoadingConfig{MetadataFirst: new(false)},
	}}))
	realtimetest.Eventually(t, "the cluster turns it off", func() bool { return plans.Plan("prod", "core.v1.pods").First == nil })
	realtimetest.Eventually(t, "the cluster announced", func() bool { return changed.has("prod") })
	testza.AssertNotNil(t, plans.Plan("dev", "core.v1.pods").First, "other clusters keep the global setting")
}

// A descriptor change reaches the plans on plugins:loaded, which is when the
// plugin service has changed what MergeDescriptor returns.
func TestRealtimePlansFollowPluginsLoaded(t *testing.T) {
	hub, _, deps := bootstrapDeps(t)
	plans := deps.Realtime.Plans
	const gvr = "example.com.v1.widgets"
	testza.AssertTrue(t, plans.Plan("c", gvr).IsDefault())
	changed := &contexts{}
	defer plans.OnChange(changed.add)()

	testza.AssertNoError(t, deps.Resource.Registry().Register(&resource.Descriptor{
		Group: "example.com", Version: "v1", Resource: "widgets", Columns: resource.FallbackColumns,
		LoadPlan: &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}},
	}))
	testza.AssertTrue(t, plans.Plan("c", gvr).IsDefault(), "plans are cached until a refresh")
	hub.Emit("plugins:loaded", nil)
	realtimetest.Eventually(t, "the new plan", func() bool { return !plans.Plan("c", gvr).IsDefault() })
	realtimetest.Eventually(t, "every context announced", func() bool { return changed.has("") })
}
