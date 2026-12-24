package metrics

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/types"
)

// What cAdvisor (the kubelet's /metrics/cadvisor) reports for one pod:
//
//   - a series per container, with its name in the container label;
//   - the pod-level cgroup, the sum of the pod, with no container label;
//   - the pause container: container="POD" with Docker, no container label
//     but an image with containerd.
//
// Adding them up counts a pod twice, so usage is that of the named
// containers, as the metrics API and kubectl top have it. Where a runtime
// reports the pod level only (cri-dockerd, kubernetes/kubernetes#111077;
// sandboxed runtimes), that is the usage: the largest of the series without a
// container label, which the pause container never is.
//
// A scraper that reads the same cAdvisor twice, and a restarted container
// whose old series is still in the lookback window, give several series for
// one container: max keeps one. A CPU counter belongs to one cgroup (id), so
// the rates of the containers before and after a restart do add up.
const (
	namedContainers = `container!="", container!="POD"`
	podLevel        = `container=""`
)

func cpuRate(selector, containers string) string {
	return `rate(container_cpu_usage_seconds_total{` + selector + `, ` + containers + `}[5m])`
}

func memory(selector, containers string) string {
	return `container_memory_working_set_bytes{` + selector + `, ` + containers + `}`
}

// podCPU and podMemory are the usage of each pod the selector matches.
func podCPU(selector string) string {
	return `sum by (namespace, pod) (max by (namespace, pod, container, id) (` + cpuRate(selector, namedContainers) + `))` +
		` or max by (namespace, pod) (` + cpuRate(selector, podLevel) + `)`
}

func podMemory(selector string) string {
	return `sum by (namespace, pod) (max by (namespace, pod, container) (` + memory(selector, namedContainers) + `))` +
		` or max by (namespace, pod) (` + memory(selector, podLevel) + `)`
}

func workloadQueries() []MetricQuery {
	const pods = `namespace="{{namespace}}", pod=~"{{pods}}"`
	return []MetricQuery{
		{Name: "CPU Usage", Query: podCPU(pods), Unit: "cores", Source: "builtin"},
		{Name: "Memory Usage", Query: podMemory(pods), Unit: "bytes", Source: "builtin"},
	}
}

// node-exporter's series name their node in the node label (the prometheus
// chart), or only in instance: as the node's name (kube-prometheus) or as its
// address and port (kube-prometheus-stack). An idle CPU, one waiting for I/O
// and one taken by the hypervisor do no work for the node.
const (
	busyCPU = `mode!~"idle|iowait|steal"`
	thisCPU = `rate(node_cpu_seconds_total{` + busyCPU + `, node="{{name}}"}[5m])` +
		` or rate(node_cpu_seconds_total{` + busyCPU + `, node="", instance=~"{{instances}}"}[5m])`
)

func thisNode(metric string) string {
	return `max(` + metric + `{node="{{name}}"} or ` + metric + `{node="", instance=~"{{instances}}"})`
}

// throttled is the share of its CPU periods in which each container was held
// back by its limit; 0/0, no sample, for one that did not run.
func throttled(window string) string {
	ratio := func(by, containers string) string {
		const metric = `(rate(container_cpu_cfs_%speriods_total{namespace="{{namespace}}", pod="{{name}}", ` + "%s}[%s]))"
		return `max by (` + by + `) ` + fmt.Sprintf(metric, "throttled_", containers, window) +
			` / max by (` + by + `) ` + fmt.Sprintf(metric, "", containers, window)
	}
	return ratio("container", namedContainers) + ` or on() ` + ratio("pod", podLevel)
}

// ThrottledQuery finds when the pod was held back by a CPU limit for more
// than half of its time.
var ThrottledQuery = `(` + throttled("1m") + `) > 0.5`

// BuiltinQueries maps resource type keys to their PromQL query templates.
// Keys follow the pattern "group.version.resource" for primary queries,
// "group.version.resource:thresholds" for limit/request overlays,
// and "sparkline:group.version.resource" for list-view batch queries.
// PodVars, WorkloadVars and NodeVars fill them in.
var BuiltinQueries = map[string][]MetricQuery{
	"core.v1.pods": {
		{
			Name:     "CPU Usage",
			Query:    `sum by (container) (max by (container, id) (` + cpuRate(thisPod, namedContainers) + `))`,
			Fallback: `max by (pod) (` + cpuRate(thisPod, podLevel) + `)`,
			Unit:     "cores", Source: "builtin",
		},
		{
			Name:     "Memory Usage",
			Query:    `max by (container) (` + memory(thisPod, namedContainers) + `)`,
			Fallback: `max by (pod) (` + memory(thisPod, podLevel) + `)`,
			Unit:     "bytes", Source: "builtin",
		},
		{Name: "CPU Throttling", Query: throttled("5m"), Unit: "ratio", Source: "builtin"},
	},

	"core.v1.pods:thresholds": {
		{Name: "CPU Request", Query: `kube_pod_container_resource_requests{namespace="{{namespace}}", pod="{{name}}", resource="cpu"}`, Unit: "cores", Source: "builtin"},
		{Name: "CPU Limit", Query: `kube_pod_container_resource_limits{namespace="{{namespace}}", pod="{{name}}", resource="cpu"}`, Unit: "cores", Source: "builtin"},
		{Name: "Memory Request", Query: `kube_pod_container_resource_requests{namespace="{{namespace}}", pod="{{name}}", resource="memory"}`, Unit: "bytes", Source: "builtin"},
		{Name: "Memory Limit", Query: `kube_pod_container_resource_limits{namespace="{{namespace}}", pod="{{name}}", resource="memory"}`, Unit: "bytes", Source: "builtin"},
	},

	"core.v1.nodes": {
		{Name: "CPU Usage", Query: `label_replace(sum(max by (cpu, mode) (` + thisCPU + `)), "node", "{{name}}", "", "")`, Unit: "cores", Source: "builtin"},
		{Name: "Memory Usage", Query: `label_replace(` + thisNode("node_memory_MemTotal_bytes") + ` - ` + thisNode("node_memory_MemAvailable_bytes") + `, "node", "{{name}}", "", "")`, Unit: "bytes", Source: "builtin"},
	},

	"apps.v1.deployments":  workloadQueries(),
	"apps.v1.statefulsets": workloadQueries(),
	"apps.v1.daemonsets":   workloadQueries(),

	"namespace": {
		{Name: "CPU Usage", Query: `sum(` + podCPU(`namespace="{{namespace}}"`) + `)`, Unit: "cores", Source: "builtin"},
		{Name: "Memory Usage", Query: `sum(` + podMemory(`namespace="{{namespace}}"`) + `)`, Unit: "bytes", Source: "builtin"},
	},

	"sparkline:core.v1.pods": {
		{Name: "CPU", Query: podCPU(listedPods), Unit: "cores", Source: "builtin"},
		{Name: "Memory", Query: podMemory(listedPods), Unit: "bytes", Source: "builtin"},
	},

	// The same of some pods, which RowVars name.
	"rows:core.v1.pods": {
		{Name: "CPU", Query: podCPU(namedPods), Unit: "cores", Source: "builtin"},
		{Name: "Memory", Query: podMemory(namedPods), Unit: "bytes", Source: "builtin"},
	},

	// NodeOf reads the node from the labels.
	"sparkline:core.v1.nodes": {
		{Name: "CPU", Query: `sum by (node, instance) (max by (node, instance, cpu, mode) (rate(node_cpu_seconds_total{` + busyCPU + `}[5m])))`, Unit: "cores", Source: "builtin"},
		{Name: "Memory", Query: `max by (node, instance) (node_memory_MemTotal_bytes) - max by (node, instance) (node_memory_MemAvailable_bytes)`, Unit: "bytes", Source: "builtin"},
	},
}

const (
	thisPod = `namespace="{{namespace}}", pod="{{name}}"`
	// Every named namespace when {{namespaces}} is ".+".
	listedPods = `namespace=~"{{namespaces}}"`
	namedPods  = `namespace=~"{{namespaces}}", pod=~"{{pods}}"`
)

// PodCountQuery counts the pods "sparkline:core.v1.pods" would return.
const PodCountQuery = `count(max by (namespace, pod) (container_memory_working_set_bytes{` + listedPods + `, pod!=""}))`

// PodVars are the variables of the pod and namespace queries. An empty
// namespace lists the pods of all.
func PodVars(namespace, name string) map[string]string {
	namespaces := regexp.QuoteMeta(namespace)
	if namespace == "" {
		namespaces = ".+"
	}
	return map[string]string{"namespace": namespace, "name": name, "namespaces": namespaces}
}

// RowVars are the variables of the queries about some pods. They also find a pod
// that has the name of one of them and the namespace of another.
func RowVars(pods []types.NamespacedName) map[string]string {
	var namespaces, names []string
	for _, p := range pods {
		if ns := regexp.QuoteMeta(p.Namespace); !slices.Contains(namespaces, ns) {
			namespaces = append(namespaces, ns)
		}
		names = append(names, regexp.QuoteMeta(p.Name))
	}
	return map[string]string{"namespaces": strings.Join(namespaces, "|"), "pods": strings.Join(names, "|")}
}

// WorkloadVars are the variables of a workload's queries. replicaSets are the
// names of the ReplicaSets of a Deployment, old revisions included.
func WorkloadVars(gvr, namespace, name string, replicaSets []string) map[string]string {
	return map[string]string{"namespace": namespace, "name": name, "pods": podsRegex(gvr, name, replicaSets)}
}

// NodeVars are the variables of a node's queries; hosts are the names and
// addresses the node goes by.
func NodeVars(name string, hosts []string) map[string]string {
	quoted := make([]string, 0, len(hosts)+1)
	for _, h := range append([]string{name}, hosts...) {
		if strings.Contains(h, ":") {
			h = "[" + h + "]"
		}
		quoted = append(quoted, regexp.QuoteMeta(h))
	}
	return map[string]string{"name": name, "instances": `(` + strings.Join(quoted, "|") + `)(:[0-9]+)?`}
}

// NodeOf is the node a node-exporter series is about: its node label, or the
// node that goes by the host in its instance label.
func NodeOf(labels, nodeByHost map[string]string) string {
	if node := labels["node"]; node != "" {
		return node
	}
	host := labels["instance"]
	if node := nodeByHost[host]; node != "" {
		return node
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return nodeByHost[host]
}

// The characters of the names Kubernetes generates (apimachinery util/rand).
const generated = `[b-df-hj-np-tv-xz24-9]`

// podsRegex matches the names a workload gives its pods, and no other
// workload's: "api-gateway-x2x4z" is not a pod of the Deployment "api". Only
// without its ReplicaSets can a Deployment's match be too wide, for a workload
// named like one of them.
func podsRegex(gvr, name string, replicaSets []string) string {
	switch {
	case gvr == "apps.v1.statefulsets":
		return regexp.QuoteMeta(name) + `-[0-9]+`
	case gvr == "apps.v1.daemonsets":
		return ownedPodsRegex(name)
	case len(replicaSets) == 0:
		return regexp.QuoteMeta(name) + `-` + generated + `{1,10}-` + generated + `{5}`
	}
	owned := make([]string, len(replicaSets))
	for i, rs := range replicaSets {
		owned[i] = ownedPodsRegex(rs)
	}
	return strings.Join(owned, "|")
}

// ownedPodsRegex matches pods created with the generateName "owner-", which
// the API server cuts to 58 characters before it adds five.
func ownedPodsRegex(owner string) string {
	base := owner + "-"
	if len(base) > 58 {
		base = base[:58]
	}
	return regexp.QuoteMeta(base) + generated + `{5}`
}

// Every character that could end or change a quoted PromQL string, as escapes
// that both "…" and '…' accept.
var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\x22`, `'`, `\x27`, "`", `\x60`, "\n", `\n`, "\r", `\r`)

// SubstituteVars replaces {{key}} placeholders in a PromQL template with
// values. Unknown variables are left as-is.
//
// Plugins write such templates too, with {{namespace}} and {{name}} inside a
// quoted string. The value stays inside it whatever it holds; a name without
// quotes, backslashes or line breaks, which is every name of a pod, workload,
// node or namespace, is inserted unchanged. It is not quoted for a regular
// expression: there a dot in it matches any character, as it always has.
func SubstituteVars(query string, vars map[string]string) string {
	pairs := make([]string, 0, 2*len(vars))
	for k, v := range vars {
		pairs = append(pairs, "{{"+k+"}}", escaper.Replace(v))
	}
	return strings.NewReplacer(pairs...).Replace(query)
}

// StepForRange returns the appropriate Prometheus query step duration for a given time range.
func StepForRange(rangeMinutes int) time.Duration {
	switch {
	case rangeMinutes <= 60:
		return 15 * time.Second
	case rangeMinutes <= 360:
		return 1 * time.Minute
	case rangeMinutes <= 1440:
		return 5 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// Window is the last minutes in steps that stay where they are as time goes on.
func Window(minutes int) (start, end time.Time, step time.Duration) {
	step = StepForRange(minutes)
	end = time.Now().Truncate(step)
	return end.Add(-time.Duration(minutes) * time.Minute), end, step
}
