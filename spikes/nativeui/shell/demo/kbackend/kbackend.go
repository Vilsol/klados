// Package kbackend is the shell's Backend over klados' services in
// process (spikes/nativeui/core boots them against the fake cluster):
// the cluster service for contexts, connections and namespaces, the
// resource service for descriptors and discovery, config.json and
// session.json through klados' own config and session packages.
package kbackend

import (
	"fmt"
	"path/filepath"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// Backend implements shell.Backend.
type Backend struct {
	E *core.Engine
}

// ExtraContexts is core.Options.Kubeconfigs for the shell demo: a second
// file defining the fake context's name again (so two contexts share a
// name and show "name · file") plus a twin, both at the fake cluster, and
// a context whose server refuses connections.
func ExtraContexts(dir, url string) ([]string, error) {
	twin := filepath.Join(dir, "staging.yaml")
	if err := synthetic.WriteTwinKubeconfig(twin, core.FakeContext, url); err != nil {
		return nil, err
	}
	off := filepath.Join(dir, "offline.yaml")
	if err := synthetic.WriteKubeconfig(off, "offline-cluster", "http://127.0.0.1:1"); err != nil {
		return nil, err
	}
	return []string{twin, off}, nil
}

// Contexts lists the kubeconfig contexts.
func (b Backend) Contexts() []shell.ContextInfo {
	var out []shell.ContextInfo
	for _, c := range b.E.Deps().Cluster.ListContexts() {
		out = append(out, shell.ContextInfo{
			ID: string(c.ID), Name: c.Name, DisplayName: c.DisplayName, Cluster: c.Cluster,
			User: c.User, Namespace: c.Namespace, SourcePath: c.SourcePath,
		})
	}
	return out
}

// Connect connects and activates (activation starts discovery), as
// opening a cluster in the app does.
func (b Backend) Connect(id string) error {
	cs := b.E.Deps().Cluster
	if err := cs.Connect(id); err != nil {
		return err
	}
	return cs.Activate(id)
}

// Namespaces lists the context's namespaces.
func (b Backend) Namespaces(id string) ([]string, error) {
	return b.E.Deps().Cluster.ListNamespaces(id)
}

// Kinds are the descriptors plus the discovered kinds, and the served set.
func (b Backend) Kinds(id string) (map[string]shell.Kind, map[string]bool, error) {
	rs := b.E.Deps().Resource
	kinds := map[string]shell.Kind{}
	for _, d := range rs.GetDescriptors() {
		gvr := d.GVR()
		kinds[gvr] = shell.Kind{GVR: gvr, Kind: d.Kind, ClusterScoped: d.ClusterScoped, GroupLabel: d.GroupLabel, Described: true}
	}
	api, err := rs.ListAPIResources(id)
	if err != nil {
		return nil, nil, fmt.Errorf("discovery: %w", err)
	}
	served := map[string]bool{}
	for _, r := range api {
		served[r.GVR] = true
		if k, ok := kinds[r.GVR]; ok {
			if k.Kind == "" {
				k.Kind = r.Kind
				kinds[r.GVR] = k
			}
			continue
		}
		kinds[r.GVR] = shell.Kind{GVR: r.GVR, Kind: r.Kind, ClusterScoped: !r.Namespaced}
	}
	for gvr, k := range kinds {
		if k.GroupLabel != "" {
			served[gvr] = true
		}
	}
	return kinds, served, nil
}

// ActiveNamespace is session.json's namespace for the context.
func (b Backend) ActiveNamespace(id string) string {
	return b.E.Deps().Cluster.GetActiveNamespace(id)
}

// SetActiveNamespace remembers one namespace ("" all), as SwitchNamespace.
func (b Backend) SetActiveNamespace(id, ns string) error {
	return b.E.Deps().Cluster.SwitchNamespace(id, ns)
}

// Prefs reads config.json.
func (b Backend) Prefs() (shell.Prefs, error) {
	c := b.E.Config()
	snap, err := c.Snapshot()
	if err != nil {
		return shell.Prefs{}, err
	}
	p := shell.Prefs{
		Theme: snap.Theme, FontSize: snap.FontSize, CompactRows: snap.CompactRows, ReadOnly: snap.ReadOnly,
		AccentColor: snap.AccentColor, StartupBehavior: snap.StartupBehavior, StartupCluster: snap.StartupCluster,
		TerminalWebGL: snap.TerminalWebGL, FullSweep: snap.Realtime.Loading.FullSweep,
		VolumeImage: snap.VolumeBrowser.Image, Keybindings: snap.Keybindings,
	}
	if mf := snap.Realtime.Loading.MetadataFirst; mf != nil {
		p.MetadataFirst = *mf
	}
	if d := snap.VolumeBrowser.ActiveDeadlineSeconds; d != nil {
		p.VolumeDeadline = int(*d)
	}
	return p, nil
}

// SetPrefs writes config.json (config.Update saves the file).
func (b Backend) SetPrefs(p shell.Prefs) error {
	return b.E.Config().Update(func(c *config.Config) {
		c.Theme, c.FontSize, c.CompactRows, c.ReadOnly = p.Theme, p.FontSize, p.CompactRows, p.ReadOnly
		c.AccentColor, c.StartupBehavior, c.StartupCluster = p.AccentColor, p.StartupBehavior, p.StartupCluster
		c.TerminalWebGL = p.TerminalWebGL
		mf := p.MetadataFirst
		c.Realtime.Loading.MetadataFirst = &mf
		c.Realtime.Loading.FullSweep = p.FullSweep
		c.VolumeBrowser.Image = p.VolumeImage
		d := int64(p.VolumeDeadline)
		c.VolumeBrowser.ActiveDeadlineSeconds = &d
		c.Keybindings = p.Keybindings
	})
}

// UI reads session.json.
func (b Backend) UI() (shell.UIState, error) {
	var ui shell.UIState
	b.E.Session().Read(func(s *session.Session) {
		for _, t := range s.OpenTabs {
			ui.Tabs = append(ui.Tabs, shell.TabState{Context: t.ClusterContext, GVR: t.GVR, Namespace: t.Namespace, Name: t.Name})
		}
		ui.ActiveTab, ui.SidebarCollapsed, ui.SidebarWidth = s.ActiveTab, s.SidebarCollapsed, s.SidebarWidth
		ui.TerminalFontSize, ui.LastContext = s.TerminalFontSize, s.LastActiveContext
		ui.Window = shell.Geometry{X: s.Window.X, Y: s.Window.Y, W: s.Window.Width, H: s.Window.Height}
	})
	return ui, nil
}

// SaveUI writes session.json: the sidebar through AppService (SaveUIState, the
// RPC the frontend calls), the tabs, the window and the last context directly
// (no RPC writes them today).
func (b Backend) SaveUI(ui shell.UIState) error {
	tabs := make([]session.TabState, len(ui.Tabs))
	for i, t := range ui.Tabs {
		tabs[i] = session.TabState{ClusterContext: t.Context, GVR: t.GVR, Namespace: t.Namespace, Name: t.Name}
	}
	app := b.E.Deps().App
	app.SaveUIState(ui.SidebarCollapsed, ui.TerminalFontSize, ui.SidebarWidth)
	b.E.Session().Update(func(s *session.Session) {
		s.OpenTabs, s.ActiveTab = tabs, ui.ActiveTab
		s.Window = session.WindowState{X: ui.Window.X, Y: ui.Window.Y, Width: ui.Window.W, Height: ui.Window.H}
	})
	if ui.LastContext != "" {
		return app.SetLastActiveContext(ui.LastContext)
	}
	return nil
}

// Flush writes session.json now (it is debounced by 500 ms).
func (b Backend) Flush() error { return b.E.Session().Save() }

var _ shell.Backend = Backend{}
