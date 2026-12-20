package shell

import (
	"sort"
	"strings"
)

// Kind is what the shell knows of a resource kind: from a klados
// descriptor (resource.Descriptor) or from discovery alone.
type Kind struct {
	GVR           string
	Kind          string
	ClusterScoped bool
	// GroupLabel is the descriptor's synthetic sidebar group ("Helm").
	GroupLabel string
	// Described is true for kinds with a descriptor (columns, actions);
	// discovered-only kinds get the fallback columns.
	Described bool
}

// SidebarGroups are the fixed groups of Sidebar.svelte, in order.
var SidebarGroups = []struct {
	Name string
	GVRs []string
}{
	{"Workloads", []string{"core.v1.pods", "apps.v1.deployments", "apps.v1.statefulsets", "apps.v1.daemonsets", "apps.v1.replicasets", "batch.v1.jobs", "batch.v1.cronjobs", "autoscaling.v2.horizontalpodautoscalers", "policy.v1.poddisruptionbudgets"}},
	{"Networking", []string{"core.v1.services", "networking.k8s.io.v1.ingresses", "networking.k8s.io.v1.networkpolicies", "networking.k8s.io.v1.ingressclasses", "discovery.k8s.io.v1.endpointslices"}},
	{"Config", []string{"core.v1.configmaps", "core.v1.secrets", "core.v1.resourcequotas", "core.v1.limitranges", "coordination.k8s.io.v1.leases"}},
	{"Storage", []string{"core.v1.persistentvolumeclaims", "core.v1.persistentvolumes", "storage.k8s.io.v1.storageclasses", "storage.k8s.io.v1.csidrivers"}},
	{"Cluster", []string{"core.v1.namespaces", "core.v1.nodes", "apiextensions.k8s.io.v1.customresourcedefinitions", "admissionregistration.k8s.io.v1.mutatingwebhookconfigurations", "admissionregistration.k8s.io.v1.validatingwebhookconfigurations", "scheduling.k8s.io.v1.priorityclasses", "node.k8s.io.v1.runtimeclasses"}},
	{"RBAC", []string{"core.v1.serviceaccounts", "rbac.authorization.k8s.io.v1.roles", "rbac.authorization.k8s.io.v1.clusterroles", "rbac.authorization.k8s.io.v1.rolebindings", "rbac.authorization.k8s.io.v1.clusterrolebindings"}},
}

// sidebarTitles are Sidebar.svelte's display names where they differ
// from the plural of the kind.
var sidebarTitles = map[string]string{
	"storage.k8s.io.v1.csidrivers":                                    "CSI Drivers",
	"apiextensions.k8s.io.v1.customresourcedefinitions":               "CRDs",
	"autoscaling.v2.horizontalpodautoscalers":                         "HPAs",
	"admissionregistration.k8s.io.v1.mutatingwebhookconfigurations":   "MutatingWebhookConfigs",
	"admissionregistration.k8s.io.v1.validatingwebhookconfigurations": "ValidatingWebhookConfigs",
}

// hiddenFromCustom are API groups Sidebar.svelte never lists under
// Custom Resources.
var hiddenFromCustom = []string{"core.v1.", "rbac.authorization.k8s.io.", "authorization.k8s.io.", "authentication.k8s.io.", "events.k8s.io."}

// SidebarItem is one entry.
type SidebarItem struct {
	GVR   string
	Title string
	// Enabled is false for a fixed entry the cluster does not serve.
	Enabled bool
}

// SidebarGroup is one collapsible group.
type SidebarGroup struct {
	Name  string
	Items []SidebarItem
}

// Title is the sidebar and tab label of a kind.
func (k Kind) Title() string {
	if t, ok := sidebarTitles[k.GVR]; ok {
		return t
	}
	if k.Kind != "" {
		return plural(k.Kind)
	}
	_, _, res := SplitGVR(k.GVR)
	return res
}

func plural(kind string) string {
	switch {
	case strings.HasSuffix(kind, "s"), strings.HasSuffix(kind, "x"):
		return kind + "es"
	case strings.HasSuffix(kind, "y") && !strings.HasSuffix(kind, "ey"):
		return kind[:len(kind)-1] + "ies"
	}
	return kind + "s"
}

// SplitGVR splits "networking.k8s.io.v1.ingresses" from the right, as
// klados' ParseGVR does; "core" is the empty group.
func SplitGVR(gvr string) (group, version, resource string) {
	i := strings.LastIndexByte(gvr, '.')
	if i < 0 {
		return "", "", gvr
	}
	resource = gvr[i+1:]
	rest := gvr[:i]
	j := strings.LastIndexByte(rest, '.')
	if j < 0 {
		return "", rest, resource
	}
	group, version = rest[:j], rest[j+1:]
	if group == "core" {
		group = ""
	}
	return group, version, resource
}

// BuildSidebar makes the tree: the fixed groups (an entry the cluster does
// not serve is disabled), then the descriptors' synthetic groups (Helm),
// then "Custom Resources" by API group. served is the discovered GVRs; nil
// means not yet known (everything enabled).
func BuildSidebar(kinds map[string]Kind, served map[string]bool) []SidebarGroup {
	fixed := map[string]bool{}
	var out []SidebarGroup
	for _, g := range SidebarGroups {
		sg := SidebarGroup{Name: g.Name}
		for _, gvr := range g.GVRs {
			fixed[gvr] = true
			k, ok := kinds[gvr]
			if !ok {
				k = Kind{GVR: gvr}
			}
			sg.Items = append(sg.Items, SidebarItem{GVR: gvr, Title: k.Title(), Enabled: served == nil || served[gvr]})
		}
		out = append(out, sg)
	}
	labelled := map[string][]SidebarItem{}
	custom := map[string][]SidebarItem{}
	for gvr, k := range kinds {
		if fixed[gvr] {
			continue
		}
		if k.GroupLabel != "" {
			labelled[k.GroupLabel] = append(labelled[k.GroupLabel], SidebarItem{GVR: gvr, Title: k.Title(), Enabled: true})
			continue
		}
		if served != nil && !served[gvr] {
			continue
		}
		if hidden(gvr) {
			continue
		}
		group, _, _ := SplitGVR(gvr)
		if group == "" || !strings.Contains(group, ".") {
			// Built-in API groups (apps, batch, ...) not in a fixed group.
			continue
		}
		custom[group] = append(custom[group], SidebarItem{GVR: gvr, Title: k.Title(), Enabled: true})
	}
	for _, name := range sortedKeys(labelled) {
		out = append(out, SidebarGroup{Name: name, Items: sortItems(labelled[name])})
	}
	if len(custom) > 0 {
		cr := SidebarGroup{Name: "Custom Resources"}
		for _, g := range sortedKeys(custom) {
			for _, it := range sortItems(custom[g]) {
				it.Title = it.Title + "  · " + g
				cr.Items = append(cr.Items, it)
			}
		}
		out = append(out, cr)
	}
	return out
}

func hidden(gvr string) bool {
	for _, p := range hiddenFromCustom {
		if strings.HasPrefix(gvr, p) {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func sortItems(it []SidebarItem) []SidebarItem {
	sort.Slice(it, func(i, j int) bool { return it[i].Title < it[j].Title })
	return it
}
