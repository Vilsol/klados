package config

import (
	"maps"
	"slices"
)

type ResolvedPrefs struct {
	Theme       string `json:"theme"`
	AccentColor string `json:"accentColor"`
	FontSize    int    `json:"fontSize"`
	CompactRows bool   `json:"compactRows"`
	ReadOnly    bool   `json:"readOnly"`
	// HeldReadOnly: read-only because the context's name is held and its
	// parked settings are read-only (services.ConfigService.GetResolvedPrefs).
	HeldReadOnly         bool                       `json:"heldReadOnly,omitempty"`
	TerminalWebGL        bool                       `json:"terminalWebGL"`
	Metrics              *MetricsConfig             `json:"metrics,omitempty"`
	ColumnPrefs          map[string]*GVRColumnPrefs `json:"columnPrefs,omitempty"`
	UserColumns          map[string][]UserColumn    `json:"userColumns,omitempty"`
	FavoriteNS           []string                   `json:"favoriteNamespaces,omitempty"`
	Keybindings          map[string]string          `json:"keybindings,omitempty"`
	SavedFilters         map[string][]SavedFilter   `json:"savedFilters,omitempty"`
	VolumeBrowser        VolumeBrowserConfig        `json:"volumeBrowser"`
	ContainerStateColors *ContainerStateColors      `json:"containerStateColors,omitempty"`
}

func (c *Config) ResolveForCluster(ctxName string) ResolvedPrefs {
	c.mu.Lock()
	defer c.mu.Unlock()

	r := ResolvedPrefs{
		Theme:         c.Theme,
		AccentColor:   c.AccentColor,
		FontSize:      c.FontSize,
		CompactRows:   c.CompactRows,
		ReadOnly:      c.ReadOnly,
		TerminalWebGL: c.TerminalWebGL,
		ColumnPrefs:   copyColumnPrefs(c.ColumnPrefs),
		UserColumns:   copyUserColumns(c.Realtime.UserColumns),
		Keybindings:   copyStringMap(c.Keybindings),
		SavedFilters:  copySavedFilters(c.SavedFilters),
		VolumeBrowser: cloneVolumeBrowser(c.VolumeBrowser),
	}

	if c.ContainerStateColors != nil {
		cp := *c.ContainerStateColors
		r.ContainerStateColors = &cp
	}

	if m := c.Metrics[ctxName]; m != nil {
		cp := *m
		r.Metrics = &cp
	}

	if ctxName == "" {
		return r
	}

	cluster, ok := c.Clusters[ctxName]
	if !ok || cluster == nil {
		return r
	}

	if cluster.ReadOnly != nil {
		r.ReadOnly = *cluster.ReadOnly
	}
	if cluster.CompactRows != nil {
		r.CompactRows = *cluster.CompactRows
	}
	if cluster.AccentColor != nil {
		r.AccentColor = *cluster.AccentColor
	}
	if cluster.Metrics != nil {
		cp := *cluster.Metrics
		r.Metrics = &cp
	}
	if len(cluster.FavoriteNS) > 0 {
		ns := make([]string, len(cluster.FavoriteNS))
		copy(ns, cluster.FavoriteNS)
		r.FavoriteNS = ns
	}
	for gvr, prefs := range cluster.ColumnPrefs {
		if r.ColumnPrefs == nil {
			r.ColumnPrefs = make(map[string]*GVRColumnPrefs)
		}
		r.ColumnPrefs[gvr] = prefs.Clone()
	}
	if cluster.VolumeBrowser != nil {
		mergeVolumeBrowser(&r.VolumeBrowser, cluster.VolumeBrowser)
	}
	for gvr, filters := range cluster.SavedFilters {
		if r.SavedFilters == nil {
			r.SavedFilters = make(map[string][]SavedFilter)
		}
		r.SavedFilters[gvr] = append(r.SavedFilters[gvr], CloneSavedFilters(filters)...)
	}

	return r
}

func (p *GVRColumnPrefs) Clone() *GVRColumnPrefs {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Columns = maps.Clone(p.Columns)
	cp.Order = slices.Clone(p.Order)
	if p.Sort != nil {
		s := *p.Sort
		cp.Sort = &s
	}
	cp.Pinned = slices.Clone(p.Pinned)
	cp.KnownColumns = slices.Clone(p.KnownColumns)
	return &cp
}

func CloneSavedFilters(fs []SavedFilter) []SavedFilter {
	if fs == nil {
		return nil
	}
	out := make([]SavedFilter, len(fs))
	for i, f := range fs {
		out[i] = f
		out[i].Labels = copyStringMap(f.Labels)
		out[i].Annotations = copyStringMap(f.Annotations)
	}
	return out
}

func (p *ClusterPrefs) Clone() *ClusterPrefs {
	if p == nil {
		return nil
	}
	cp := *p
	cp.ReadOnly = cloneBoolPtr(p.ReadOnly)
	cp.CompactRows = cloneBoolPtr(p.CompactRows)
	cp.InsecureSkipTLSVerify = cloneBoolPtr(p.InsecureSkipTLSVerify)
	if p.AccentColor != nil {
		s := *p.AccentColor
		cp.AccentColor = &s
	}
	if p.DisplayName != nil {
		s := *p.DisplayName
		cp.DisplayName = &s
	}
	if p.Metrics != nil {
		m := *p.Metrics
		cp.Metrics = &m
	}
	cp.ColumnPrefs = copyColumnPrefs(p.ColumnPrefs)
	cp.FavoriteNS = slices.Clone(p.FavoriteNS)
	cp.SavedFilters = copySavedFilters(p.SavedFilters)
	if p.VolumeBrowser != nil {
		vb := cloneVolumeBrowser(*p.VolumeBrowser)
		cp.VolumeBrowser = &vb
	}
	if p.Realtime != nil {
		rt := *p.Realtime
		if rt.Loading != nil {
			l := *rt.Loading
			l.MetadataFirst = cloneBoolPtr(l.MetadataFirst)
			rt.Loading = &l
		}
		cp.Realtime = &rt
	}
	return &cp
}

func copyStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copySavedFilters(m map[string][]SavedFilter) map[string][]SavedFilter {
	if m == nil {
		return nil
	}
	out := make(map[string][]SavedFilter, len(m))
	for k, v := range m {
		out[k] = CloneSavedFilters(v)
	}
	return out
}

func cloneResourceReqs(r *ResourceReqs) *ResourceReqs {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Requests = copyStringMap(r.Requests)
	cp.Limits = copyStringMap(r.Limits)
	return &cp
}

func cloneTolerations(ts []map[string]any) []map[string]any {
	if ts == nil {
		return nil
	}
	out := make([]map[string]any, len(ts))
	for i, t := range ts {
		m := make(map[string]any, len(t))
		for k, vv := range t {
			m[k] = vv
		}
		out[i] = m
	}
	return out
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

func cloneVolumeBrowser(v VolumeBrowserConfig) VolumeBrowserConfig {
	out := v
	out.ReadOnly = cloneBoolPtr(v.ReadOnly)
	out.PromptBeforeSpawn = cloneBoolPtr(v.PromptBeforeSpawn)
	if v.ActiveDeadlineSeconds != nil {
		d := *v.ActiveDeadlineSeconds
		out.ActiveDeadlineSeconds = &d
	}
	out.Resources = cloneResourceReqs(v.Resources)
	out.NodeSelector = copyStringMap(v.NodeSelector)
	out.Tolerations = cloneTolerations(v.Tolerations)
	return out
}

// mergeVolumeBrowser applies non-zero fields from override onto dst.
// Pointer fields (ActiveDeadlineSeconds, Resources, ReadOnly, PromptBeforeSpawn) replace when non-nil.
// Scalar zero values fall through to preserve the global default.
func mergeVolumeBrowser(dst *VolumeBrowserConfig, override *VolumeBrowserConfig) {
	if override == nil {
		return
	}
	if override.Image != "" {
		dst.Image = override.Image
	}
	if override.MountPath != "" {
		dst.MountPath = override.MountPath
	}
	if override.ReadOnly != nil {
		dst.ReadOnly = cloneBoolPtr(override.ReadOnly)
	}
	if override.ActiveDeadlineSeconds != nil {
		d := *override.ActiveDeadlineSeconds
		dst.ActiveDeadlineSeconds = &d
	}
	if override.Resources != nil {
		dst.Resources = cloneResourceReqs(override.Resources)
	}
	if override.NodeSelector != nil {
		dst.NodeSelector = copyStringMap(override.NodeSelector)
	}
	if override.Tolerations != nil {
		dst.Tolerations = cloneTolerations(override.Tolerations)
	}
	if override.PromptBeforeSpawn != nil {
		dst.PromptBeforeSpawn = cloneBoolPtr(override.PromptBeforeSpawn)
	}
	if override.OrphanCleanupOnStartup != "" {
		dst.OrphanCleanupOnStartup = override.OrphanCleanupOnStartup
	}
}

func copyColumnPrefs(m map[string]*GVRColumnPrefs) map[string]*GVRColumnPrefs {
	if m == nil {
		return nil
	}
	out := make(map[string]*GVRColumnPrefs, len(m))
	for k, v := range m {
		out[k] = v.Clone()
	}
	return out
}
