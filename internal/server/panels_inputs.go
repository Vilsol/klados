package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
)

// newPanelManager is the panel manager over the services and the realtime
// engine. It has everything from what klados knows already: a panel makes no
// call to a cluster of its own.
func newPanelManager(ctx context.Context, hub *Hub, deps Deps, caps Capabilities) *panel.Manager {
	return panel.New(ctx, panel.Config{
		Plugins:  panelPlugins{deps.Plugin, hub},
		Clusters: newPanelClusters(hub, deps.App, deps.Realtime.Info, caps),
		Outputs:  deps.Plugin.Enrichment(),
		Objects:  deps.Realtime.Objects,
		Views:    deps.Realtime.Views,

		Functions: deps.Plugin.Functions(),
		Metrics:   deps.Metrics,

		Descriptors: panelDescriptors{deps.Realtime},
		Rights:      func(id string) ui.Rights { return deps.App.Rights(id) },
	})
}

type panelDescriptors struct{ rt *Realtime }

func (d panelDescriptors) Descriptor(gvr string) *resource.Descriptor { return d.rt.Descriptor(gvr) }

func (d panelDescriptors) OnColumnsChanged(fn func(gvr string)) (cancel func()) {
	return d.rt.Columns.OnColumnsChanged(fn)
}

func (d panelDescriptors) Require(gvr string, ids []string) (release func(), err error) {
	return d.rt.Columns.Require(gvr, ids)
}

// panelPlugins are the plugins, and klados' own panels as one more, ui.App,
// which reads whatever the user may and is always there, also in a klados
// without plugins.
type panelPlugins struct {
	*services.PluginService
	hub *Hub
}

// list is what the gate goes by. ui.App comes first, so that nothing on disk
// can stand in its place.
func (p panelPlugins) list() []plugin.PluginInfo {
	own := plugin.PluginInfo{Name: ui.App, Status: string(plugin.StatusActive), UI: builtin.Set()}
	return append([]plugin.PluginInfo{own}, p.ListPlugins()...)
}

func (p panelPlugins) Plugin(name string) (panel.Plugin, bool) {
	if name == ui.App {
		return panel.Plugin{UI: builtin.Set(), Allows: builtin.Allows, Functions: builtin.Functions, Metrics: true, Enriches: func(string) bool { return false }}, true
	}
	m, set, ok := p.ActivePlugin(name)
	if !ok {
		return panel.Plugin{}, false
	}
	allows, functions := ui.ManifestPermissions(m), map[string]types.DataFunction{}
	var defaults map[string]any
	if m.Extensions != nil {
		if m.Extensions.Settings != nil {
			defaults = services.SettingDefaults(m.Extensions.Settings.Schema)
		}
		for _, f := range m.Extensions.Data {
			functions[f.Name] = f
		}
	}
	return panel.Plugin{Version: m.Version, UI: set, Allows: allows, Metrics: m.Permissions != nil && m.Permissions.Metrics != nil && *m.Permissions.Metrics, Functions: functions, SettingDefaults: defaults, Enriches: func(gvr string) bool {
		return m.Extensions != nil && m.Extensions.Enrichers != nil && slices.Contains(m.Extensions.Enrichers.Gvrs, gvr) && allows(gvr, "get")
	}}, true
}

func (p panelPlugins) Settings(name string) (map[string]any, []string) {
	_, set, _ := p.ActivePlugin(name)
	return p.ShownSettings(name, set)
}

func (p panelPlugins) WatchSettings(_ string, fn func()) func() {
	return p.hub.On("plugin:settings", func([]byte) { fn() })
}

func (p panelPlugins) Warn(name, text string) { p.WarnPlugin(name, text) }

// panelClusters is panel.Clusters from what the cluster Manager keeps, and the
// last health it published for each connected context.
type panelClusters struct {
	hub  *Hub
	app  *services.AppService
	mgr  *cluster.Manager
	info *cluster.RealtimeInfo
	caps Capabilities

	mu     sync.Mutex
	health map[string]map[string]any
	stop   map[string]func()
}

func newPanelClusters(hub *Hub, app *services.AppService, info *cluster.RealtimeInfo, caps Capabilities) *panelClusters {
	c := &panelClusters{hub: hub, app: app, mgr: app.ClusterManager(), info: info, caps: caps, health: map[string]map[string]any{}, stop: map[string]func(){}}
	c.mgr.OnConnect(c.followHealth)
	c.mgr.OnDisconnect(c.followHealth)
	for _, kc := range c.mgr.ListContexts() {
		c.followHealth(string(kc.ID))
	}
	return c
}

// followHealth goes by the connection there is now: the hooks of a connect and
// a disconnect at the same moment run in either order.
func (c *panelClusters) followHealth(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.mgr.GetConnection(id)
	switch stop := c.stop[id]; {
	case err != nil && stop != nil:
		stop()
		delete(c.stop, id)
		delete(c.health, id)
	case err == nil && stop == nil:
		c.stop[id] = c.hub.On(healthTopic(id), func(payload []byte) { c.noteHealth(id, payload) })
	}
}

func (c *panelClusters) noteHealth(id string, payload []byte) {
	var h cluster.ClusterHealth
	if json.Unmarshal(payload, &h) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop[id] != nil {
		components := make([]any, len(h.Components))
		for i, m := range h.Components {
			components[i] = map[string]any{"name": m.Name, "state": healthWord(m.Status), "message": m.Message}
		}
		c.health[id] = map[string]any{"livez": healthWord(h.APIServer.Livez), "readyz": healthWord(h.APIServer.Readyz), "healthz": healthWord(h.APIServer.Healthz), "components": components}
	}
}

func healthTopic(id string) string { return "cluster:" + id + ":health" }

// healthWord is one of toneOf's (docs/PLUGIN_UI.md 5.3).
func healthWord(h cluster.HealthStatus) string {
	switch h {
	case cluster.HealthOK:
		return "healthy"
	case cluster.HealthDegraded:
		return "degraded"
	}
	return "unknown"
}

func (c *panelClusters) Facts(id string) panel.Facts {
	kc, _ := c.mgr.LookupContext(cluster.ContextID(id))
	f := panel.Facts{
		Name: c.mgr.DisplayName(id), ReadOnly: c.app.ReadOnly(id), Version: kc.ServerVersion,
		Capabilities: []string{"exec"},
	}
	if c.caps.PortForwarding {
		f.Capabilities = append(f.Capabilities, "portForward")
	}
	metrics := c.mgr.GetMetricsCapability(id)
	if metrics.HasMetricsServer {
		f.Capabilities = append(f.Capabilities, "metricsServer")
	}
	if metrics.HasPrometheus {
		f.Capabilities = append(f.Capabilities, "prometheus")
	}
	f.Measuring = !c.mgr.MetricsKnown(id)
	c.mu.Lock()
	f.Health = c.health[id]
	c.mu.Unlock()
	switch status, p := c.mgr.ConnectionState(id); {
	case p == nil:
	case status != cluster.StatusConnected:
		f.Trouble = (&cluster.UnavailableError{Context: cluster.ContextID(id), Cluster: f.Name, Problem: *p}).Error()
	case p.Kind == cluster.ProblemUnauthorized:
		f.Trouble = fmt.Sprintf("cluster %q refuses the login: %s", f.Name, p.Message)
	}
	return f
}

func (c *panelClusters) Watch(id string, fn func()) func() {
	poke := func([]byte) { fn() }
	cancels := []func(){c.info.OnChange(func(context string) {
		if context == id {
			fn()
		}
	}), c.hub.On(healthTopic(id), func(payload []byte) {
		// The Hub's handlers run in any order, and fn has the health read.
		c.noteHealth(id, payload)
		fn()
	})}
	for _, topic := range []string{
		"status:" + id + ":connection", "status:" + id + ":problem", "metadata:" + id + ":cluster", "metrics:" + id + ":capabilities",
		"config:updated", "kubeconfigs:updated", "cluster:" + id + ":permissions",
	} {
		cancels = append(cancels, c.hub.On(topic, poke))
	}
	return func() {
		for _, cancel := range cancels {
			cancel()
		}
	}
}

func (c *panelClusters) Kinds(id string) ui.Kinds {
	served := c.info.Resources(id)
	if len(served) == 0 {
		return nil
	}
	return panelKinds{c.info, id, served}
}

// panelKinds is what discovery found on a cluster.
type panelKinds struct {
	info    *cluster.RealtimeInfo
	context string
	served  []cluster.APIResource
}

func (k panelKinds) Resolve(group, kind string) (string, bool) {
	if group == "core" {
		group = ""
	}
	for _, r := range k.served {
		if r.Kind != kind {
			continue
		}
		if g, err := resource.ParseGVR(r.GVR); err == nil && g.Group == group {
			return r.GVR, true
		}
	}
	return "", false
}

// Served also takes a kind of a group whose discovery failed: that it is not
// served is not known.
func (k panelKinds) Served(gvr string) bool {
	return slices.ContainsFunc(k.served, func(r cluster.APIResource) bool { return r.GVR == gvr }) || !k.info.Discovered(k.context, gvr)
}

func (k panelKinds) Kind(gvr string) string {
	if i := slices.IndexFunc(k.served, func(r cluster.APIResource) bool { return r.GVR == gvr }); i >= 0 {
		return k.served[i].Kind
	}
	return ""
}

func (k panelKinds) ClusterScoped(gvr string) bool {
	return slices.ContainsFunc(k.served, func(r cluster.APIResource) bool { return r.GVR == gvr && !r.Namespaced })
}
