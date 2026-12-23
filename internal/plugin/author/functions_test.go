package author

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
)

// annotator is the node annotator of the examples with its module, in a folder.
func annotator(t testing.TB, files map[string]string) string {
	t.Helper()
	example, err := filepath.Abs("../../../examples/plugin-node-annotator")
	testza.AssertNoError(t, err)
	dir := folder(t, files)
	for _, pattern := range []string{"manifest.json", "descriptors/*.yaml", "ui/*.yaml"} {
		found, _ := filepath.Glob(filepath.Join(example, pattern))
		for _, file := range found {
			rel, _ := filepath.Rel(example, file)
			write(t, filepath.Join(dir, rel), read(t, file))
		}
	}
	build := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(dir, "dist/plugin.wasm"), ".")
	build.Dir = example
	build.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the example: %v\n%s", err, out)
	}
	return dir
}

const annotatorNodes = `apiVersion: v1
kind: List
items:
  - {apiVersion: v1, kind: Node, metadata: {name: n1, uid: u1}, spec: {taints: [{key: a, effect: NoSchedule}]}, status: {conditions: [{type: Ready, status: "True"}]}}
  - {apiVersion: v1, kind: Node, metadata: {name: n2, uid: u2, annotations: {klados.io/checked-at: then}}}
`

func TestCalls(t *testing.T) {
	dir := annotator(t, map[string]string{
		"testdata/nodes.yaml": annotatorNodes,
		"testdata/node.yaml":  `{apiVersion: v1, kind: Node, metadata: {name: n1, uid: u1}, spec: {taints: [{key: a, effect: NoSchedule}]}}`,
		"testdata/enrichers/core.v1.nodes/tainted/inputs.yaml":   "object: ../../../node.yaml\n",
		"testdata/commands/check-nodes/one-left/inputs.yaml":     "objects: [../../../nodes.yaml]\nargs: {at: now}\n",
		"testdata/commands/check-nodes/read-only/inputs.yaml":    "objects: [../../../nodes.yaml]\nargs: {at: now}\nreadOnly: true\n",
		"testdata/commands/check-nodes/no-write/inputs.yaml":     "objects: [../../../nodes.yaml]\nargs: {at: now}\nmutates: false\n",
		"testdata/data/nothing/a/inputs.yaml":                    "",
		"testdata/ui/listColumn/taints/computed/inputs.yaml":     "object: ../../../../node.yaml\nwasm: true\n",
		"testdata/ui/listColumn/taints/not-computed/inputs.yaml": "object: ../../../../node.yaml\n",
		"testdata/ui/page/nodes/all/inputs.yaml":                 "objects: [../../../../nodes.yaml]\nwasm: true\n",
	})
	back, err := Apart()
	testza.AssertNoError(t, err)
	defer back()
	p := open(t, dir)
	n, problems := failures(t, p, true)
	testza.AssertEqual(t, 8, n)
	testza.AssertEqual(t, []string{"testdata/data/nothing/a: the manifest has no data function nothing"}, problems)
	is := func(name, want string) {
		t.Helper()
		testza.AssertEqual(t, want, read(t, filepath.Join(dir, "testdata", name)))
	}
	is("enrichers/core.v1.nodes/tainted/result.yaml", "annotationPrefix: klados.io\nreadinessSummary: Unknown\ntaintCount: 1\n")
	is("commands/check-nodes/one-left/result.yaml", `message: Every node is marked as checked
writes:
- body:
    metadata:
      annotations:
        klados.io/checked-at: now
  gvr: core.v1.nodes
  method: k8s.patch
  name: n1
`)
	testza.AssertContains(t, read(t, filepath.Join(dir, "testdata/commands/check-nodes/read-only/result.yaml")), "read-only")
	testza.AssertContains(t, read(t, filepath.Join(dir, "testdata/commands/check-nodes/no-write/result.yaml")), "refused")
	is("ui/listColumn/taints/computed/outline.txt", "listColumn \"Taints\"\n  value: 1 taint (error) {Unknown}\n  button \"Show the taints\": dialog\n")
	is("ui/listColumn/taints/not-computed/outline.txt", "listColumn \"Taints\"\n  value: (loading)\n")
	testza.AssertContains(t, read(t, filepath.Join(dir, "testdata/ui/page/nodes/all/outline.txt")), `button "Check all nodes": command, asks Mark all nodes as checked?`)
	_, problems = failures(t, p, false)
	testza.AssertEqual(t, 1, len(problems), strings.Join(problems, "\n"))
}

// A module outside of the plugin's folder is not run.
func TestCall_ModuleOutside(t *testing.T) {
	dir := folder(t, map[string]string{
		"p/manifest.json": `{"schemaVersion": 1, "name": "ab", "version": "0.1.0", "displayName": "A", "minHostVersion": "2.0.0",
"extensions": {"data": [{"name": "sum"}], "enrichers": {"gvrs": [], "wasm": "../out.wasm"}}}`,
		"p/testdata/data/sum/a/inputs.yaml": "",
		"out.wasm":                          "",
	})
	_, problems := failures(t, open(t, filepath.Join(dir, "p")), false)
	testza.AssertEqual(t, 1, len(problems))
	testza.AssertContains(t, problems[0], "invalid argument")
}

// What a module keeps goes into the folder that Apart made, and is gone with it.
func TestApart(t *testing.T) {
	was := xdg.DataHome
	back, err := Apart()
	testza.AssertNoError(t, err)
	at := xdg.DataHome
	testza.AssertNotEqual(t, was, at)
	write(t, filepath.Join(at, "klados/plugins/x/storage.json"), "{}")
	back()
	testza.AssertEqual(t, was, xdg.DataHome)
	_, err = os.Stat(filepath.Dir(at))
	testza.AssertTrue(t, os.IsNotExist(err))
}
