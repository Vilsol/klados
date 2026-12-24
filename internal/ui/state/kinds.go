package state

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/backend"
)

// Group is a titled part of the sidebar with fixed kinds.
type Group struct {
	Name  string
	Kinds []SidebarKind
}

// SidebarKind is a kind the sidebar links to.
type SidebarKind struct {
	GVR   string
	Label string
	// Available is false for a kind that the cluster is known not to serve:
	// shown, and no link.
	Available bool
}

// Node is a part of the tree of custom resources: an API group, or the end of
// a name that several groups share.
type Node struct {
	// Label is Suffix without that of the node above.
	Label  string
	Suffix string
	// Children come before Kinds.
	Children []Node
	Kinds    []SidebarKind
}

// The groups, their order and the labels are those of
// frontend/src/lib/components/Sidebar.svelte (TestSidebar_IsTheWebApps); the
// tree is that of frontend/src/lib/utils/crdTree.ts.
var sidebar = []struct {
	name  string
	kinds [][2]string
}{
	{"Workloads", [][2]string{
		{"core.v1.pods", "Pods"},
		{"apps.v1.deployments", "Deployments"},
		{"apps.v1.statefulsets", "StatefulSets"},
		{"apps.v1.daemonsets", "DaemonSets"},
		{"apps.v1.replicasets", "ReplicaSets"},
		{"batch.v1.jobs", "Jobs"},
		{"batch.v1.cronjobs", "CronJobs"},
		{"autoscaling.v2.horizontalpodautoscalers", "HPAs"},
		{"policy.v1.poddisruptionbudgets", "PodDisruptionBudgets"},
	}},
	{"Networking", [][2]string{
		{"core.v1.services", "Services"},
		{"networking.k8s.io.v1.ingresses", "Ingresses"},
		{"networking.k8s.io.v1.networkpolicies", "NetworkPolicies"},
		{"networking.k8s.io.v1.ingressclasses", "IngressClasses"},
		{"discovery.k8s.io.v1.endpointslices", "EndpointSlices"},
	}},
	{"Config", [][2]string{
		{"core.v1.configmaps", "ConfigMaps"},
		{"core.v1.secrets", "Secrets"},
		{"core.v1.resourcequotas", "ResourceQuotas"},
		{"core.v1.limitranges", "LimitRanges"},
		{"coordination.k8s.io.v1.leases", "Leases"},
	}},
	{"Storage", [][2]string{
		{"core.v1.persistentvolumeclaims", "PersistentVolumeClaims"},
		{"core.v1.persistentvolumes", "PersistentVolumes"},
		{"storage.k8s.io.v1.storageclasses", "StorageClasses"},
		{"storage.k8s.io.v1.csidrivers", "CSI Drivers"},
	}},
	{"Cluster", [][2]string{
		{"core.v1.namespaces", "Namespaces"},
		{"core.v1.nodes", "Nodes"},
		{"apiextensions.k8s.io.v1.customresourcedefinitions", "CRDs"},
		{"admissionregistration.k8s.io.v1.mutatingwebhookconfigurations", "MutatingWebhookConfigs"},
		{"admissionregistration.k8s.io.v1.validatingwebhookconfigurations", "ValidatingWebhookConfigs"},
		{"scheduling.k8s.io.v1.priorityclasses", "PriorityClasses"},
		{"node.k8s.io.v1.runtimeclasses", "RuntimeClasses"},
	}},
	{"RBAC", [][2]string{
		{"core.v1.serviceaccounts", "ServiceAccounts"},
		{"rbac.authorization.k8s.io.v1.roles", "Roles"},
		{"rbac.authorization.k8s.io.v1.clusterroles", "ClusterRoles"},
		{"rbac.authorization.k8s.io.v1.rolebindings", "RoleBindings"},
		{"rbac.authorization.k8s.io.v1.clusterrolebindings", "ClusterRoleBindings"},
	}},
}

// internal are the kinds the sidebar has no place for: those that only klados
// or a controller has a use for, and events, which have a page.
var internal = []string{"core.v1.", "rbac.authorization.k8s.io.", "authorization.k8s.io.", "authentication.k8s.io.", "events.k8s.io."}

// groups are the fixed groups. While kinds is empty, before discovery, every
// kind counts as available, so the sidebar does not flash.
func groups(kinds []backend.Kind) []Group {
	served := map[string]bool{}
	for _, k := range kinds {
		served[k.GVR] = true
	}
	out := make([]Group, len(sidebar))
	for i, g := range sidebar {
		out[i].Name = g.name
		for _, k := range g.kinds {
			out[i].Kinds = append(out[i].Kinds, SidebarKind{GVR: k[0], Label: k[1], Available: len(kinds) == 0 || served[k[0]]})
		}
	}
	return out
}

// customResources is the tree of every kind that has a list and is in no fixed
// group.
func customResources(kinds []backend.Kind) []Node {
	fixed := map[string]bool{}
	for _, g := range sidebar {
		for _, k := range g.kinds {
			fixed[k[0]] = true
		}
	}
	root := &trie{}
	for _, k := range kinds {
		if k.Unlisted || fixed[k.GVR] || slices.ContainsFunc(internal, func(p string) bool { return strings.HasPrefix(k.GVR, p) }) {
			continue
		}
		parts := strings.Split(k.GVR, ".")
		if len(parts) < 3 {
			continue
		}
		at := root
		for _, segment := range slices.Backward(parts[:len(parts)-2]) {
			at = at.child(segment)
		}
		at.kinds = append(at.kinds, SidebarKind{GVR: k.GVR, Label: k.Kind, Available: true})
	}

	// "com" alone says nothing: its children take its place, under both names.
	var out []Node
	for _, n := range root.nodes("") {
		if strings.Contains(n.Label, ".") {
			out = append(out, n)
			continue
		}
		for _, c := range n.Children {
			c.Label += "." + n.Label
			out = append(out, c)
		}
		if len(n.Kinds) > 0 {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, byLabel)
	return out
}

// trie holds kinds by the segments of their API group, the last one first.
type trie struct {
	children map[string]*trie
	kinds    []SidebarKind
}

func (t *trie) child(segment string) *trie {
	if t.children == nil {
		t.children = map[string]*trie{}
	}
	if t.children[segment] == nil {
		t.children[segment] = &trie{}
	}
	return t.children[segment]
}

// nodes are the children of t as Nodes, one for a chain of segments that have
// nothing else in them.
func (t *trie) nodes(suffix string) []Node {
	var out []Node
	for label, c := range t.children {
		for len(c.kinds) == 0 && len(c.children) == 1 {
			for segment, only := range c.children {
				label, c = segment+"."+label, only
			}
		}
		n := Node{Label: label, Suffix: label, Kinds: slices.Clone(c.kinds)}
		if suffix != "" {
			n.Suffix += "." + suffix
		}
		n.Children = c.nodes(n.Suffix)
		slices.SortStableFunc(n.Kinds, func(a, b SidebarKind) int { return compare(a.Label, b.Label) })
		out = append(out, n)
	}
	slices.SortFunc(out, byLabel)
	return out
}

func byLabel(a, b Node) int {
	return cmp.Or(compare(a.Label, b.Label), strings.Compare(a.Suffix, b.Suffix))
}

// compare orders the names of kinds and API groups (ASCII letters, digits,
// "-" and ".") as the web app's localeCompare does: whatever their case, and
// lower case first between two that differ in nothing else.
func compare(a, b string) int {
	return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(b, a))
}
