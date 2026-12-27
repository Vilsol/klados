package prefs

import (
	"fmt"

	"github.com/Vilsol/klados/internal/config"
)

// The pages, in the order they are shown. Components and those from Columns on are no
// list of Settings.
const (
	General    = "General"
	Cluster    = "Cluster"
	Appearance = "Appearance"
	Components = "Components"
	Loading    = "List loading"
	Volumes    = "Volume browser"
	Columns    = "Columns"
	Filters    = "Saved filters"
	Keys       = "Keys"
	Licences   = "Open source licences"
)

// Pages are those of all contexts, or of one.
func Pages(ofCluster bool) []string {
	if ofCluster {
		return []string{Cluster, Appearance, Loading, Volumes, Columns, Filters}
	}
	return []string{General, Appearance, Components, Loading, Volumes, Columns, Filters, Keys, Licences}
}

// TextSizes are the smallest and the largest text, in pixels.
var TextSizes = [2]int{10, 32}

var (
	onOff      = []Choice{{true, "On", ""}, {false, "Off", ""}}
	accents    = []string{"#6366f1", "#8b5cf6", "#ec4899", "#ef4444", "#f97316", "#eab308", "#22c55e", "#06b6d4"}
	stateColor = "Its shape says it too."
)

// All is every setting that is a value of config.json. A new one needs nothing but
// a line here, and somebody who reads it from the config.
var All = []Setting{
	{Path: "theme", Page: General, Title: "Colours", Words: "theme dark light", For: Everywhere, Default: "system", Choices: []Choice{{"system", "As the system", ""}, {"light", "Light", ""}, {"dark", "Dark", ""}}},
	{Path: "fontSize", Page: General, Title: "Text size", Help: fmt.Sprintf("In pixels, %d to %d.", TextSizes[0], TextSizes[1]), Words: "font zoom", For: Everywhere, Default: 16, Parse: number(TextSizes[0], TextSizes[1]), Step: 1},
	{Path: "startupBehavior", Page: General, Title: "At the start", Help: "Holds from the next start.", Words: "startup reconnect", For: Everywhere, Default: "last", Choices: []Choice{
		{"last", "Where you left", "Connect to the cluster that was on screen, as the last run left it"}, {"chooser", "The clusters", "Show the list of clusters, and connect to none"}, {"specific", "One cluster", "Connect to the one below"},
	}},
	{Path: "startupCluster", Page: General, Title: "Cluster at the start", For: Everywhere, Pick: true, When: func(v Values) bool { return v("startupBehavior") == "specific" }},
	{Path: "readOnly", Page: General, Title: "Read-only", Help: "Refuses whatever changes a cluster, but for those with a setting of their own.", Words: "protect safe writes", For: Everywhere, Default: false, Choices: onOff},

	{Path: "readOnly", Page: Cluster, Title: "Read-only", Help: "Refuses whatever changes this cluster.", Words: "protect safe writes", For: OneCluster, Default: false, Choices: onOff},
	{Path: "displayName", Page: Cluster, Title: "Name", Help: "What klados calls it, in place of its name in the kubeconfig.", Words: "display rename title", For: OneCluster, Default: "", Parse: anything, Hint: "Production"},
	{Path: "insecureSkipTLSVerify", Page: Cluster, Title: "TLS verification", Help: "Checks that the certificate of the API server is the one that the kubeconfig vouches for. Without that, whoever is between you and the cluster can read and change everything, your credentials too. The cure for a certificate that is refused is its CA in the kubeconfig (certificate-authority).", Words: "certificate insecure skip ca https", For: OneCluster, Default: false, Choices: []Choice{{false, "On", ""}, {true, "Off", ""}}},
	{Path: "favoriteNamespaces", Page: Cluster, Title: "Favourite namespaces", Help: "At the top where namespaces are chosen. With a comma in between.", For: OneCluster, Default: "", Parse: names, Hint: "default, monitoring"},
	{Path: "metrics/prometheusUrl", Page: Cluster, Title: "Prometheus", Help: "Where it is, if klados does not find it in the cluster by itself.", Words: "metrics url", For: OneCluster, Default: "", Parse: address, Hint: "https://prometheus.example"},

	{Path: "accentColor", Page: Appearance, Title: "Accent colour", Help: "Of what is chosen and what to do next. Shades that could not be read are made darker or lighter.", For: Both, Default: "", Parse: color, Swatches: accents, Hint: "#2563eb"},
	{Path: "compactRows", Page: Appearance, Title: "Compact rows", Help: "Lower rows in the lists.", Words: "height density", For: Both, Default: false, Choices: onOff},
	{Path: "containerStateColors/creating", Page: Appearance, Title: "Container being created", Help: "Its image is pulled, or it starts up. " + stateColor, Words: "container state colour color", For: Everywhere, Default: "", Parse: color, Swatches: []string{"#f59e0b"}, Hint: "#f59e0b"},
	{Path: "containerStateColors/starting", Page: Appearance, Title: "Container that is not ready", Help: "It runs, and does not pass its readiness yet. " + stateColor, Words: "container state colour color starting", For: Everywhere, Default: "", Parse: color, Swatches: []string{"#9575cd"}, Hint: "#9575cd"},
	{Path: "containerStateColors/healthy", Page: Appearance, Title: "Container that is ready", Help: "It runs and is ready. " + stateColor, Words: "container state colour color healthy", For: Everywhere, Default: "", Parse: color, Swatches: []string{"#22c55e"}, Hint: "#22c55e"},

	{Path: "realtime/loading/metadataFirst", Page: Loading, Title: "Metadata first", Help: "Lists load names, labels and ages before the rest of each object: rows come sooner on large clusters.", For: Both, Default: false, Choices: onOff},
	{Path: "realtime/loading/fullSweep", Page: Loading, Title: "The rest of each object", Help: "If its metadata was loaded first.", Words: "full sweep details", For: Both, Default: config.FullSweepAlways, Choices: []Choice{
		{config.FullSweepAlways, "Always", "Load it right after the names"}, {config.FullSweepOnDemand, "On demand", "Only with Load details, a sort or a filter by a column that needs it, or an export"}, {config.FullSweepAuto, "By size", "Always, but on demand for kinds with very many objects"},
	}},

	{Path: "volumeBrowser/image", Page: Volumes, Title: "Image", Help: "Of the pod that has the volume mounted. It needs a shell.", For: Both, Default: "alpine:3.25", Parse: word, Hint: "alpine:3.25"},
	{Path: "volumeBrowser/mountPath", Page: Volumes, Title: "Mounted at", For: Both, Default: "/mnt/volume", Parse: path, Hint: "/mnt/volume"},
	{Path: "volumeBrowser/readOnly", Page: Volumes, Title: "Mount read-only", Words: "protect", For: Both, Default: false, Choices: onOff},
	{Path: "volumeBrowser/promptBeforeSpawn", Page: Volumes, Title: "Ask before the pod is made", Words: "prompt confirm", For: Both, Default: false, Choices: onOff},
	{Path: "volumeBrowser/activeDeadlineSeconds", Page: Volumes, Title: "Ends by itself after", Help: "In seconds, so that none is left if klados could not delete it.", Words: "deadline timeout", For: Both, Default: 3600, Parse: number(1, 1<<31), Step: 600},
	{Path: "volumeBrowser/orphanCleanupOnStartup", Page: Volumes, Title: "Pods left by another run", Help: "Those that another klados may still use are always asked about.", Words: "orphan cleanup", For: Both, Default: "prompt", Choices: []Choice{{"prompt", "Ask", ""}, {"auto", "Delete", ""}, {"ignore", "Leave", ""}}},
	{Path: "volumeBrowser/resources", Page: Volumes, Title: "Resources", Help: "What the pod asks for, and after a / the most it gets.", Words: "cpu memory requests limits", For: Both, Default: "", Parse: resources, Hint: "cpu=10m/100m, memory=32Mi/128Mi"},
	{Path: "volumeBrowser/nodeSelector", Page: Volumes, Title: "Node selector", Help: "Labels of the nodes it may run on. With a comma in between.", For: Both, Default: "", Parse: labels, Hint: "disk=ssd"},
	{Path: "volumeBrowser/tolerations", Page: Volumes, Title: "Tolerations", Help: "As in a pod, as JSON.", Words: "taint", For: Both, Default: "", Parse: tolerations, Hint: `[{"key":"dedicated","operator":"Exists"}]`},
}
