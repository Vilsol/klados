package server

import (
	"context"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

// G3. Panels opened while their plugin reloads, disables and enables: no data
// race, no panel left open for a plugin that is gone, no lock taken twice.
func TestReviewPanelsOpenedWhileThePluginReloads(t *testing.T) {
	installPanelPlugin(t)
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(func() { cancel(); deps.Shutdown() })
	mgr := deps.App.ClusterManager()
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	fake := realtimetest.NewPanels()
	g := gatePanels(ctx, hub, fake, mgr, deps.Plugin.ListPlugins)
	req := realtime.PanelRequest{Plugin: "panel-test", Slot: "detailTab", TemplateID: "node-info", Context: "kpanel00001",
		Target: &realtime.PanelTarget{GVR: "core.v1.nodes", Name: "worker-a"}, Caps: realtime.RendererCaps{Model: "model/1.0"}}
	stop := make(chan struct{})
	done := make(chan struct{})
	var open []realtime.Panel
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if p, err := g.Open(ctx, req, func() {}); err == nil {
				open = append(open, p)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	for range 15 {
		testza.AssertNoError(t, deps.Plugin.ReloadPlugin("panel-test"))
		testza.AssertNoError(t, deps.Plugin.DisablePlugin("panel-test"))
		testza.AssertNoError(t, deps.Plugin.EnablePlugin("panel-test"))
	}
	testza.AssertNoError(t, deps.Plugin.DisablePlugin("panel-test"))
	close(stop)
	<-done
	realtimetest.Eventually(t, "every open panel ended", func() bool {
		for _, p := range open {
			if p.Current().Ended == nil {
				return false
			}
		}
		return true
	})
	t.Logf("%d panels opened", len(open))
	for _, p := range open {
		p.Close()
	}
	testza.AssertEqual(t, 0, len(g.snapshot()))
	testza.AssertEqual(t, 0, len(fake.Keys()))
}

// G2, wired as the server wires it: what the plugin service announces when a
// Wasm module degrades is plugin:error (services/plugin.go, initPluginRuntime).
func TestReviewDegradedPluginEndsItsOpenPanels(t *testing.T) {
	_, fake, _, plugins := gateFixture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := NewHub(ctx)
	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, ctx)
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	g := gatePanels(ctx, hub, fake, mgr, plugins.get)
	p, err := g.Open(ctx, nodeTab("p", "kpanel00001"), func() {})
	testza.AssertNoError(t, err)
	plugins.setStatus("p", plugin.StatusErrored)
	hub.Emit("plugin:error", map[string]string{"name": "p", "error": "trap"})
	time.Sleep(time.Second)
	_, err = g.Open(ctx, nodeTab("p", "kpanel00001"), func() {})
	t.Logf("a new panel: %v; the open one ended: %v", err, p.Current().Ended)
	testza.AssertNotNil(t, p.Current().Ended)
}
