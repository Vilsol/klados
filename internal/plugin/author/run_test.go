package author

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// folder writes files into a new folder.
func folder(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		write(t, filepath.Join(dir, name), src)
	}
	return dir
}

func write(t testing.TB, file, src string) {
	t.Helper()
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(file), 0o750))
	testza.AssertNoError(t, os.WriteFile(file, []byte(src), 0o600))
}

func read(t testing.TB, file string) string {
	t.Helper()
	src, err := os.ReadFile(file)
	testza.AssertNoError(t, err)
	return string(src)
}

func open(t testing.TB, dir string) *Plugin {
	t.Helper()
	p, err := Open(dir)
	testza.AssertNoError(t, err)
	t.Cleanup(p.Close)
	return p
}

// failures are the problems of the outcomes that are not OK.
func failures(t testing.TB, p *Plugin, update bool) (n int, problems []string) {
	t.Helper()
	outcomes, err := p.Test(t.Context(), nil, update)
	testza.AssertNoError(t, err)
	for _, o := range outcomes {
		if !o.OK {
			problems = append(problems, o.Name+": "+o.Problem)
		}
	}
	return len(outcomes), problems
}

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
	"words-ui": `{"schemaVersion": 1, "name": "words-ui", "version": "0.1.0", "displayName": "Words UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["delete"]}]}, "extensions": {"ui": ["ui/"]}}`,
	"load-ui": `{"schemaVersion": 1, "name": "load-ui", "version": "0.1.0", "displayName": "Load UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [{"group": "", "version": "v1", "resource": "pods", "verbs": ["list"]}]},
		"extensions": {"ui": ["ui/"], "enrichers": {"wasm": "plugin.wasm", "gvrs": ["core.v1.nodes"]}, "data": [{"name": "load"}, {"name": "profile"}]}}`,
	"crossplane-ui": `{"schemaVersion": 1, "name": "crossplane-ui", "version": "0.1.0", "displayName": "Crossplane UI", "minHostVersion": "0.1.0",
		"permissions": {"resources": [
			{"group": "platform.example.org", "version": "v1alpha1", "resource": "xdatabases", "verbs": ["get", "patch"]},
			{"group": "network.example.org", "version": "v1alpha1", "resource": "xnetworks", "verbs": ["get"]},
			{"group": "ec2.aws.upbound.io", "version": "v1beta1", "resource": "vpcs", "verbs": ["get"]},
			{"group": "rds.aws.upbound.io", "version": "v1beta1", "resource": "instances", "verbs": ["get"]},
			{"group": "rds.aws.upbound.io", "version": "v1beta1", "resource": "parametergroups", "verbs": ["get"]}]},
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

// A case of a plugin gives the model that the same case of the conformance suite
// gives in the app.
func TestCases_AreThoseOfTheSuite(t *testing.T) {
	for name, manifest := range conformanceManifests {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"manifest.json": manifest}
			add := func(pattern string, to func(file string) string) {
				found, err := filepath.Glob(filepath.Join(conformance, pattern))
				testza.AssertNoError(t, err)
				for _, file := range found {
					files[to(file)] = read(t, file)
				}
			}
			add("templates/"+name+"/*.yaml", func(f string) string { return "ui/" + filepath.Base(f) })
			add("templates/"+name+"/strings/*.json", func(f string) string { return "strings/" + filepath.Base(f) })
			add("fixtures/*.*", func(f string) string { return "fixtures/" + filepath.Base(f) })
			slots := map[string]string{}
			for _, tmpl := range open(t, folder(t, files)).UI.Templates {
				slots[tmpl.ID] = tmpl.Slot
			}
			cases := 0
			// 1.0 and 1 are one number for a data function, which answers with JSON.
			const float = "node-annotator-cluster-health/dialog"
			add("models/"+name+"/*/*/*", func(f string) string {
				rel, err := filepath.Rel(filepath.Join(conformance, "models", name), f)
				testza.AssertNoError(t, err)
				if strings.Contains(f, float) {
					return "testdata/float"
				}
				if filepath.Base(f) == modelFile {
					cases++
				}
				id := strings.Split(rel, "/")[0]
				return filepath.Join("testdata/ui", slots[id], rel)
			})
			for file, src := range files {
				if filepath.Base(file) == inputsFile {
					files[file] = strings.NewReplacer("object: ", "object: ../../../../../fixtures/", "objects: [", "objects: [../../../../../fixtures/").Replace(src)
				}
			}
			n, problems := failures(t, open(t, folder(t, files)), false)
			testza.AssertEqual(t, cases, n)
			testza.AssertEqual(t, "", strings.Join(problems, "\n"))
		})
	}
}

const nodesManifest = `{"schemaVersion": 1, "name": "nodes", "version": "0.1.0", "displayName": "Nodes", "minHostVersion": "2.0.0",
"permissions": {"resources": [{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "list", "watch", "patch"]}, {"group": "", "version": "v1", "resource": "secrets", "verbs": ["create"]}]},
"extensions": {"ui": ["ui/"]}}`

const nodesPage = `schema: ui/1.0
slot: page
id: nodes
label: Nodes
views:
  nodes: {gvr: core.v1.nodes, facets: {off: "spec.?unschedulable.orValue(false)"}, sums: {cpu: "status.capacity.cpu"}}
data:
  first: {lookup: {gvr: core.v1.nodes, name: "'n1'"}}
blocks:
  - fields:
      items:
        - {label: Cordoned, value: {text: "string(views.nodes.facets.off[?'true'].orValue(0)) + ' of ' + string(views.nodes.count)"}}
        - {label: CPU, value: {quantity: views.nodes.sums.cpu, unit: cpu}}
        - {label: First, value: {text: data.first.metadata.name}}
  - table:
      title: "${total} cordoned"
      view: nodes
      columns: [{label: Name, value: {text: metadata.name}}]
      rowActions:
        - label: Uncordon
          patch: {body: "{'spec': {'unschedulable': false}}", undo: {body: "{'spec': {'unschedulable': true}}"}}
          onSuccess: {toast: "${row.metadata.name} is back"}
  - form:
      id: token
      inputs: [{id: value, type: text, label: Token, sensitive: true}]
      submit:
        label: Keep
        apply: {object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 't', 'namespace': 'default'}, 'stringData': {'token': input.value}}"}
`

// Lookups, views, their tallies and the rows of tables come from the objects of
// the case, through the engine of the app. What an action would do is told, but
// for what is sensitive.
func TestCase_ReadsItsObjects(t *testing.T) {
	dir := folder(t, map[string]string{
		"manifest.json": nodesManifest,
		"ui/nodes.yaml": nodesPage,
		"testdata/nodes.yaml": `
{apiVersion: v1, kind: Node, metadata: {name: n1}, spec: {unschedulable: true}, status: {capacity: {cpu: 1500m}}}
---
apiVersion: v1
kind: List
items:
  - {apiVersion: v1, kind: Node, metadata: {name: n2}, status: {capacity: {cpu: "4"}}}
`,
		"testdata/ui/page/nodes/two/inputs.yaml": "objects: [../../../../nodes.yaml]\nforms: {token: {rev: 1, values: {value: hunter2}}}\n",
	})
	p := open(t, dir)
	_, problems := failures(t, p, false)
	testza.AssertEqual(t, 1, len(problems))
	testza.AssertContains(t, problems[0], "nothing is expected of it")
	_, problems = failures(t, p, true)
	testza.AssertEqual(t, 0, len(problems))
	at := filepath.Join(dir, "testdata/ui/page/nodes/two")
	testza.AssertEqual(t, `page "Nodes"
  field "Cordoned": 1 of 2
  field "CPU": 5.5 cores
  field "First": n1
  table "2 cordoned": Name
    rows: of core.v1.nodes
    row: n1
    row: n2
    button "Uncordon": patch
    button "Open": open
  when empty: Nothing to show
  form "token"
    input "Token": text
    button "Keep": apply
`, read(t, filepath.Join(at, outlineFile)))
	actions := read(t, filepath.Join(at, actionsFile))
	testza.AssertContains(t, actions, "row: Node n1\n")
	testza.AssertContains(t, actions, "toast: n1 is back\n")
	testza.AssertContains(t, actions, "token: •••\n")
	for _, file := range []string{actionsFile, modelFile, outlineFile} {
		testza.AssertFalse(t, strings.Contains(read(t, filepath.Join(at, file)), "hunter2"), file)
	}
	_, problems = failures(t, p, false)
	testza.AssertEqual(t, 0, len(problems))

	// Only the files that are there are compared, and written anew.
	testza.AssertNoError(t, os.Remove(filepath.Join(at, modelFile)))
	write(t, filepath.Join(at, outlineFile), strings.Replace(read(t, filepath.Join(at, outlineFile)), "1 of 2", "2 of 2", 1))
	_, problems = failures(t, p, false)
	testza.AssertContains(t, problems[0], "outline.txt differs (- expected, + got):\n  page \"Nodes\"\n-   field \"Cordoned\": 2 of 2\n+   field \"Cordoned\": 1 of 2")
	outcomes, err := p.Test(t.Context(), regexp.MustCompile("two"), true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{outlineFile}, outcomes[0].Updated)
}

// A case reads nothing outside of its plugin, and belongs to a template.
func TestCases_Refused(t *testing.T) {
	files := map[string]string{"manifest.json": nodesManifest, "ui/nodes.yaml": nodesPage}
	for inputs, says := range map[string]string{
		"object: ../../../../../../secret.yaml\n":             "is outside of the plugin",
		"object: ../../../../link.yaml\n":                     "path escapes",
		"objects: [nothing.yaml]\n":                           "no such file",
		"objekt: x\n":                                         `unknown field "objekt"`,
		"dialog: nothing\n":                                   "has no dialog nothing",
		"output: old\nobject: ../../../../../ui/nodes.yaml\n": "output: old is not",
	} {
		dir := folder(t, files)
		write(t, filepath.Join(dir, "testdata/ui/page/nodes/a/inputs.yaml"), inputs)
		testza.AssertNoError(t, os.Symlink("/etc/hostname", filepath.Join(dir, "testdata/link.yaml")))
		_, problems := failures(t, open(t, dir), false)
		testza.AssertContains(t, strings.Join(problems, ""), says)
	}
	dir := folder(t, files)
	write(t, filepath.Join(dir, "testdata/ui/page/node/a/inputs.yaml"), "")
	_, err := open(t, dir).Test(t.Context(), nil, false)
	testza.AssertContains(t, err.Error(), "no template page/node loaded")
}
