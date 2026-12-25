package detail

import (
	"cmp"
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/resource"
)

// Tab is one of an object's page.
type Tab struct {
	// ID is that of the panel in a descriptor's DetailPanels.
	ID, Label string
	// Plugin is whose template of that ID the tab is, ui.App for klados' own; ""
	// for a tab that the window makes itself.
	Plugin string
	// Template is the ID of that template, if it is not the ID.
	Template string
	// Depends: only the open template says whether the tab is there, and what it
	// is called.
	Depends bool
}

// TemplateID is that of the template that the tab is.
func (t Tab) TemplateID() string { return cmp.Or(t.Template, t.ID) }

const (
	Overview = "overview"
	Events   = "events"
	Related  = "related"
	YAML     = "yaml"
	Drift    = "drift"
	Logs     = "logs"
	// AggregateLogs are those of the pods of a workload.
	AggregateLogs = "aggregate-logs"
	Terminal      = "terminal"
	Metrics       = "metrics"
)

// labels are the tabs that the window draws itself.
var labels = map[string]string{Events: "Events", Related: "Related", YAML: "YAML", Drift: "Drift", Logs: "Logs", AggregateLogs: "Logs", Terminal: "Terminal", Metrics: "Metrics"}

// IsLogs says whether a tab is one with logs.
func IsLogs(id string) bool { return id == Logs || id == AggregateLogs }

// LogsOf is the tab with the logs of the objects of a kind, "" for one without.
func LogsOf(gvr string) string {
	switch gvr {
	case "core.v1.pods":
		return Logs
	case "apps.v1.deployments", "apps.v1.statefulsets", "apps.v1.daemonsets", "apps.v1.replicasets", "batch.v1.jobs", "batch.v1.cronjobs":
		return AggregateLogs
	}
	return ""
}

// Tabs are those of a kind, in the order of its descriptor, and drift, which the
// web app has for custom kinds only; what klados makes itself has its YAML instead. Labels, containers and metadata are parts
// of the overview, a template. A panel that is neither the window's nor a
// template is left out; the web app has it.
func Tabs(d *resource.Descriptor) []Tab {
	if d.Group == "" && d.Resource == "events" {
		return []Tab{{ID: Overview, Label: "Details"}, {ID: YAML, Label: labels[YAML]}} // as in the web app's drawer
	}
	var out []Tab
	panels := d.DetailPanels
	switch {
	case d.IsVirtual:
		panels = append(slices.Clone(panels), YAML)
	case len(panels) > 0 && !slices.Contains(panels, Drift) && !slices.Contains(d.Without, Drift):
		panels = append(slices.Clone(panels), Drift)
	}
	for _, id := range panels {
		if label, ok := labels[id]; ok {
			out = append(out, Tab{ID: id, Label: label})
		} else if label := templateLabel(id); label != "" {
			out = append(out, Tab{ID: id, Label: label, Plugin: ui.App})
		}
	}
	if len(out) == 0 {
		// The web app has no page for such a kind.
		out = append(out, Tab{ID: YAML, Label: labels[YAML]})
	}
	return out
}

// templateLabel is that of klados' own template, "" if there is none.
func templateLabel(id string) string {
	slots := builtin.Set().Slots
	i := slices.IndexFunc(slots, func(s ui.Slot) bool { return s.Slot == "detailTab" && s.ID == id })
	if i < 0 {
		return ""
	}
	return slots[i].Label
}
