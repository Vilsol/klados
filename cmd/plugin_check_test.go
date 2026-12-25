package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// run runs a command the way the klados binary does, and gives what it printed
// and the exit status.
func run(t *testing.T, sub *cobra.Command, args ...string) (out string, status int) {
	t.Helper()
	var buf bytes.Buffer
	err := execute(t.Context(), sub, &buf, args...)
	if err != nil {
		if _, printed := err.(exitCode); !printed {
			buf.WriteString(err.Error())
		}
		return buf.String(), exitStatus(err)
	}
	return buf.String(), 0
}

func execute(ctx context.Context, sub *cobra.Command, out io.Writer, args ...string) error {
	root := &cobra.Command{Use: "klados", SilenceUsage: true, SilenceErrors: true}
	group := &cobra.Command{Use: "plugin"}
	root.AddCommand(group)
	group.AddCommand(sub)
	root.SetOut(out)
	root.SetErr(out)
	root.SetArgs(append([]string{"plugin", sub.Name()}, args...))
	return root.ExecuteContext(ctx)
}

// folder writes files into a new folder.
func folder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		write(t, filepath.Join(dir, name), src)
	}
	return dir
}

func write(t *testing.T, file, src string) {
	t.Helper()
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(file), 0o750))
	testza.AssertNoError(t, os.WriteFile(file, []byte(src), 0o600))
}

const podTab = `schema: ui/1.0
slot: detailTab
id: pod
gvr: core.v1.pods
label: Pod
blocks:
  - fields:
      items:
        - {label: Phase, value: {text: status.phase}}
`

func podPlugin(permissions string) map[string]string {
	return map[string]string{
		"manifest.json": `{
  "schemaVersion": 1, "name": "pods-plus", "version": "0.1.0", "displayName": "Pods plus", "minHostVersion": "2.0.0",
  "permissions": {"resources": [
    {"group": "", "version": "v1", "resource": "pods", "verbs": [` + permissions + `]}
  ]},
  "extensions": {"ui": ["ui/"]}
}`,
		"ui/pod.yaml": podTab,
	}
}

// What the app passes over in a descriptor, check says.
func TestPluginCheck_Descriptors(t *testing.T) {
	files := podPlugin(`"get"`)
	files["manifest.json"] = `{
  "schemaVersion": 1, "name": "widgets", "version": "0.1.0", "displayName": "Widgets", "minHostVersion": "2.4.0",
  "extensions": {"ui": ["ui/"], "descriptors": ["descriptors/widget.yaml", "descriptors/pod.yaml", "descriptors/node.yaml", "descriptors/two.yaml"]}
}`
	files["descriptors/widget.yaml"] = "group: example.com\nversion: v1\nresource: widgets\nkind: Widget\ncolumns: [{name: Size, expr: spec.size, renderType: text}]\ndetailPanels: [events, sizes]\nwithout: [yaml, conditions, sizes, events, delete]\n"
	files["descriptors/pod.yaml"] = "group: \"\"\nversion: v1\nresource: pods\ncolums: []\n"
	files["descriptors/two.yaml"] = "kinds: [example.com.v1.gadgets, core.v1.services]\nwithout: [conditions]\n"
	files["descriptors/node.yaml"] = "group: \"\"\nversion: v1\nresource: nodes\nwithout: [labels]\ncolumns: [{name: Zone, expr: \"spec.?zone.orValue('') + nozone(spec)\", renderType: text}]\n"
	dir := folder(t, files)
	out, status := run(t, newPluginCheckCmd(), dir)
	testza.AssertEqual(t, 1, status, out)
	testza.AssertContains(t, out, ": /extensions/descriptors/2: descriptors/node.yaml: the column Zone: spec.?zone.orValue('') + nozone(spec) (1:")
	const widget = "warning: /extensions/descriptors/0: descriptors/widget.yaml"
	testza.AssertContains(t, out, widget+": klados has no tab sizes; ")
	testza.AssertContains(t, out, widget+": the tab yaml stays: ")
	testza.AssertContains(t, out, widget+": without names sizes, which klados does not have on such a page; it takes overview, events, conditions, metadata, related, drift, status, scale, edit-yaml\n")
	testza.AssertContains(t, out, widget+": the action delete stays: ")
	testza.AssertContains(t, out, widget+" has events and leaves it out, so it is there; ")
	testza.AssertFalse(t, strings.Contains(out, "conditions leaves"))
	testza.AssertContains(t, out, "warning: /extensions/descriptors/2: descriptors/node.yaml: without is passed over")
	testza.AssertContains(t, out, "warning: /extensions/descriptors/3: descriptors/two.yaml: without is passed over for core.v1.services, for ")
	testza.AssertContains(t, out, `warning: /extensions/descriptors/1: descriptors/pod.yaml: unknown field "colums"; docs/PLUGIN_ARCHITECTURE.md`)
	testza.AssertContains(t, out, "widgets 0.1.0: 1 problem, 8 warnings")
}

func TestPluginCheck(t *testing.T) {
	files := podPlugin(`"get"`)
	files["ui/pod.yaml"] += `  - actions:
      - {label: Mark, patch: {body: "{'metadata': {'labels': {'a': 'b'}}}"}}
`
	dir := folder(t, files)
	out, status := run(t, newPluginCheckCmd(), dir)
	testza.AssertEqual(t, 1, status, out)
	testza.AssertContains(t, out, filepath.Join(dir, "ui/pod.yaml")+":11:")
	testza.AssertContains(t, out, "pods-plus 0.1.0: 1 problem, ")

	dir = folder(t, podPlugin(`"get"`))
	out, status = run(t, newPluginCheckCmd(), dir)
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, filepath.Join(dir, "manifest.json")+":4:66: warning: /permissions/resources/0/verbs/0: nothing in the plugin uses get of core.v1.pods; remove it")
	testza.AssertContains(t, out, "1 of 1 template would load: ")
	testza.AssertContains(t, out, "  Reads pods  (core.v1.pods:get)\n    nothing in the plugin uses core.v1.pods:get\n")
	_, status = run(t, newPluginCheckCmd(), dir, "--strict")
	testza.AssertEqual(t, 1, status)

	_, status = run(t, newPluginCheckCmd(), filepath.Join(dir, "nothing"))
	testza.AssertEqual(t, 2, status)
	out, status = run(t, newPluginCheckCmd(), t.TempDir())
	testza.AssertEqual(t, 2, status)
	testza.AssertContains(t, out, "is no plugin")
}

func TestPluginCheck_JSON(t *testing.T) {
	out, status := run(t, newPluginCheckCmd(), folder(t, podPlugin(`"get", "patch"`)), "--json")
	testza.AssertEqual(t, 0, status)
	var r plugin.Report
	testza.AssertNoError(t, json.Unmarshal([]byte(out), &r))
	testza.AssertEqual(t, 2, len(r.Problems))
	testza.AssertEqual(t, "/permissions/resources/0/verbs/1", r.Problems[1].Path)
	testza.AssertTrue(t, r.Templates[0].Loaded)
	testza.AssertEqual(t, []string{"core.v1.pods:patch"}, r.Asks[0].Unused)
}

// Each case is a manifest with one mistake, the place it is said to be at, and a
// part of what is said.
func TestPluginCheck_Manifest(t *testing.T) {
	const head = `{"schemaVersion": 1, "name": "ab", "version": "0.1.0", "displayName": "A", "minHostVersion": "2.0.0"`
	for name, c := range map[string]struct{ manifest, place, says string }{
		"not JSON":      {"{\n  \"name\": }", ":2:11: ", "invalid character '}'"},
		"field missing": {`{"schemaVersion": 1, "name": "ab"}`, ":1:1: /: ", "'displayName'"},
		"unknown field": {head + ",\n\"extension\": {}}", ":2:14: /extension: ", "is no field of a manifest"},
		"newer host":    {head[:len(head)-len(`"2.0.0"`)] + `"9.0.0"}`, ":1:94: /minHostVersion: ", "requires host >= 9.0.0"},
		"descriptor":    {head + ",\n\"extensions\": {\"descriptors\": [\"d/x.yaml\"]}}", ":2:32: /extensions/descriptors/0: ", "no such file"},
		"not packed":    {head + ",\n\"extensions\": {\"ui\": [\"templates/\"]}}", ":2:23: warning: /extensions/ui/0: ", "klados plugin pack does not take templates/ along"},
		"no templates":  {head + ",\n\"extensions\": {\"ui\": [\"ui/\"]}}", ":2:23: /extensions/ui/0: ", "ui/ cannot be read"},
		"no module":     {head + ",\n\"extensions\": {\"enrichers\": {\"gvrs\": [], \"wasm\": \"p.wasm\"}}}", ":2:50: /extensions/enrichers/wasm: ", "build the module"},
		"module outside": {head + ",\n\"extensions\": {\"enrichers\": {\"gvrs\": [], \"wasm\": \"../../p.wasm\"}}}", ":2:50: /extensions/enrichers/wasm: ",
			"is not in the plugin's folder"},
		"descriptor outside": {head + ",\n\"extensions\": {\"descriptors\": [\"../x.yaml\"]}}", ":2:32: /extensions/descriptors/0: ",
			"is not in the plugin's folder"},
		"no component": {head + ",\n\"extensions\": {\"statusBar\": [{\"id\": \"s\", \"label\": \"S\", \"component\": \"ui/S.js\"}]}}", "/extensions/statusBar/0/component: ",
			"ui/S.js cannot be read: no such file"},
		"enricher may not read": {head + ",\n\"extensions\": {\"enrichers\": {\"gvrs\": [\"core.v1.pods\"], \"wasm\": \"p.wasm\"}}}", "/extensions/enrichers/gvrs/0: ",
			"it has no permission to get it"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := folder(t, map[string]string{"manifest.json": c.manifest})
			out, status := run(t, newPluginCheckCmd(), dir)
			testza.AssertEqual(t, 1, status)
			testza.AssertContains(t, out, filepath.Join(dir, "manifest.json"))
			testza.AssertContains(t, out, c.place)
			testza.AssertContains(t, out, c.says)
		})
	}
}

func TestPluginCheck_Wasm(t *testing.T) {
	manifest := `{"schemaVersion": 1, "name": "ab", "version": "0.1.0", "displayName": "A", "minHostVersion": "2.0.0",
"extensions": {"data": [{"name": "sum"}], "enrichers": {"gvrs": [], "wasm": "p.wasm"}}}`
	// (module (func (export "plugin_abi_version") (result i32) i32.const 2))
	module := "\x00asm\x01\x00\x00\x00\x01\x05\x01\x60\x00\x01\x7f\x03\x02\x01\x00\x07\x16\x01\x12plugin_abi_version\x00\x00\x0a\x06\x01\x04\x00\x41\x02\x0b"
	out, status := run(t, newPluginCheckCmd(), folder(t, map[string]string{"manifest.json": manifest, "p.wasm": module}))
	testza.AssertEqual(t, 1, status)
	testza.AssertContains(t, out, "p.wasm: 51 bytes of 256.0 MiB, 1 function, the largest of 4 bytes")
	testza.AssertContains(t, out, "/extensions/data: the module does not export plugin_data")

	out, _ = run(t, newPluginCheckCmd(), folder(t, map[string]string{"manifest.json": manifest, "p.wasm": "\x00asm\x01\x00\x00\x00"}))
	testza.AssertContains(t, out, "built for an older plugin ABI")
	out, _ = run(t, newPluginCheckCmd(), folder(t, map[string]string{"manifest.json": manifest, "p.wasm": "no"}))
	testza.AssertContains(t, out, "it does not compile")
}

// What a plugin says must not move the cursor of the terminal it is checked in.
func TestPluginCheck_PlainText(t *testing.T) {
	files := podPlugin(`"get"`)
	files["ui/pod.yaml"] = strings.Replace(podTab, "slot: detailTab", `slot: "\e[2J\u202edetailTab"`, 1)
	out, status := run(t, newPluginCheckCmd(), folder(t, files))
	testza.AssertEqual(t, 1, status)
	testza.AssertFalse(t, strings.ContainsAny(out, "\x1b\u202e"), out)
}

func TestPluginCheck_Watch(t *testing.T) {
	files := podPlugin(`"get"`)
	dir := folder(t, files)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- execute(ctx, newPluginCheckCmd(), w, dir, "--watch", "--json") }()
	lines := bufio.NewScanner(r)
	report := func() (r plugin.Report) {
		testza.AssertTrue(t, lines.Scan())
		testza.AssertNoError(t, json.Unmarshal(lines.Bytes(), &r))
		return r
	}
	testza.AssertEqual(t, 1, len(report().Problems))
	write(t, filepath.Join(dir, "ui/pod.yaml"), strings.Replace(podTab, "status.phase", "status.(", 1))
	for r := report(); r.Count(ui.SeverityError) == 0; {
		r = report()
	}
	cancel()
	testza.AssertNoError(t, <-done)
}
