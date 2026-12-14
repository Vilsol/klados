package plugin

import (
	"maps"
	"slices"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
)

// RenderPlugin is the render type of a plugin list column: the frontend
// renders it with the plugin's component.
const RenderPlugin resource.RenderType = "plugin"

func toListColumnEntry(pluginName string, lc types.ListColumn) ListColumnEntry {
	e := ListColumnEntry{
		PluginName: pluginName,
		GVR:        lc.Gvr,
		ID:         lc.Id,
		ColumnID:   PluginColumnID(pluginName, lc.Id),
		Label:      lc.Label,
		Component:  lc.Component,
		Expr:       PluginsField + "." + PluginKey(pluginName),
		Inputs:     maps.Clone(map[string]string(lc.Inputs)),
	}
	if lc.Expr != nil && *lc.Expr != "" {
		e.Expr = *lc.Expr
	}
	if lc.SortExpr != nil {
		e.SortExpr = *lc.SortExpr
	}
	if lc.NeedsObject != nil {
		e.NeedsObject = *lc.NeedsObject
	}
	if lc.Width != nil {
		e.Width = *lc.Width
	}
	return e
}

// Column is the entry as a descriptor column of the realtime Projector's set.
func (e ListColumnEntry) Column() resource.Column {
	return resource.Column{
		ID:         e.ColumnID,
		Name:       e.Label,
		Expr:       e.Expr,
		RenderType: RenderPlugin,
		Width:      e.Width,
		SortExpr:   e.SortExpr,
		Inputs:     maps.Clone(e.Inputs),
	}
}

// MergeDescriptor is the descriptor the realtime Projector uses for gvr: the
// columns of an active plugin descriptor for gvr replace the built-in ones and
// its overview fields follow the built-in ones (as the frontend merges them),
// and every active plugin list column for gvr is appended. builtin may be nil.
// The result is a copy.
func (r *Registry) MergeDescriptor(gvr string, builtin *resource.Descriptor) *resource.Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out *resource.Descriptor
	if builtin != nil {
		c := *builtin
		out = &c
	}
	for _, p := range r.plugins {
		if p.Status != StatusActive {
			continue
		}
		for _, d := range p.Descriptors {
			if d.GVR() != gvr {
				continue
			}
			if out == nil {
				c := *d
				out = &c
			} else {
				out.Columns = d.Columns
				out.OverviewFields = append(slices.Clone(out.OverviewFields), d.OverviewFields...)
			}
		}
	}
	var extra []resource.Column
	for _, lc := range r.listColumns {
		if lc.GVR == gvr {
			extra = append(extra, lc.Column())
		}
	}
	if len(extra) == 0 {
		return out
	}
	if out == nil {
		out = &resource.Descriptor{Columns: slices.Clone(resource.FallbackColumns)}
	}
	out.Columns = append(slices.Clone(out.Columns), extra...)
	return out
}

// ColumnGVRs lists the GVRs the named plugin contributes columns or
// descriptors to.
func (r *Registry) ColumnGVRs(name string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	set := map[string]bool{}
	for _, lc := range r.listColumns {
		if lc.PluginName == name {
			set[lc.GVR] = true
		}
	}
	for _, p := range r.plugins {
		if p.Manifest.Name == name {
			for _, d := range p.Descriptors {
				set[d.GVR()] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(set))
}
