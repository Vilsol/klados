package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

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

	testza.AssertNoError(t, deps.Config.UpdateClusterSettings("prod", config.ClusterSettingsPatch{
		MetadataFirst: config.Optional[bool]{Set: true, Value: new(false)},
	}))
	realtimetest.Eventually(t, "the cluster turns it off", func() bool { return plans.Plan("prod", "core.v1.pods").First == nil })
	realtimetest.Eventually(t, "the cluster announced", func() bool { return changed.has("prod") })
	testza.AssertNotNil(t, plans.Plan("dev", "core.v1.pods").First, "other clusters keep the global setting")

	testza.AssertNoError(t, deps.Config.UpdateClusterSettings("prod", config.ClusterSettingsPatch{MetadataFirst: config.Optional[bool]{Set: true}}))
	realtimetest.Eventually(t, "the cluster inherits again", func() bool { return plans.Plan("prod", "core.v1.pods").First != nil })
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
