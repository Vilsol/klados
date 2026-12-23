package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The manifests of the conformance plugins: what their templates need, and
// nothing more.
var conformanceManifests = map[string]string{
	"argo-ui": `{"schemaVersion": 1, "name": "argo-ui", "version": "0.1.0", "displayName": "Argo UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [
			{"group": "argoproj.io", "version": "v1alpha1", "resource": "applications", "verbs": ["get", "patch"]},
			{"group": "argoproj.io", "version": "v1alpha1", "resource": "rollouts", "verbs": ["patch"]},
			{"group": "argoproj.io", "version": "v1alpha1", "resource": "analysisruns", "verbs": ["list", "watch"]},
			{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["get"]},
			{"group": "", "version": "v1", "resource": "services", "verbs": ["get"]},
			{"group": "apps", "version": "v1", "resource": "replicasets", "verbs": ["list", "watch"]},
			{"group": "", "version": "v1", "resource": "pods", "verbs": ["list", "watch"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"gateway-ui": `{"schemaVersion": 1, "name": "gateway-ui", "version": "0.1.0", "displayName": "Gateway UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "gateway.networking.k8s.io", "version": "v1", "resource": "httproutes", "verbs": ["get", "list", "watch"]}, {"group": "", "version": "v1", "resource": "services", "verbs": ["get"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"crossplane-ui": `{"schemaVersion": 1, "name": "crossplane-ui", "version": "0.1.0", "displayName": "Crossplane UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [
			{"group": "platform.example.org", "version": "v1alpha1", "resource": "xdatabases", "verbs": ["get", "patch"]},
			{"group": "network.example.org", "version": "v1alpha1", "resource": "xnetworks", "verbs": ["get"]},
			{"group": "ec2.aws.upbound.io", "version": "v1beta1", "resource": "vpcs", "verbs": ["get"]},
			{"group": "rds.aws.upbound.io", "version": "v1beta1", "resource": "instances", "verbs": ["get"]},
			{"group": "rds.aws.upbound.io", "version": "v1beta1", "resource": "parametergroups", "verbs": ["get"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"cert-manager-ui": `{"schemaVersion": 1, "name": "cert-manager-ui", "version": "0.1.0", "displayName": "cert-manager UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "cert-manager.io", "version": "v1", "resource": "certificates", "verbs": ["get", "list", "watch", "patch"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"core-ui": `{"schemaVersion": 1, "name": "core-ui", "version": "0.1.0", "displayName": "Core UI", "minHostVersion": "0.1.0",
		"permissions": {"logs": true, "exec": true, "resources": [
			{"group": "", "version": "v1", "resource": "pods", "verbs": ["list", "watch"]},
			{"group": "", "version": "v1", "resource": "nodes", "verbs": ["patch"]},
			{"group": "", "version": "v1", "resource": "persistentvolumeclaims", "verbs": ["patch"]},
			{"group": "storage.k8s.io", "version": "v1", "resource": "storageclasses", "verbs": ["get"]},
			{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["patch"]},
			{"group": "apps", "version": "v1", "resource": "replicasets", "verbs": ["list", "watch"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"flux-ui": `{"schemaVersion": 1, "name": "flux-ui", "version": "0.3.0", "displayName": "Flux UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "kustomize.toolkit.fluxcd.io", "version": "v1", "resource": "kustomizations", "verbs": ["list", "watch", "get", "patch"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"hello-plugin": `{"schemaVersion": 1, "name": "hello-plugin", "version": "0.1.0", "displayName": "Hello", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["list", "watch"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"scaler": `{"schemaVersion": 1, "name": "scaler", "version": "0.1.0", "displayName": "Scaler", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["patch"]}, {"group": "", "version": "v1", "resource": "configmaps", "verbs": ["get", "create"]}]},
		"extensions": {"ui": ["ui/"]}}`,
	"node-annotator": `{"schemaVersion": 1, "name": "node-annotator", "version": "0.1.0", "displayName": "Node Annotator", "minHostVersion": "0.1.0",
		"permissions": {"metrics": true, "resources": [{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "list", "watch"]}, {"group": "", "version": "v1", "resource": "configmaps", "verbs": ["create"]}], "storage": true},
		"extensions": {"ui": ["ui/"], "enrichers": {"wasm": "plugin.wasm", "gvrs": ["core.v1.nodes"]}, "data": [{"name": "clusterHealth"}]}}`,
}

// Every conformance template loads with no problem at all.
func TestConformanceTemplatesLoadClean(t *testing.T) {
	base := filepath.Join(repoRoot(t), "testdata", "ui-conformance", "templates")
	entries, err := os.ReadDir(base)
	testza.AssertNoError(t, err)
	total := 0
	for _, e := range entries {
		name := e.Name()
		t.Run(name, func(t *testing.T) {
			m, ok := conformanceManifests[name]
			if !ok {
				t.Fatalf("no manifest for conformance plugin %s", name)
			}
			files := map[string]string{}
			ys, _ := filepath.Glob(filepath.Join(base, name, "*.yaml"))
			for _, y := range ys {
				b, err := os.ReadFile(y)
				testza.AssertNoError(t, err)
				files["ui/"+filepath.Base(y)] = string(b)
			}
			set := loadPlugin(t, plugin(t, files), manifest(t, m))
			testza.AssertEqual(t, "", problemLines(set.Problems))
			testza.AssertEqual(t, len(ys), len(set.Templates))
			total += len(set.Templates)
			for _, tm := range set.Templates {
				testza.AssertNotNil(t, tm.Doc)
				testza.AssertTrue(t, len(tm.Exprs) > 0, tm.File)
			}
		})
	}
	testza.AssertEqual(t, 24, total)
}

// The complete plugin of section 13 loads clean, with its manifest.
func TestSpecCompletePluginLoadsClean(t *testing.T) {
	files := map[string]string{}
	var m string
	for _, f := range specFences(t) {
		switch f.Name {
		case "13.1#1":
			m = string(f.Body)
		case "13.2#1":
			files["ui/ks-ready.yaml"] = string(f.Body)
		case "13.3#1":
			files["ui/ks-tab.yaml"] = string(f.Body)
		case "13.4#1":
			files["ui/overview.yaml"] = string(f.Body)
		}
	}
	files["ui/overview-entry.yaml"] = "schema: ui/1.0\nslot: sidebarEntry\nid: overview-entry\nentry: {category: GitOps, label: Flux overview, to: {page: overview}}\n"
	testza.AssertEqual(t, 4, len(files))
	set := loadPlugin(t, plugin(t, files), manifest(t, m))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertEqual(t, 4, len(set.Templates))
}

// specSnippetManifest grants what the spec's smaller examples read and do.
const specSnippetManifest = `{"schemaVersion": 1, "name": "spec-examples", "version": "0.1.0", "displayName": "Spec", "minHostVersion": "0.1.0",
	"permissions": {"logs": true, "exec": true, "metrics": true, "storage": true, "resources": [
		{"group": "rbac.authorization.k8s.io", "version": "v1", "resource": "clusterrolebindings", "verbs": ["list", "watch"]},
		{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "list", "watch", "patch"]},
		{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]},
		{"group": "", "version": "v1", "resource": "pods", "verbs": ["get", "list", "watch"]},
		{"group": "apps", "version": "v1", "resource": "replicasets", "verbs": ["list", "watch"]},
		{"group": "velero.io", "version": "v1", "resource": "backups", "verbs": ["create"]},
		{"group": "argoproj.io", "version": "v1alpha1", "resource": "rollouts", "verbs": ["get", "list", "watch", "patch"]},
		{"group": "kustomize.toolkit.fluxcd.io", "version": "v1", "resource": "kustomizations", "verbs": ["get", "list", "watch", "patch"]}]},
	"extensions": {"ui": ["ui/"]}}`

// How each of the spec's smaller YAML examples becomes a template: the kind
// of fragment it is, the slot and kind it is shown in, and the template
// fields its prose assumes (a plugin name, a tick, a declared view).
type specSnippet struct{ kind, slot, gvr, name, extra string }

var specSnippets = map[string]specSnippet{
	"3.4.1#1":  {"templateBody", "detailTab", "core.v1.serviceaccounts", "", ""},
	"3.4.2#1":  {"templateBody", "detailTab", "core.v1.pods", "", ""},
	"4.3.1#1":  {"fieldItems", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.3.2#1":  {"values", "detailTab", "core.v1.pods", "cert-manager-ui", ""},
	"4.3.3#1":  {"values", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.3.4#1":  {"values", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.3.6#1":  {"values", "detailTab", "core.v1.pods", "", ""},
	"4.3.8#1":  {"fieldItems", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", "tick: 1m\n"},
	"4.3.9#1":  {"values", "detailTab", "core.v1.pods", "", ""},
	"4.3.10#1": {"values", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.3.12#1": {"values", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.4.1#1":  {"blocks", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.4.3#1":  {"blocks", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.4.5#1":  {"blocks", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.4.6#1":  {"blocks", "page", "", "", "views:\n  nodes:\n    gvr: core.v1.nodes\n    facets: {ready: \"conditionStatus(self, 'Ready')\", cordoned: \"string(spec.?unschedulable.orValue(false))\"}\n"},
	"4.4.8#1":  {"blocks", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"4.5.6#1":  {"blocks", "detailTab", "core.v1.pods", "", ""},
	"4.6.1#1":  {"templateBody", "page", "", "", ""},
	"4.6.3#1":  {"blocks", "detailTab", "argoproj.io.v1alpha1.rollouts", "", ""},
	"4.6.6#1":  {"blocks", "detailTab", "argoproj.io.v1alpha1.rollouts", "", ""},
	"4.7.3#1":  {"blocks", "detailTab", "core.v1.nodes", "", ""},
	"4.7.5#1":  {"blocks", "detailTab", "argoproj.io.v1alpha1.rollouts", "", ""},
	"4.8.3#1":  {"templateBody", "", "", "", ""},
	"4.19#1":   {"templateBody", "", "", "", ""},
	"4.10.2#1": {"actions", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
	"5.4#1":    {"blocks", "detailTab", "kustomize.toolkit.fluxcd.io.v1.kustomizations", "", ""},
}

// Every valid YAML example of the spec loads clean, in a template of the
// slot it belongs to.
func TestSpecExamplesLoadClean(t *testing.T) {
	seen := 0
	for _, f := range specFences(t) {
		if f.Lang != "yaml" || strings.HasPrefix(f.Name, "13.") {
			continue
		}
		sn, ok := specSnippets[f.Name]
		if !ok {
			t.Errorf("docs/PLUGIN_UI.md:%d: YAML example %s is not listed in specSnippets", f.Line, f.Name)
			continue
		}
		seen++
		t.Run(f.Name, func(t *testing.T) {
			src := snippetTemplate(sn.kind, sn.slot, sn.gvr, sn.extra, string(f.Body))
			m := manifest(t, specSnippetManifest)
			if sn.name != "" {
				m.Name = sn.name
			}
			set := loadPlugin(t, plugin(t, map[string]string{"ui/example.yaml": src}), m)
			testza.AssertEqual(t, "", problemLines(set.Problems), src)
			testza.AssertEqual(t, 1, len(set.Templates))
		})
	}
	testza.AssertEqual(t, len(specSnippets), seen)
}

func indent(s, by string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = by + l
	}
	return strings.Join(lines, "\n") + "\n"
}

func snippetTemplate(kind, slot, gvr, extra, body string) string {
	head := "schema: ui/1.0\nslot: " + slot + "\nid: example\n"
	if gvr != "" {
		head += "gvr: " + gvr + "\n"
	}
	head += extra
	switch kind {
	case "templateBody":
		if slot == "" {
			return "schema: ui/1.0\n" + body
		}
		return head + body
	case "blocks":
		return head + "blocks:\n" + indent(body, "  ")
	case "actions":
		return head + "blocks:\n  - actions:\n" + indent(body, "      ")
	case "fieldItems":
		return head + "blocks:\n  - fields:\n      items:\n" + indent(body, "        ")
	case "values":
		items := ""
		for _, l := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
			if strings.HasPrefix(l, "- ") {
				items += "        - label: Value\n          " + strings.TrimPrefix(l, "- ") + "\n"
			} else if strings.TrimSpace(l) != "" && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				items += "        " + l + "\n"
			}
		}
		if !strings.HasPrefix(strings.TrimSpace(body), "-") {
			items = "        - label: Value\n" + indent(body, "          ")
		}
		return head + "blocks:\n  - fields:\n      items:\n" + items
	}
	return body
}

// A file written for a newer vocabulary loads when every block this host
// lacks has a fallback it knows (section 9.2); the fallback replaces it.
func TestNewerVocabularyWithFallbacks(t *testing.T) {
	src := "schema: ui/1.4\nslot: detailTab\nid: tab\ngvr: apps.v1.deployments\nblocks:\n" +
		"  - sankey: {nodes: \"[]\", node: {id: item.id, label: x}}\n" +
		"    fallback: {text: \"Topology of ${metadata.name}\"}\n" +
		"  - section:\n      title: More\n      blocks:\n        - picture: {fn: map}\n          fallback: {callout: {title: Map, body: Not drawn here}}\n"
	set := loadPlugin(t, plugin(t, map[string]string{"ui/tab.yaml": src}), manifest(t, conformanceManifests["hello-plugin"]))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertEqual(t, 1, len(set.Templates))
	testza.AssertNotNil(t, set.Templates[0].Doc.Blocks[0].Text)
}
