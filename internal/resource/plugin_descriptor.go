package resource

import "slices"

// Fallback is the descriptor of a kind of which nothing is known but its name, as
// registry/index.ts has it.
func Fallback(gvr string) *Descriptor {
	group, version, res := splitGVR(gvr)
	return &Descriptor{
		Group: group, Version: version, Resource: res,
		Columns: FallbackColumns,
		OverviewFields: []OverviewField{
			{Label: "Namespace", Expr: "metadata.namespace", RenderType: RenderText},
			{Label: "Age", Expr: "metadata.creationTimestamp", RenderType: RenderAge},
		},
		DetailPanels: []string{"overview", "yaml"},
		Actions:      []Action{{Name: "delete", Label: "Delete"}},
	}
}

// WithPlugins is the descriptor of a kind that klados knows from the cluster alone,
// with those that plugins have for it; registry/index.ts does the same, and
// testdata/plugin_descriptors.json keeps the two alike. own is what discovery gives,
// nil when no cluster has said anything of the kind.
//
// Columns take the place of klados' own. Everything else adds to them: the tabs that
// a plugin names stand first, in its order, its overview fields last, of which one
// with the label of klados' takes its place. A plugin leaves tabs and actions of
// klados out by naming them in Without, but neither the YAML, which shows what an
// object really is, nor delete.
func WithPlugins(gvr string, own *Descriptor, plugins []*Descriptor) *Descriptor {
	known := own != nil
	if !known {
		own = Fallback(gvr)
	}
	out := *own
	var without []string
	out.DetailPanels, out.Actions, out.OverviewFields = nil, nil, nil
	for _, d := range plugins {
		if len(d.Columns) > 0 || d.KladosColumns {
			out.Plugin, out.KladosColumns = d.Plugin, d.KladosColumns
		}
		if len(d.Columns) > 0 {
			out.Columns = d.Columns
		}
		if out.Kind == "" {
			out.Kind = d.Kind
		}
		if !known {
			out.ClusterScoped = out.ClusterScoped || d.ClusterScoped
		}
		if out.LoadPlan == nil {
			out.LoadPlan = d.LoadPlan
		}
		out.DetailPanels = append(out.DetailPanels, d.DetailPanels...)
		out.OverviewFields = append(out.OverviewFields, d.OverviewFields...)
		without = append(without, d.Without...)
	}
	out.Without = without
	for _, p := range own.DetailPanels {
		if p == "yaml" || !slices.Contains(without, p) {
			out.DetailPanels = append(out.DetailPanels, p)
		}
	}
	out.DetailPanels = distinct(out.DetailPanels)
	out.OverviewFields = append(slices.DeleteFunc(slices.Clone(own.OverviewFields), func(f OverviewField) bool {
		return slices.ContainsFunc(out.OverviewFields, func(o OverviewField) bool { return o.Label == f.Label })
	}), out.OverviewFields...)
	out.Actions = slices.DeleteFunc(slices.Clone(own.Actions), func(a Action) bool { return a.Name != "delete" && slices.Contains(without, a.Name) })
	for _, d := range plugins {
		out.Actions = AddActions(out.Actions, d.Actions)
	}
	if out.ClusterScoped {
		out.Columns = slices.DeleteFunc(slices.Clone(out.Columns), func(c Column) bool { return c.Name == "Namespace" })
	}
	return &out
}

// AddActions is to with those of more that it lacks.
func AddActions(to, more []Action) []Action {
	to = slices.Clone(to)
	for _, a := range more {
		if !slices.ContainsFunc(to, func(o Action) bool { return o.Name == a.Name }) {
			to = append(to, a)
		}
	}
	return to
}

// AddPanels is to with those of more that it lacks.
func AddPanels(to, more []string) []string { return distinct(append(slices.Clone(to), more...)) }

func distinct(names []string) (out []string) {
	seen := map[string]bool{} // a plugin's list may be long
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
